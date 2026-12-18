package parse

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func appendVarint(dst []byte, value uint64) []byte {
	for value >= 0x80 {
		dst = append(dst, byte(value)|0x80)
		value >>= 7
	}
	return append(dst, byte(value))
}

func protoBytesField(dst []byte, field int, payload []byte) []byte {
	dst = appendVarint(dst, uint64(field)<<3|2)
	dst = appendVarint(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func protoVarintField(dst []byte, field int, value uint64) []byte {
	dst = appendVarint(dst, uint64(field)<<3)
	return appendVarint(dst, value)
}

func protoFixed32Field(dst []byte, field int, bits uint32) []byte {
	dst = appendVarint(dst, uint64(field)<<3|protoWireFixed32)
	return append(dst, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
}

func protoFixed64Field(dst []byte, field int, value uint64) []byte {
	dst = appendVarint(dst, uint64(field)<<3|protoWireFixed64)
	for i := range 8 {
		dst = append(dst, byte(value>>(8*i)))
	}
	return dst
}

type workoutSpec struct {
	start     int64
	omitStart bool
	duration  int64
	noTotal   bool
	exercise  *int64
	sport     *int
	subtype   *int
	calories  *int
	avgHR     *int
	maxHR     *int
	minHR     *int
	steps     *int
	aerobic   *float32
	anaerobic *float32
	load      *uint64
	vo2max    *int64
}

func encodeWorkout(spec workoutSpec) []byte {
	message := protoBytesField(nil, 1, []byte("2.1"))
	if !spec.omitStart {
		message = append(message, protoBytesField(nil, 2, protoVarintField(nil, 1, uint64(spec.start)))...)
	}
	if spec.sport != nil {
		var sport []byte
		sport = protoVarintField(sport, 1, uint64(*spec.sport))
		if spec.subtype != nil {
			sport = protoVarintField(sport, 2, uint64(*spec.subtype))
		}
		message = append(message, protoBytesField(nil, 3, sport)...)
	}
	var duration []byte
	if !spec.noTotal {
		duration = protoVarintField(duration, 1, uint64(spec.duration))
	}
	if spec.exercise != nil {
		duration = protoVarintField(duration, 2, uint64(*spec.exercise))
	}
	if len(duration) > 0 {
		message = append(message, protoBytesField(nil, 7, duration)...)
	}
	if spec.steps != nil {
		message = append(message, protoBytesField(nil, 11, protoVarintField(nil, 4, uint64(*spec.steps)))...)
	}
	if spec.calories != nil {
		message = append(message, protoBytesField(nil, 16, protoVarintField(nil, 1, uint64(*spec.calories)))...)
	}
	var hr []byte
	if spec.avgHR != nil {
		hr = protoVarintField(hr, 1, uint64(*spec.avgHR))
	}
	if spec.maxHR != nil {
		hr = protoVarintField(hr, 2, uint64(*spec.maxHR))
	}
	if spec.minHR != nil {
		hr = protoVarintField(hr, 3, uint64(*spec.minHR))
	}
	if len(hr) > 0 {
		message = append(message, protoBytesField(nil, 19, hr)...)
	}
	var effect []byte
	if spec.aerobic != nil {
		effect = protoFixed32Field(effect, 4, math.Float32bits(*spec.aerobic))
	}
	if spec.anaerobic != nil {
		effect = protoFixed32Field(effect, 5, math.Float32bits(*spec.anaerobic))
	}
	if spec.load != nil {
		effect = protoVarintField(effect, 6, *spec.load)
	}
	if spec.vo2max != nil {
		effect = protoVarintField(effect, 7, uint64(*spec.vo2max))
	}
	if len(effect) > 0 {
		message = append(message, protoBytesField(nil, 21, effect)...)
	}
	out := append([]byte{0x00, 0x80}, message...)
	return append(out, 0x00)
}

var workoutDetailHeader = []byte{1, 12, 'p', 's', 'm', 'h'}

func detailStream(times ...time.Time) []byte {
	var out []byte
	for _, at := range times {
		out = append(out, workoutDetailHeader...)
		millis := at.UnixMilli()
		for index := range 8 {
			out = append(out, byte(millis>>(8*index)))
		}
	}
	return out
}

func workoutWindow(center time.Time) Window {
	return Window{Now: center.Add(4 * time.Hour)}
}

func TestWorkoutGenericSportIsActivity(t *testing.T) {
	start := time.Date(2026, 6, 20, 14, 39, 0, 0, time.UTC)
	raw := encodeWorkout(workoutSpec{start: start.Unix(), duration: 3600, sport: new(223)})
	rows, result, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 1 || result.Rows != 1 {
		t.Fatalf("rows=%v result=%+v, want one workout", rows, result)
	}
	if rows[0].SportType != 223 || rows[0].SportName != "Activity" {
		t.Fatalf("sport = %d/%q, want 223/Activity", rows[0].SportType, rows[0].SportName)
	}
}

func TestWorkoutWithoutSportFallsBackToWorkout(t *testing.T) {
	start := time.Date(2026, 6, 20, 14, 39, 0, 0, time.UTC)
	raw := encodeWorkout(workoutSpec{start: start.Unix(), duration: 600})
	rows, _, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 1 || rows[0].SportType != 0 || rows[0].SportName != "Workout" {
		t.Fatalf("rows = %+v, want sport 0 named Workout", rows)
	}
}

func TestWorkoutOptionalStatsOutsideDomainBecomeNil(t *testing.T) {
	start := time.Date(2026, 6, 20, 14, 39, 0, 0, time.UTC)
	raw := encodeWorkout(workoutSpec{
		start: start.Unix(), duration: 600, sport: new(92),
		calories: new(12000), avgHR: new(0),
	})
	rows, result, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want the workout retained", len(rows))
	}
	if rows[0].Calories != nil || rows[0].AvgHR != nil {
		t.Fatalf("out of range stats survived: %+v", rows[0])
	}
	if result.Dropped != 2 {
		t.Fatalf("dropped = %d, want both out of range statistics", result.Dropped)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Code != "workout_stat_out_of_range" ||
		result.Warnings[0].Count != 2 {
		t.Fatalf("warnings = %v, want one workout_stat_out_of_range count=2", result.Warnings)
	}
}

func TestWorkoutSportOutsideInt16IsFatal(t *testing.T) {
	start := time.Date(2026, 6, 20, 14, 39, 0, 0, time.UTC)
	raw := encodeWorkout(workoutSpec{start: start.Unix(), duration: 600, sport: new(40000)})
	_, _, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	var parseErr *ParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("error = %v, want a structural *ParseError", err)
	}
}

func TestWorkoutWithoutVersionMarkerIsRejected(t *testing.T) {
	raw := []byte{0x00, 0x80, 0x08, 0x01, 0x00}
	_, _, err := parseWorkoutSummaries(raw, loadFixtureWindow(t), nil)
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeUnsupportedVersion {
		t.Fatalf("error = %v, want unsupported_version", err)
	}
}

func TestWorkoutBrokenTailDoesNotAttachDetail(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	summary := encodeWorkout(workoutSpec{start: start.Unix(), duration: 60})
	for _, tail := range [][]byte{{8, 3, 1}, {1, 2}, {31, 128}, {4, 0x82, 1}} {
		batch, err := ParseBlobs(Catalog{}, map[string][]byte{
			health.TypeWorkout:       summary,
			health.TypeWorkoutDetail: append(detailStream(start), tail...),
		}, workoutWindow(start))
		if err != nil || batch.Types[health.TypeWorkoutDetail].Status != StatusRejected ||
			len(batch.Observations.Workouts) != 1 || batch.Observations.Workouts[0].HasDetail {
			t.Fatalf("tail %x: %+v, %v", tail, batch, err)
		}
	}
	if _, _, err := parseWorkoutSummaries(append(summary, 0x80, 0x80), workoutWindow(start), nil); err == nil {
		t.Fatal("invalid summary separator accepted")
	}
}

func TestDetailOnlyInputCreatesNoWorkout(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeWorkoutDetail: detailStream(start.Add(280 * time.Millisecond)),
	}, workoutWindow(start))
	if err != nil {
		t.Fatalf("parse detail: %v", err)
	}
	if len(batch.Observations.Workouts) != 0 {
		t.Fatalf("detail only input produced %d workouts", len(batch.Observations.Workouts))
	}
	result := batch.Types[health.TypeWorkoutDetail]
	if result.Rows != 0 || result.Dropped != 1 {
		t.Fatalf("result = %+v, want one unmatched block and no rows", result)
	}
}

func TestDetailBlockAttachesInsideTheSummaryWindow(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	summary := encodeWorkout(workoutSpec{start: start.Unix(), duration: 600, sport: new(92)})
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeWorkout:       summary,
		health.TypeWorkoutDetail: detailStream(start.Add(280 * time.Millisecond)),
	}, workoutWindow(start))
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	if len(batch.Observations.Workouts) != 1 || !batch.Observations.Workouts[0].HasDetail {
		t.Fatalf("workouts = %+v, want one summary with detail", batch.Observations.Workouts)
	}
	if result := batch.Types[health.TypeWorkoutDetail]; result.ProcessedThrough == nil ||
		!result.ProcessedThrough.Equal(start.Add(600*time.Second)) {
		t.Fatalf("0x06 processedThrough = %v, want the attached workout end", result.ProcessedThrough)
	}
}

func TestDetailTrailerBlocksKeepTheWorkoutCount(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	summary := encodeWorkout(workoutSpec{start: start.Unix(), duration: 600, sport: new(92)})
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeWorkout: summary,
		health.TypeWorkoutDetail: detailStream(
			start.Add(time.Second),
			start.Add(700*time.Second),
		),
	}, workoutWindow(start))
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	if len(batch.Observations.Workouts) != 1 || !batch.Observations.Workouts[0].HasDetail {
		t.Fatalf("workouts = %+v, want one summary with attached detail", batch.Observations.Workouts)
	}
	result := batch.Types[health.TypeWorkoutDetail]
	if result.Dropped != 1 || len(result.Warnings) != 1 ||
		result.Warnings[0].String() != "unmatched_workout_detail offset=14 count=1" {
		t.Fatalf("result = %+v, want the trailer block warned at offset 14", result)
	}
}

func TestAmbiguousDetailBlockIsNotAttached(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	first := encodeWorkout(workoutSpec{start: start.Unix(), duration: 600, sport: new(92)})
	second := encodeWorkout(workoutSpec{start: start.Add(300 * time.Second).Unix(), duration: 600, sport: new(92)})
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeWorkout:       append(first, second...),
		health.TypeWorkoutDetail: detailStream(start.Add(400 * time.Second)),
	}, workoutWindow(start))
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	if len(batch.Observations.Workouts) != 2 {
		t.Fatalf("workouts = %d, want both overlapping summaries", len(batch.Observations.Workouts))
	}
	for _, workout := range batch.Observations.Workouts {
		if workout.HasDetail {
			t.Fatalf("ambiguous block attached to %+v", workout)
		}
	}
	if result := batch.Types[health.TypeWorkoutDetail]; result.Dropped != 1 {
		t.Fatalf("result = %+v, want the ambiguous block counted", result)
	}
}

func TestWorkoutSummaryWithoutDurationIsNotAWorkout(t *testing.T) {
	start := time.Date(2026, 6, 20, 14, 39, 0, 0, time.UTC)
	raw := encodeWorkout(workoutSpec{start: start.Unix(), duration: 0, sport: new(92)})
	rows, result, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 0 || result.Rows != 0 || result.Dropped != 1 {
		t.Fatalf("rows=%v result=%+v, want the summary dropped", rows, result)
	}
}

func workoutRaw(message []byte) []byte {
	out := []byte{0x00, 0x80}
	out = append(out, message...)
	return append(out, 0x00)
}

func wantOptionalInt(t *testing.T, name string, got *int, want int) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %d", name, got, want)
	}
}

func wantOptionalInt64(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %d", name, got, want)
	}
}

func wantOptionalFloat(t *testing.T, name string, got *float64, want float32) {
	t.Helper()
	if got == nil || *got != float64(want) {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func TestWorkoutCaptureSummaryFields(t *testing.T) {
	const startSec = int64(1792141453)
	start := epochUTC(startSec)
	raw := encodeWorkout(workoutSpec{
		start:     startSec,
		duration:  600,
		exercise:  new(int64(530)),
		sport:     new(223),
		subtype:   new(6),
		calories:  new(120),
		avgHR:     new(120),
		maxHR:     new(160),
		minHR:     new(80),
		aerobic:   new(float32(3.4)),
		anaerobic: new(float32(1.5)),
		load:      new(uint64(63)),
		vo2max:    new(int64(46)),
	})
	rows, result, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 1 || result.Rows != 1 || result.Dropped != 0 || len(result.Warnings) != 0 {
		t.Fatalf("rows=%v result=%+v, want one clean workout", rows, result)
	}
	row := rows[0]
	if !row.StartedAt.Equal(start) || !row.EndedAt.Equal(start.Add(530*time.Second)) {
		t.Fatalf("window = %s..%s, want start plus exercise duration", row.StartedAt, row.EndedAt)
	}
	if row.SportType != 223 || row.SportName != "Activity 223" {
		t.Fatalf("sport = %d/%q, want 223/Activity 223", row.SportType, row.SportName)
	}
	wantOptionalInt64(t, "track_id", row.TrackID, startSec)
	wantOptionalInt(t, "sport_subtype", row.SportSubtype, 6)
	wantOptionalInt(t, "exercise_duration_s", row.ExerciseDurationS, 530)
	wantOptionalInt(t, "total_duration_s", row.TotalDurationS, 600)
	wantOptionalInt(t, "calories", row.Calories, 120)
	wantOptionalInt(t, "avg_hr", row.AvgHR, 120)
	wantOptionalInt(t, "max_hr", row.MaxHR, 160)
	wantOptionalInt(t, "min_hr", row.MinHR, 80)
	wantOptionalFloat(t, "aerobic_te", row.AerobicTE, 3.4)
	wantOptionalFloat(t, "anaerobic_te", row.AnaerobicTE, 1.5)
	wantOptionalInt64(t, "training_load", row.TrainingLoad, 63)
	wantOptionalInt64(t, "vo2max_raw", row.VO2MaxRaw, 46)
	if row.Steps != nil {
		t.Fatalf("steps = %d, want null when 11.4 is absent", *row.Steps)
	}
}

func TestWorkoutDurationSourcesAndInvalidIntervals(t *testing.T) {
	start := epochUTC(1792141453)
	window := workoutWindow(start)
	wrongExercise := protoBytesField(nil, 1, []byte("2.1"))
	wrongExercise = append(wrongExercise, protoBytesField(nil, 2, protoVarintField(nil, 1, uint64(start.Unix())))...)
	duration := protoVarintField(nil, 1, 900)
	duration = protoFixed32Field(duration, 2, math.Float32bits(1.5))
	wrongExercise = append(wrongExercise, protoBytesField(nil, 7, duration)...)

	tests := []struct {
		name     string
		raw      []byte
		rows     int
		dropped  int
		end      time.Time
		exercise *int
		total    *int
	}{
		{
			name: "exercise duration sets end and total is kept",
			raw: encodeWorkout(workoutSpec{
				start: start.Unix(), duration: 900, exercise: new(int64(530)),
			}),
			rows: 1, end: start.Add(530 * time.Second), exercise: new(530), total: new(900),
		},
		{
			name: "total duration sets end without exercise",
			raw:  encodeWorkout(workoutSpec{start: start.Unix(), duration: 900}),
			rows: 1, end: start.Add(900 * time.Second), total: new(900),
		},
		{
			name: "zero exercise duration does not fall back to total",
			raw: encodeWorkout(workoutSpec{
				start: start.Unix(), duration: 900, exercise: new(int64(0)),
			}),
			dropped: 1,
		},
		{
			name:    "zero total duration is not a workout",
			raw:     encodeWorkout(workoutSpec{start: start.Unix(), duration: 0}),
			dropped: 1,
		},
		{
			name:    "neither duration keeps the summary raw",
			raw:     encodeWorkout(workoutSpec{start: start.Unix(), noTotal: true, sport: new(92)}),
			dropped: 1,
		},
		{
			name: "wrong wire exercise falls back to total",
			raw:  workoutRaw(wrongExercise),
			rows: 1, end: start.Add(900 * time.Second), total: new(900),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rows, result, err := parseWorkoutSummaries(test.raw, window, nil)
			if err != nil {
				t.Fatalf("parse summary: %v", err)
			}
			if len(rows) != test.rows || result.Rows != test.rows || result.Dropped != test.dropped {
				t.Fatalf("rows=%v result=%+v, want rows=%d dropped=%d", rows, result, test.rows, test.dropped)
			}
			if result.Status != statusAccepted {
				t.Fatalf("status = %q, want accepted", result.Status)
			}
			if test.rows == 0 {
				return
			}
			row := rows[0]
			if !row.EndedAt.Equal(test.end) {
				t.Fatalf("end = %s, want %s", row.EndedAt, test.end)
			}
			if test.exercise == nil {
				if row.ExerciseDurationS != nil {
					t.Fatalf("exercise_duration_s = %d, want null", *row.ExerciseDurationS)
				}
			} else {
				wantOptionalInt(t, "exercise_duration_s", row.ExerciseDurationS, *test.exercise)
			}
			if test.total == nil {
				if row.TotalDurationS != nil {
					t.Fatalf("total_duration_s = %d, want null", *row.TotalDurationS)
				}
			} else {
				wantOptionalInt(t, "total_duration_s", row.TotalDurationS, *test.total)
			}
		})
	}
}

func TestWorkoutWrongWireNeverErasesValidValue(t *testing.T) {
	const startSec = int64(1792141453)
	start := epochUTC(startSec)
	message := protoBytesField(nil, 1, []byte("2.1"))
	message = append(message, protoBytesField(nil, 2, protoVarintField(nil, 1, uint64(startSec)))...)
	message = append(message, protoVarintField(nil, 2, 9)...)
	message = append(message, protoBytesField(nil, 2, protoBytesField(nil, 1, []byte("bad")))...)
	message = append(message, protoVarintField(nil, 3, 92)...)
	sportWrong := append(protoBytesField(nil, 1, []byte("x")), protoVarintField(nil, 2, 6)...)
	message = append(message, protoBytesField(nil, 3, sportWrong)...)
	message = append(message, protoBytesField(nil, 3, protoBytesField(nil, 2, []byte("x")))...)
	message = append(message, protoFixed32Field(nil, 3, 1)...)
	message = append(message, protoBytesField(nil, 7, protoVarintField(nil, 2, 300))...)
	message = append(message, protoVarintField(nil, 7, 123)...)
	durationWrong := append(protoFixed32Field(nil, 2, math.Float32bits(1.5)), protoVarintField(nil, 1, 900)...)
	message = append(message, protoBytesField(nil, 7, durationWrong)...)
	message = append(message, protoBytesField(nil, 11, protoVarintField(nil, 4, 500))...)
	message = append(message, protoBytesField(nil, 11, protoBytesField(nil, 4, []byte("x")))...)
	message = append(message, protoBytesField(nil, 16, protoVarintField(nil, 1, 120))...)
	message = append(message, protoBytesField(nil, 16, protoFixed32Field(nil, 1, 0))...)
	hr := protoVarintField(nil, 1, 120)
	hr = protoVarintField(hr, 2, 160)
	hr = protoVarintField(hr, 3, 80)
	message = append(message, protoBytesField(nil, 19, hr)...)
	message = append(message, protoBytesField(nil, 19, protoBytesField(nil, 1, []byte("x")))...)
	effect := protoFixed32Field(nil, 4, math.Float32bits(1.25))
	effect = protoFixed32Field(effect, 5, math.Float32bits(2.5))
	effect = protoVarintField(effect, 6, 42)
	effect = protoVarintField(effect, 7, 46)
	message = append(message, protoBytesField(nil, 21, effect)...)
	effectWrong := protoVarintField(nil, 4, 7)
	effectWrong = append(effectWrong, protoBytesField(nil, 5, []byte("x"))...)
	effectWrong = append(effectWrong, protoFixed32Field(nil, 6, 0)...)
	effectWrong = append(effectWrong, protoBytesField(nil, 7, []byte("x"))...)
	message = append(message, protoBytesField(nil, 21, effectWrong)...)

	rows, result, err := parseWorkoutSummaries(workoutRaw(message), workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 1 || result.Rows != 1 || result.Dropped != 0 {
		t.Fatalf("rows=%v result=%+v, want one workout", rows, result)
	}
	row := rows[0]
	if !row.StartedAt.Equal(start) || !row.EndedAt.Equal(start.Add(300*time.Second)) {
		t.Fatalf("window = %s..%s, want the valid exercise duration", row.StartedAt, row.EndedAt)
	}
	wantOptionalInt64(t, "track_id", row.TrackID, startSec)
	if row.SportType != 92 {
		t.Fatalf("sport_type = %d, want the legacy value 92", row.SportType)
	}
	wantOptionalInt(t, "sport_subtype", row.SportSubtype, 6)
	wantOptionalInt(t, "exercise_duration_s", row.ExerciseDurationS, 300)
	wantOptionalInt(t, "total_duration_s", row.TotalDurationS, 900)
	wantOptionalInt(t, "steps", row.Steps, 500)
	wantOptionalInt(t, "calories", row.Calories, 120)
	wantOptionalInt(t, "avg_hr", row.AvgHR, 120)
	wantOptionalInt(t, "max_hr", row.MaxHR, 160)
	wantOptionalInt(t, "min_hr", row.MinHR, 80)
	wantOptionalFloat(t, "aerobic_te", row.AerobicTE, 1.25)
	wantOptionalFloat(t, "anaerobic_te", row.AnaerobicTE, 2.5)
	wantOptionalInt64(t, "training_load", row.TrainingLoad, 42)
	wantOptionalInt64(t, "vo2max_raw", row.VO2MaxRaw, 46)
}

func TestWorkoutLastValidOccurrenceWins(t *testing.T) {
	firstStart := int64(1792141453)
	secondStart := int64(1792142000)
	message := protoBytesField(nil, 1, []byte("2.1"))
	message = append(message, protoBytesField(nil, 2, protoVarintField(nil, 1, uint64(firstStart)))...)
	message = append(message, protoBytesField(nil, 2, protoVarintField(nil, 1, uint64(secondStart)))...)
	message = append(message, protoVarintField(nil, 3, 92)...)
	sportMessage := append(protoVarintField(nil, 1, 223), protoVarintField(nil, 2, 6)...)
	message = append(message, protoBytesField(nil, 3, sportMessage)...)
	firstDuration := append(protoVarintField(nil, 1, 400), protoVarintField(nil, 2, 300)...)
	secondDuration := append(protoVarintField(nil, 1, 600), protoVarintField(nil, 2, 500)...)
	message = append(message, protoBytesField(nil, 7, firstDuration)...)
	message = append(message, protoBytesField(nil, 7, secondDuration)...)
	message = append(message, protoBytesField(nil, 11, protoVarintField(nil, 4, 10))...)
	message = append(message, protoBytesField(nil, 11, protoVarintField(nil, 4, 20))...)
	firstEffect := protoFixed32Field(nil, 4, math.Float32bits(1.5))
	firstEffect = protoVarintField(firstEffect, 6, 10)
	firstEffect = protoVarintField(firstEffect, 7, 41)
	secondEffect := protoFixed32Field(nil, 4, math.Float32bits(2.5))
	secondEffect = protoVarintField(secondEffect, 6, 20)
	secondEffect = protoVarintField(secondEffect, 7, 51)
	message = append(message, protoBytesField(nil, 21, firstEffect)...)
	message = append(message, protoBytesField(nil, 21, secondEffect)...)

	start := epochUTC(secondStart)
	rows, result, err := parseWorkoutSummaries(workoutRaw(message), workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if len(rows) != 1 || result.Rows != 1 || result.Dropped != 0 {
		t.Fatalf("rows=%v result=%+v, want one workout", rows, result)
	}
	row := rows[0]
	if !row.StartedAt.Equal(start) || !row.EndedAt.Equal(start.Add(500*time.Second)) {
		t.Fatalf("window = %s..%s, want the second valid values", row.StartedAt, row.EndedAt)
	}
	if row.SportType != 223 {
		t.Fatalf("sport_type = %d, want 223", row.SportType)
	}
	wantOptionalInt64(t, "track_id", row.TrackID, secondStart)
	wantOptionalInt(t, "sport_subtype", row.SportSubtype, 6)
	wantOptionalInt(t, "exercise_duration_s", row.ExerciseDurationS, 500)
	wantOptionalInt(t, "total_duration_s", row.TotalDurationS, 600)
	wantOptionalInt(t, "steps", row.Steps, 20)
	wantOptionalFloat(t, "aerobic_te", row.AerobicTE, 2.5)
	wantOptionalInt64(t, "training_load", row.TrainingLoad, 20)
	wantOptionalInt64(t, "vo2max_raw", row.VO2MaxRaw, 51)
}

func TestWorkoutRepeatedSummaryAtOneStartLaterValidWinsAsUnit(t *testing.T) {
	start := epochUTC(1792141453)
	first := encodeWorkout(workoutSpec{
		start: start.Unix(), duration: 600, sport: new(92), subtype: new(1),
		calories: new(100), avgHR: new(120),
	})
	second := encodeWorkout(workoutSpec{
		start: start.Unix(), duration: 400, sport: new(223), subtype: new(6),
		calories: new(200), avgHR: new(140), steps: new(5100),
		aerobic: new(float32(2.5)),
	})
	invalid := encodeWorkout(workoutSpec{
		start: start.Unix(), duration: 0, sport: new(92), calories: new(999),
	})
	raw := append(append(first, second...), invalid...)
	rows, result, err := parseWorkoutSummaries(raw, workoutWindow(start), nil)
	if err != nil {
		t.Fatalf("parse summaries: %v", err)
	}
	if len(rows) != 1 || result.Rows != 1 || result.Dropped != 1 {
		t.Fatalf("rows=%v result=%+v, want the later valid summary and one dropped invalid", rows, result)
	}
	row := rows[0]
	if !row.EndedAt.Equal(start.Add(400*time.Second)) || row.SportType != 223 || row.SportName != "Activity 223" {
		t.Fatalf("row = %+v, want the later summary as one unit", row)
	}
	wantOptionalInt(t, "sport_subtype", row.SportSubtype, 6)
	wantOptionalInt(t, "calories", row.Calories, 200)
	wantOptionalInt(t, "avg_hr", row.AvgHR, 140)
	wantOptionalInt(t, "steps", row.Steps, 5100)
	wantOptionalFloat(t, "aerobic_te", row.AerobicTE, 2.5)
}

func TestWorkoutStartFallsBackToPageAnchor(t *testing.T) {
	start := time.Date(2026, 10, 16, 9, 4, 13, 0, time.UTC)
	raw := encodeWorkout(workoutSpec{
		omitStart: true, duration: 900, sport: new(223), subtype: new(6),
	})
	window := workoutWindow(start)
	tests := []struct {
		name  string
		entry *catalogEntry
	}{
		{
			name: "header time",
			entry: &catalogEntry{RoundSegments: []roundSegment{{
				ByteOffset: 0, HeaderTime: start.Format(time.RFC3339),
				RoundStart: "2026-10-16T14:34:13",
			}}},
		},
		{
			name: "round start without header time",
			entry: &catalogEntry{RoundSegments: []roundSegment{{
				ByteOffset: 0, RoundStart: "2026-10-16T14:34:13",
			}}},
		},
		{
			name:  "entry round start without segments",
			entry: &catalogEntry{RoundStart: "2026-10-16T14:34:13"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rows, result, err := parseWorkoutSummaries(raw, window, test.entry)
			if err != nil {
				t.Fatalf("parse summary: %v", err)
			}
			if len(rows) != 1 || result.Rows != 1 {
				t.Fatalf("rows=%v result=%+v, want one workout", rows, result)
			}
			if !rows[0].StartedAt.Equal(start) || !rows[0].EndedAt.Equal(start.Add(900*time.Second)) {
				t.Fatalf("window = %s..%s, want the page anchor start", rows[0].StartedAt, rows[0].EndedAt)
			}
			if rows[0].TrackID != nil {
				t.Fatalf("track_id = %d, want null without field 2.1", *rows[0].TrackID)
			}
			wantOptionalInt(t, "sport_subtype", rows[0].SportSubtype, 6)
		})
	}

	t.Run("field 2.1 overrides the page anchor", func(t *testing.T) {
		withStart := encodeWorkout(workoutSpec{start: start.Unix(), duration: 900, sport: new(223)})
		entry := &catalogEntry{RoundSegments: []roundSegment{{
			ByteOffset: 0, HeaderTime: "2026-10-16T08:00:00Z",
		}}}
		rows, _, err := parseWorkoutSummaries(withStart, window, entry)
		if err != nil {
			t.Fatalf("parse summary: %v", err)
		}
		if len(rows) != 1 || !rows[0].StartedAt.Equal(start) {
			t.Fatalf("rows = %+v, want the field 2.1 start", rows)
		}
		wantOptionalInt64(t, "track_id", rows[0].TrackID, start.Unix())
	})

	t.Run("missing anchor keeps the summary raw", func(t *testing.T) {
		rows, result, err := parseWorkoutSummaries(raw, window, nil)
		if err != nil {
			t.Fatalf("parse summary: %v", err)
		}
		if len(rows) != 0 || result.Dropped != 1 {
			t.Fatalf("rows=%v result=%+v, want the summary dropped", rows, result)
		}
	})

	t.Run("segments anchor summaries by byte offset", func(t *testing.T) {
		first := encodeWorkout(workoutSpec{omitStart: true, duration: 300, sport: new(92)})
		second := encodeWorkout(workoutSpec{omitStart: true, duration: 400, sport: new(223)})
		combined := append(first, second...)
		starts := markerOffsets(combined, workoutVersionMarker)
		if len(starts) != 2 {
			t.Fatalf("marker offsets = %v, want two summaries", starts)
		}
		later := start.Add(2 * time.Hour)
		entry := &catalogEntry{RoundSegments: []roundSegment{
			{ByteOffset: 0, HeaderTime: start.Format(time.RFC3339)},
			{ByteOffset: starts[1] - 2, HeaderTime: later.Format(time.RFC3339)},
		}}
		rows, result, err := parseWorkoutSummaries(combined, Window{Now: later.Add(time.Hour)}, entry)
		if err != nil {
			t.Fatalf("parse summaries: %v", err)
		}
		if len(rows) != 2 || result.Rows != 2 {
			t.Fatalf("rows=%v result=%+v, want two workouts", rows, result)
		}
		if !rows[0].StartedAt.Equal(start) || !rows[1].StartedAt.Equal(later) {
			t.Fatalf("starts = %s, %s, want the two page anchors", rows[0].StartedAt, rows[1].StartedAt)
		}
	})
}
