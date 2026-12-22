package parse

import (
	"cmp"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const WarningUnmatchedWorkoutDetail = "unmatched_workout_detail"

// WorkoutDetailPage records each catalog page's offset, link id and decoded
// sample count so ingest can warn when no canonical workout carries that id.
type WorkoutDetailPage struct {
	Offset  int
	TrackID *int64
	Samples int
}

type workoutHRSampleKey struct {
	trackID int64
	at      int64
}

// parseWorkoutDetail decodes every 0x06 page as an independent TLV stream. Tag
// 8 samples are keyed by the page workoutTrackId; pages without one are not
// stored and warn.
func parseWorkoutDetail(raw []byte, catalog Catalog, window Window) ([]health.WorkoutHRSample, []WorkoutDetailPage, TypeResult, error) {
	eligible := make(map[workoutHRSampleKey]health.WorkoutHRSample)
	flagged := make(map[workoutHRSampleKey]health.WorkoutHRSample)
	var pageRows []WorkoutDetailPage
	unmatched, firstUnmatched := 0, -1
	dropped := 0
	for _, page := range detailPages(raw, findEntry(catalog, health.TypeWorkoutDetail)) {
		records, ignored, err := readDetailPage(page)
		if err != nil {
			return nil, nil, TypeResult{}, err
		}
		dropped += ignored
		pageRows = append(pageRows, WorkoutDetailPage{
			Offset: page.off, TrackID: page.trackID, Samples: len(records),
		})
		if page.trackID == nil {
			dropped += len(records)
			unmatched++
			if firstUnmatched < 0 {
				firstUnmatched = page.off
			}
			continue
		}
		for _, record := range records {
			out := !window.contains(record.at) ||
				record.bpm < health.MinPerSecondBPM || record.bpm > health.MaxPerSecondBPM
			row := health.WorkoutHRSample{
				TrackID: *page.trackID, At: record.at, BPM: record.bpm, OutOfRange: out,
			}
			key := workoutHRSampleKey{trackID: *page.trackID, at: record.at.Unix()}
			if out {
				flagged[key] = row
			} else {
				eligible[key] = row
			}
		}
	}
	rows := make([]health.WorkoutHRSample, 0, len(eligible)+len(flagged))
	for _, row := range eligible {
		rows = append(rows, row)
	}
	for _, row := range flagged {
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b health.WorkoutHRSample) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		if c := cmp.Compare(a.TrackID, b.TrackID); c != 0 {
			return c
		}
		switch {
		case a.OutOfRange == b.OutOfRange:
			return 0
		case b.OutOfRange:
			return -1
		}
		return 1
	})
	at := func(row health.WorkoutHRSample) time.Time { return row.At }
	flaggedOf := func(row health.WorkoutHRSample) bool { return row.OutOfRange }
	eligibleCount, flaggedCount, through := tally(rows, at, flaggedOf)
	result := newResult(eligibleCount, dropped, through)
	result.Flagged = flaggedCount
	if unmatched > 0 {
		result.Warnings = append(result.Warnings, Warning{
			Code: WarningUnmatchedWorkoutDetail, ByteOffset: firstUnmatched, Count: unmatched,
		})
	}
	return rows, pageRows, result, nil
}
