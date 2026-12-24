package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// Upload is one immutable session envelope with its raw parts, the
// observations decoded from them and the submitted type codes.
type Upload struct {
	Meta                SessionMeta
	Catalog             []byte
	Blobs               []RawBlob
	Observations        health.Observations
	BatteryReadings     []health.BatteryReading
	BatteryModules      []health.BatteryModuleInfo
	LiveActivity        []health.LiveActivitySnapshot
	StrapAuthInfo       []health.StrapAuthInfo
	StrapConnectionSize []health.StrapConnectionSize
	TypeCodes           []string
	// Cursors are verified next START marks by part key; the caller has
	// already applied the complete-transfer rules.
	Cursors map[string]time.Time
}

// WriteUpload stores the envelope, reconciles its observations into the
// canonical tables and refreshes coverage for the submitted types. An exact
// retry of a stored envelope is legal and is processed again.
func (t *Tx) WriteUpload(ctx context.Context, u Upload) (Mutation, error) {
	retry, err := t.writeSession(ctx, u.Meta, u.Catalog, u.Blobs)
	if err != nil {
		return Mutation{}, err
	}
	meta := u.Meta.Normalized()
	b := newMutation()
	if err := t.writeObservations(ctx, meta.ID, meta.EndedAt, u.Observations, retry, b); err != nil {
		return Mutation{}, err
	}
	if err := t.linkWorkoutDetails(ctx, u.Observations); err != nil {
		return Mutation{}, err
	}
	if !retry {
		if err := t.writeBattery(ctx, meta, u.BatteryReadings, u.BatteryModules); err != nil {
			return Mutation{}, err
		}
		if err := t.writeLiveActivity(ctx, meta, u.LiveActivity); err != nil {
			return Mutation{}, err
		}
		if err := t.writeDeviceInfo(ctx, meta, u.StrapAuthInfo, u.StrapConnectionSize); err != nil {
			return Mutation{}, err
		}
	}
	if err := t.refreshTypeCoverage(ctx, u.TypeCodes); err != nil {
		return Mutation{}, err
	}
	if err := t.advanceCursors(ctx, u.Cursors); err != nil {
		return Mutation{}, err
	}
	return b.result(), nil
}

func (t *Tx) writeObservations(ctx context.Context, sessionID string, observedAt time.Time,
	o health.Observations, retry bool, b *mutationBuilder) error {
	q := t.q
	var wearChanged []time.Time
	writeWear := func() (err error) {
		if wearChanged, err = t.WearChangedMinutes(ctx, o.ActivityMinutes); err != nil {
			return err
		}
		return writeActivityMinutes(ctx, q, o.ActivityMinutes, sessionID, observedAt)
	}
	writes := []func() error{
		func() error { return writeSamples(ctx, q, heartRateTable, o.HeartRate, sessionID, observedAt, b) },
		func() error { return writeSamples(ctx, q, stepTable, o.Steps, sessionID, observedAt, b) },
		writeWear,
		func() error {
			return writeActivityDetailMinutes(ctx, q, o.ActivityDetail, sessionID, observedAt)
		},
		func() error { return writeSamples(ctx, q, temperatureTable, o.Temperature, sessionID, observedAt, b) },
		func() error { return writeSamples(ctx, q, hrvTable, o.HRV, sessionID, observedAt, b) },
		func() error { return writeSamples(ctx, q, sdnnTable, o.SDNN, sessionID, observedAt, b) },
		func() error {
			return writeSamples(ctx, q, sleepOxygenNightTable, o.SleepOxygenNights, sessionID, observedAt, b)
		},
		func() error {
			return writeSamples(ctx, q, sleepOxygenEventTable, o.SleepOxygenEvents, sessionID, observedAt, b)
		},
		func() error { return writeSamples(ctx, q, stressTable, o.Stress, sessionID, observedAt, b) },
		func() error { return writeSamples(ctx, q, respTable, o.Resp, sessionID, observedAt, b) },
		func() error { return writeSamples(ctx, q, spo2Table, o.SpO2, sessionID, observedAt, b) },
		func() error { return writeCandidates(ctx, q, sleepTable, o.Sleep, sessionID, observedAt, retry, b) },
		func() error {
			return writeCandidates(ctx, q, workoutTable, o.Workouts, sessionID, observedAt, retry, b)
		},
		func() error { return writePAIRecords(ctx, q, o.PAIRecords, sessionID, observedAt) },
		func() error { return writeSamples(ctx, q, paiTable, o.PAI, sessionID, observedAt, b) },
		func() error { return writeSamples(ctx, q, recoveryHRTable, o.RecoveryHR, sessionID, observedAt, b) },
		func() error {
			return writeSamples(ctx, q, workoutHRTable, o.WorkoutHRSamples, sessionID, observedAt, b)
		},
		func() error { return writeDailyHR(ctx, q, o, sessionID, observedAt, b) },
		func() error {
			return writeSamples(ctx, q, workoutEffectTable, o.WorkoutEffects, sessionID, observedAt, b)
		},
		func() error { return writeStrapReadiness(ctx, q, o.StrapReadiness, sessionID, observedAt) },
	}
	for _, write := range writes {
		if err := write(); err != nil {
			return err
		}
	}
	for _, at := range wearChanged {
		b.addPoint(at)
	}
	return nil
}
