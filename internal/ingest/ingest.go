// Package ingest owns one immutable upload's transactional path: parse,
// canonical writes, coverage and the derived rollups.
package ingest

import (
	"context"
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
	TrailingBytes int        `json:"trailingBytes"`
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
		return nil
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
	_, _, mutation, err := write(ctx, tx, meta.Normalized(), catalog, payloads, blobs)
	return mutation, err
}

func write(ctx context.Context, tx *store.Tx, meta store.SessionMeta, catalog []byte,
	payloads map[string][]byte, blobs []store.RawBlob) (parse.ParsedBatch, []string, store.Mutation, error) {
	parsedCatalog, err := parse.ParseCatalog(catalog, meta.ID)
	if err != nil {
		return parse.ParsedBatch{}, nil, store.Mutation{}, err
	}
	batch, err := parse.ParseBlobs(parsedCatalog, payloads,
		parse.Window{StartedAt: meta.StartedAt, EndedAt: meta.EndedAt})
	if err != nil {
		return parse.ParsedBatch{}, nil, store.Mutation{}, err
	}

	codes := make([]string, 0, len(payloads))
	for code := range payloads {
		codes = append(codes, code)
	}
	sort.Strings(codes)

	mutation, err := tx.WriteUpload(ctx, store.Upload{
		Meta:         meta,
		Catalog:      catalog,
		Blobs:        blobs,
		Observations: batch.Observations,
		TypeCodes:    codes,
	})
	return batch, codes, mutation, err
}

func buildResult(sessionID string, batch parse.ParsedBatch, codes []string,
	through map[string]*time.Time) Result {
	types := make(map[string]TypeResult, len(codes))
	unknown := make([]string, 0)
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
				unknown = append(unknown, "unknown_part "+code)
			}
			continue
		}
		warnings := make([]string, 0, len(parsed.Warnings))
		for _, w := range parsed.Warnings {
			warnings = append(warnings, w.String())
		}
		if parsed.Status == parse.StatusPartial {
			complete = false
		}
		types[code] = TypeResult{
			Status:        parsed.Status,
			Rows:          parsed.Rows,
			Dropped:       parsed.Dropped,
			TrailingBytes: parsed.TrailingBytes,
			Warnings:      warnings,
			DataThrough:   through[code],
		}
	}
	return Result{
		SessionID: sessionID,
		Complete:  complete,
		Types:     types,
		Warnings:  unknown,
	}
}
