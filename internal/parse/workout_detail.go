package parse

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const warningUnmatchedWorkoutDetail = "unmatched_workout_detail"

// attachWorkoutDetails marks summaries that carry detail evidence. A block
// attaches to the single summary whose half-open window contains it; an
// ambiguous or unmatched block is warned and never creates a session.
func attachWorkoutDetails(workouts []health.ActivityRow, blocks []detailBlock) TypeResult {
	unmatched := 0
	firstUnmatched := -1
	for _, block := range blocks {
		matched := -1
		matches := 0
		for i := range workouts {
			if block.at.Before(workouts[i].StartedAt) || !block.at.Before(workouts[i].EndedAt) {
				continue
			}
			matched = i
			matches++
		}
		if matches != 1 {
			unmatched++
			if firstUnmatched < 0 {
				firstUnmatched = block.off
			}
			continue
		}
		workouts[matched].HasDetail = true
	}
	var through *time.Time
	for i := range workouts {
		if workouts[i].HasDetail {
			through = maxTime(through, workouts[i].EndedAt)
		}
	}
	result := newResult(0, unmatched, through)
	if unmatched > 0 {
		result.Warnings = append(result.Warnings, Warning{
			Code: warningUnmatchedWorkoutDetail, ByteOffset: firstUnmatched, Count: unmatched,
		})
	}
	return result
}
