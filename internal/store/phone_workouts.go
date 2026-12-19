package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type PhoneWorkoutSample struct {
	Seq       int
	TS        time.Time
	Lat       *float64
	LNG       *float64
	AccM      *int
	HR        *int
	DistanceM *int
}

type PhoneWorkout struct {
	ClientID      string
	ID            string
	SportID       string
	SportFamily   *string
	State         string
	StartedAt     time.Time
	EndedAt       *time.Time
	DistanceM     *int
	PaceSecPerKm  *int
	ElapsedSec    *int
	Steps         *int
	Effort        *int
	Plan          []byte
	Events        []byte
	PeakHRByRound []byte
	Laps          []byte
	Pauses        []byte
	RequestHash   [32]byte
	UpdatedAt     time.Time
	Samples       []PhoneWorkoutSample
}

type PhoneWorkoutWrite struct {
	ClientID      string
	SportID       string
	SportFamily   *string
	State         string
	StartedAt     time.Time
	EndedAt       *time.Time
	DistanceM     *int
	PaceSecPerKm  *int
	ElapsedSec    *int
	Steps         *int
	Effort        *int
	Plan          []byte
	Events        []byte
	PeakHRByRound []byte
	Laps          []byte
	Pauses        []byte
	RequestHash   [32]byte
	Samples       []PhoneWorkoutSample
}

type PhoneWorkoutSave struct {
	Workout PhoneWorkout
	Changed bool
	Days    []time.Time
}

type PhoneWorkoutSampleRow struct {
	ClientID string
	PhoneWorkoutSample
}

type PhoneHRSample struct {
	At  time.Time
	BPM int
}

type PhoneWorkoutEnergy struct {
	Start time.Time
	End   time.Time
	HR    []PhoneHRSample
}

func phoneWorkoutID(clientID string) string {
	sum := sha256.Sum256([]byte("phone-workout:" + clientID))
	return "act_" + hex.EncodeToString(sum[:8])
}

func (s *Store) GetPhoneWorkout(ctx context.Context, clientID string) (*PhoneWorkout, error) {
	return getPhoneWorkout(ctx, s.q, clientID)
}

func (t *Tx) GetPhoneWorkout(ctx context.Context, clientID string) (*PhoneWorkout, error) {
	return getPhoneWorkout(ctx, t.q, clientID)
}

func getPhoneWorkout(ctx context.Context, q *db.Queries, clientID string) (*PhoneWorkout, error) {
	row, err := q.GetPhoneWorkout(ctx, clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sampleRows, err := q.ListPhoneWorkoutSamples(ctx, clientID)
	if err != nil {
		return nil, err
	}
	workout := phoneWorkoutOf(row, sampleRows)
	return &workout, nil
}

func phoneWorkoutOf(row db.PhoneWorkout, sampleRows []db.ListPhoneWorkoutSamplesRow) PhoneWorkout {
	workout := PhoneWorkout{
		ClientID:      row.ClientID,
		ID:            row.ID,
		SportID:       row.SportID,
		SportFamily:   textVal(row.SportFamily),
		State:         row.State,
		StartedAt:     row.StartedAt.Time.UTC(),
		EndedAt:       tsTime(row.EndedAt),
		DistanceM:     int4Val(row.DistanceM),
		PaceSecPerKm:  int4Val(row.PaceSecPerKm),
		ElapsedSec:    int4Val(row.ElapsedSec),
		Steps:         int4Val(row.Steps),
		Effort:        int4Val(row.Effort),
		Plan:          nullableJSON(row.Plan),
		Events:        jsonPayload(row.Events),
		PeakHRByRound: jsonPayload(row.PeakHrByRound),
		Laps:          jsonPayload(row.Laps),
		Pauses:        jsonPayload(row.Pauses),
		UpdatedAt:     row.UpdatedAt.Time.UTC(),
		Samples:       make([]PhoneWorkoutSample, 0, len(sampleRows)),
	}
	copy(workout.RequestHash[:], row.RequestHash)
	for _, sample := range sampleRows {
		workout.Samples = append(workout.Samples, PhoneWorkoutSample{
			Seq:       int(sample.Seq),
			TS:        sample.Ts.Time.UTC(),
			Lat:       float8Val(sample.Lat),
			LNG:       float8Val(sample.Lng),
			AccM:      int4Val(sample.AccM),
			HR:        int4Val(sample.Hr),
			DistanceM: int4Val(sample.DistanceM),
		})
	}
	return workout
}

func nullableJSON(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}
	return append([]byte(nil), raw...)
}

func jsonPayload(raw []byte) []byte {
	payload := nullableJSON(raw)
	if payload == nil {
		return []byte("[]")
	}
	return payload
}

func float8Val(v pgtype.Float8) *float64 {
	if !v.Valid {
		return nil
	}
	return new(v.Float64)
}

func phoneWorkoutParams(w PhoneWorkout) db.UpsertPhoneWorkoutParams {
	plan := pgtype.Text{}
	if len(w.Plan) > 0 {
		plan = pgtype.Text{String: string(w.Plan), Valid: true}
	}
	return db.UpsertPhoneWorkoutParams{
		ClientID:      w.ClientID,
		ID:            w.ID,
		SportID:       w.SportID,
		SportFamily:   textPtr(w.SportFamily),
		State:         w.State,
		StartedAt:     tsAt(w.StartedAt),
		EndedAt:       tsPtr(w.EndedAt),
		DistanceM:     int4Ptr(w.DistanceM),
		PaceSecPerKm:  int4Ptr(w.PaceSecPerKm),
		ElapsedSec:    int4Ptr(w.ElapsedSec),
		Steps:         int4Ptr(w.Steps),
		Effort:        int4Ptr(w.Effort),
		Plan:          plan,
		Events:        jsonArray(w.Events),
		PeakHrByRound: jsonArray(w.PeakHRByRound),
		Laps:          jsonArray(w.Laps),
		Pauses:        jsonArray(w.Pauses),
		RequestHash:   append([]byte(nil), w.RequestHash[:]...),
		UpdatedAt:     tsAt(w.UpdatedAt),
	}
}

func jsonArray(raw []byte) []byte {
	if len(raw) == 0 {
		return []byte("[]")
	}
	return raw
}

func (t *Tx) SavePhoneWorkout(ctx context.Context, in PhoneWorkoutWrite, now time.Time) (PhoneWorkoutSave, error) {
	existing, err := getPhoneWorkout(ctx, t.q, in.ClientID)
	if err != nil {
		return PhoneWorkoutSave{}, err
	}
	if existing != nil {
		if existing.RequestHash == in.RequestHash {
			return PhoneWorkoutSave{Workout: *existing}, nil
		}
		if existing.State == "finished" && in.State != "finished" {
			return PhoneWorkoutSave{Workout: *existing}, nil
		}
	}
	workout := PhoneWorkout{
		ClientID:      in.ClientID,
		ID:            phoneWorkoutID(in.ClientID),
		SportID:       in.SportID,
		SportFamily:   in.SportFamily,
		State:         in.State,
		StartedAt:     normInstant(in.StartedAt),
		EndedAt:       normOptionalInstant(in.EndedAt),
		DistanceM:     in.DistanceM,
		PaceSecPerKm:  in.PaceSecPerKm,
		ElapsedSec:    in.ElapsedSec,
		Steps:         in.Steps,
		Effort:        in.Effort,
		Plan:          in.Plan,
		Events:        jsonArray(in.Events),
		PeakHRByRound: jsonArray(in.PeakHRByRound),
		Laps:          jsonArray(in.Laps),
		Pauses:        jsonArray(in.Pauses),
		RequestHash:   in.RequestHash,
		UpdatedAt:     normInstant(now),
		Samples:       make([]PhoneWorkoutSample, 0, len(in.Samples)),
	}
	if existing != nil {
		workout.ID = existing.ID
	}
	for _, sample := range in.Samples {
		sample.TS = normInstant(sample.TS)
		workout.Samples = append(workout.Samples, sample)
	}
	if err := t.q.UpsertPhoneWorkout(ctx, phoneWorkoutParams(workout)); err != nil {
		return PhoneWorkoutSave{}, err
	}
	if existing != nil {
		if err := t.q.DeletePhoneWorkoutSamples(ctx, in.ClientID); err != nil {
			return PhoneWorkoutSave{}, err
		}
	}
	if err := insertPhoneWorkoutSamples(ctx, t.q, workout.ClientID, workout.Samples); err != nil {
		return PhoneWorkoutSave{}, err
	}
	stored, err := getPhoneWorkout(ctx, t.q, in.ClientID)
	if err != nil {
		return PhoneWorkoutSave{}, err
	}
	if stored == nil {
		return PhoneWorkoutSave{}, invalidRow("phone_workouts", "stored snapshot missing")
	}
	var days []time.Time
	if existing != nil {
		days = append(days, PhoneWorkoutDays(*existing)...)
	}
	days = append(days, PhoneWorkoutDays(*stored)...)
	days = uniqueDays(days)
	return PhoneWorkoutSave{Workout: *stored, Changed: len(days) > 0 && (workout.State == "finished" || (existing != nil && existing.State == "finished")), Days: days}, nil
}

func normOptionalInstant(v *time.Time) *time.Time {
	if v == nil {
		return nil
	}
	t := normInstant(*v)
	return &t
}

func insertPhoneWorkoutSamples(ctx context.Context, q *db.Queries, clientID string, samples []PhoneWorkoutSample) error {
	if len(samples) == 0 {
		return nil
	}
	rows := make([]phoneWorkoutSampleInsert, 0, len(samples))
	for _, sample := range samples {
		rows = append(rows, phoneWorkoutSampleInsert{
			ClientID:  clientID,
			Seq:       int32(sample.Seq),
			TS:        sample.TS.UTC(),
			Lat:       sample.Lat,
			LNG:       sample.LNG,
			AccM:      sample.AccM,
			HR:        sample.HR,
			DistanceM: sample.DistanceM,
		})
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return q.InsertPhoneWorkoutSamples(ctx, payload)
}

type phoneWorkoutSampleInsert struct {
	ClientID  string    `json:"client_id"`
	Seq       int32     `json:"seq"`
	TS        time.Time `json:"ts"`
	Lat       *float64  `json:"lat,omitempty"`
	LNG       *float64  `json:"lng,omitempty"`
	AccM      *int      `json:"acc_m,omitempty"`
	HR        *int      `json:"hr,omitempty"`
	DistanceM *int      `json:"distance_m,omitempty"`
}

// PhoneWorkoutDays returns every IST day a finished workout touches.
func PhoneWorkoutDays(w PhoneWorkout) []time.Time {
	if w.State != "finished" {
		return nil
	}
	days := []time.Time{health.DayOf(w.StartedAt)}
	if w.EndedAt != nil && w.EndedAt.After(w.StartedAt) {
		last := health.DayOf(w.EndedAt.Add(-time.Nanosecond))
		for day := health.DayOf(w.StartedAt); !day.After(last); day = day.AddDate(0, 0, 1) {
			days = append(days, day)
		}
	}
	for _, sample := range w.Samples {
		days = append(days, health.DayOf(sample.TS))
	}
	return uniqueDays(days)
}

func (t *Tx) ListPhoneWorkouts(ctx context.Context) ([]PhoneWorkout, error) {
	rows, err := t.q.ListPhoneWorkouts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PhoneWorkout, 0, len(rows))
	for _, row := range rows {
		out = append(out, phoneWorkoutOf(row, nil))
	}
	return out, nil
}

func (t *Tx) ListAllPhoneWorkoutSamples(ctx context.Context) ([]PhoneWorkoutSampleRow, error) {
	rows, err := t.q.ListAllPhoneWorkoutSamples(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PhoneWorkoutSampleRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, PhoneWorkoutSampleRow{
			ClientID: row.ClientID,
			PhoneWorkoutSample: PhoneWorkoutSample{
				Seq:       int(row.Seq),
				TS:        row.Ts.Time.UTC(),
				Lat:       float8Val(row.Lat),
				LNG:       float8Val(row.Lng),
				AccM:      int4Val(row.AccM),
				HR:        int4Val(row.Hr),
				DistanceM: int4Val(row.DistanceM),
			},
		})
	}
	return out, nil
}

func (t *Tx) PutPhoneWorkoutRow(ctx context.Context, w PhoneWorkout) error {
	w.UpdatedAt = normInstant(w.UpdatedAt)
	w.StartedAt = normInstant(w.StartedAt)
	return t.q.UpsertPhoneWorkout(ctx, phoneWorkoutParams(w))
}

func (t *Tx) ReplacePhoneWorkoutSamples(ctx context.Context, clientID string, samples []PhoneWorkoutSample) error {
	if err := t.q.DeletePhoneWorkoutSamples(ctx, clientID); err != nil {
		return err
	}
	return insertPhoneWorkoutSamples(ctx, t.q, clientID, samples)
}
