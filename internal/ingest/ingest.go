// Package ingest owns one immutable upload's transactional path: parse,
// canonical writes, coverage and the derived rollups.
package ingest

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/parse"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type TypeResult struct {
	Status        string     `json:"status"`
	Rows          int        `json:"rows"`
	Dropped       int        `json:"dropped"`
	Flagged       int        `json:"flagged"`
	TrailingBytes int        `json:"trailingBytes"` // always 0: a truncated record rejects its type; kept for the response shape
	Warnings      []string   `json:"warnings"`
	DataThrough   *time.Time `json:"dataThrough"`
}

type Result struct {
	SessionID string                `json:"sessionId"`
	Complete  bool                  `json:"complete"`
	Types     map[string]TypeResult `json:"types"`
	Warnings  []string              `json:"warnings"`
}

// Run stores one immutable upload and every derived aggregate in one locked
// transaction. Structural input errors return before the first write.
func Run(ctx context.Context, st *store.Store, meta store.SessionMeta,
	catalog []byte, blobs map[string][]byte) (Result, error) {
	meta = meta.Normalized()
	raw := make([]store.RawBlob, 0, len(blobs))
	for code, payload := range blobs {
		raw = append(raw, store.RawBlob{TypeCode: code, Payload: payload})
	}
	var result Result
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		saved, err := tx.RetryResult(ctx, meta, catalog, raw)
		if err != nil {
			return err
		}
		if saved != nil {
			return json.Unmarshal(saved, &result)
		}
		batch, codes, mutation, err := write(ctx, tx, meta, catalog, blobs, raw)
		if err != nil {
			return err
		}
		if mutation.Changed {
			if err := rollup.Run(ctx, tx, rollup.RunInput{
				TouchedDays:       mutation.Days,
				MutationIntervals: mutation.Intervals,
				Auto:              &rollup.AutoTrigger{SessionID: meta.ID, ObservedAt: meta.EndedAt},
			}); err != nil {
				return err
			}
		}
		through, err := tx.SessionTypeDataThrough(ctx, meta.ID, codes)
		if err != nil {
			return err
		}
		result = buildResult(meta.ID, batch, codes, through)
		response, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return tx.SaveIngestResult(ctx, meta.ID, response)
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// Persist parses and stores one upload without running rollups. The caller
// owns rolling up the returned mutation. Non-zero blob hashes must match.
func Persist(ctx context.Context, tx *store.Tx, meta store.SessionMeta,
	catalog []byte, blobs []store.RawBlob) (store.Mutation, error) {
	payloads := make(map[string][]byte, len(blobs))
	for _, blob := range blobs {
		payloads[blob.TypeCode] = blob.Payload
	}
	_, _, mutation, err := write(ctx, tx, meta, catalog, payloads, blobs)
	return mutation, err
}

// write parses with the clock the session was received at. A live upload has
// none yet, so it takes the server clock now; replay carries the original.
func write(ctx context.Context, tx *store.Tx, meta store.SessionMeta, catalog []byte,
	payloads map[string][]byte, blobs []store.RawBlob) (parse.ParsedBatch, []string, store.Mutation, error) {
	if meta.ReceivedAt.IsZero() {
		meta.ReceivedAt = time.Now()
	}
	meta = meta.Normalized()
	parsedCatalog, err := parse.ParseCatalog(catalog, meta.ID)
	if err != nil {
		return parse.ParsedBatch{}, nil, store.Mutation{}, err
	}
	batch, err := parse.ParseBlobs(parsedCatalog, payloads, parse.Window{Now: meta.ReceivedAt})
	if err != nil {
		return parse.ParsedBatch{}, nil, store.Mutation{}, err
	}

	codes := make([]string, 0, len(payloads))
	for code := range payloads {
		codes = append(codes, code)
	}
	sort.Strings(codes)

	mutation, err := tx.WriteUpload(ctx, store.Upload{
		Meta:                meta,
		Catalog:             catalog,
		Blobs:               blobs,
		Observations:        batch.Observations,
		BatteryReadings:     batch.BatteryReadings,
		BatteryModules:      batch.BatteryModules,
		LiveActivity:        batch.LiveActivity,
		StrapAuthInfo:       batch.StrapAuthInfo,
		StrapConnectionSize: batch.StrapConnectionSize,
		TypeCodes:           codes,
		Cursors:             confirmedCursors(parsedCatalog, batch.Types, payloads),
	})
	if err != nil {
		return parse.ParsedBatch{}, nil, store.Mutation{}, err
	}
	if err := markUnmatchedWorkoutDetail(ctx, tx, &batch); err != nil {
		return parse.ParsedBatch{}, nil, store.Mutation{}, err
	}
	markMismatchWarnings(&batch, parsedCatalog, payloads)
	return batch, codes, mutation, nil
}

// markUnmatchedWorkoutDetail warns when a 0x06 page carries an id that no
// canonical workout owns after this upload's reconciliation.
func markUnmatchedWorkoutDetail(ctx context.Context, tx *store.Tx, batch *parse.ParsedBatch) error {
	pages := batch.WorkoutDetailPages
	if len(pages) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(pages))
	seen := make(map[int64]struct{}, len(pages))
	for _, page := range pages {
		if page.TrackID == nil {
			continue
		}
		if _, ok := seen[*page.TrackID]; ok {
			continue
		}
		seen[*page.TrackID] = struct{}{}
		ids = append(ids, *page.TrackID)
	}
	linked, err := tx.CanonicalWorkoutTrackIDs(ctx, ids)
	if err != nil {
		return err
	}
	unmatched, first := 0, -1
	for _, page := range pages {
		if page.TrackID == nil {
			continue
		}
		if _, ok := linked[*page.TrackID]; ok {
			continue
		}
		unmatched++
		if first < 0 || page.Offset < first {
			first = page.Offset
		}
	}
	if unmatched == 0 {
		return nil
	}
	result := batch.Types[health.TypeWorkoutDetail]
	result.Warnings = append(result.Warnings, parse.Warning{
		Code: parse.WarningUnmatchedWorkoutDetail, ByteOffset: first, Count: unmatched,
	})
	sortWarnings(result.Warnings)
	batch.Types[health.TypeWorkoutDetail] = result
	return nil
}

func sortWarnings(warnings []parse.Warning) {
	slices.SortStableFunc(warnings, func(a, b parse.Warning) int {
		if a.Code != b.Code {
			if a.Code < b.Code {
				return -1
			}
			return 1
		}
		return a.ByteOffset - b.ByteOffset
	})
}

func buildResult(sessionID string, batch parse.ParsedBatch, codes []string,
	through map[string]*time.Time) Result {
	types := make(map[string]TypeResult, len(codes))
	topWarnings := []string{}
	complete := true
	for _, code := range codes {
		parsed, ok := batch.Types[code]
		if !ok {
			// The key is well formed and stored raw, but no parser reads it.
			types[code] = TypeResult{
				Status:      parse.StatusRawOnly,
				Warnings:    []string{},
				DataThrough: through[code],
			}
			if !slices.Contains(health.KnownRawKeys, code) {
				topWarnings = append(topWarnings, "unknown_part "+code)
			}
			continue
		}
		warnings := make([]string, 0, len(parsed.Warnings))
		for _, w := range parsed.Warnings {
			warnings = append(warnings, w.String())
		}
		status := parsed.Status
		if status == parse.StatusRejected {
			// The wire has three statuses; a rejected type reads as partial.
			status = parse.StatusPartial
			topWarnings = append(topWarnings, warnings...)
		}
		if status == parse.StatusPartial {
			complete = false
		}
		types[code] = TypeResult{
			Status:      status,
			Rows:        parsed.Rows,
			Dropped:     parsed.Dropped,
			Flagged:     parsed.Flagged,
			Warnings:    warnings,
			DataThrough: through[code],
		}
	}
	sort.Strings(topWarnings)
	return Result{
		SessionID: sessionID,
		Complete:  complete,
		Types:     types,
		Warnings:  topWarnings,
	}
}
