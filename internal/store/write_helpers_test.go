package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func writeTable[T any, V comparable](ctx context.Context, t *Tx, table sampleTable[T, V], rows []T,
	sessionID string, observedAt time.Time) (Mutation, error) {
	b := newMutation()
	if err := writeSamples(ctx, t.q, table, rows, sessionID, normInstant(observedAt), b); err != nil {
		return Mutation{}, err
	}
	return b.result(), nil
}

func (t *Tx) writeHeartRate(ctx context.Context, rows []health.HeartRateSample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, heartRateTable, rows, sessionID, observedAt)
}

func (t *Tx) writeSteps(ctx context.Context, rows []health.StepSample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, stepTable, rows, sessionID, observedAt)
}

func (t *Tx) writeTemperature(ctx context.Context, rows []health.TemperatureSample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, temperatureTable, rows, sessionID, observedAt)
}

func (t *Tx) writeHRV(ctx context.Context, rows []health.HRVSample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, hrvTable, rows, sessionID, observedAt)
}

func (t *Tx) writeStress(ctx context.Context, rows []health.StressSample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, stressTable, rows, sessionID, observedAt)
}

func (t *Tx) writeResp(ctx context.Context, rows []health.RespSample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, respTable, rows, sessionID, observedAt)
}

func (t *Tx) writeSpO2(ctx context.Context, rows []health.SpO2Sample, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, spo2Table, rows, sessionID, observedAt)
}

func (t *Tx) writePAI(ctx context.Context, rows []health.PAIScore, sessionID string, observedAt time.Time) (Mutation, error) {
	return writeTable(ctx, t, paiTable, rows, sessionID, observedAt)
}

func (t *Tx) writeSleep(ctx context.Context, rows []health.SleepRow, sessionID string, observedAt time.Time, retry bool) (Mutation, error) {
	b := newMutation()
	if err := writeCandidates(ctx, t.q, sleepTable, rows, sessionID, normInstant(observedAt), retry, b); err != nil {
		return Mutation{}, err
	}
	return b.result(), nil
}

func (t *Tx) writeWorkouts(ctx context.Context, rows []health.ActivityRow, sessionID string, observedAt time.Time, retry bool) (Mutation, error) {
	b := newMutation()
	if err := writeCandidates(ctx, t.q, workoutTable, rows, sessionID, normInstant(observedAt), retry, b); err != nil {
		return Mutation{}, err
	}
	return b.result(), nil
}
