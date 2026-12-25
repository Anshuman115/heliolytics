// Package rebuild replays one disposable test database into a different empty one.
package rebuild

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil/disposable"
)

var ErrSameDatabase = errors.New("rebuild source and target are the same database")

// Database must come from live Docker inspection and the owner-only identity query.
type Database struct {
	disposable.Database
	Identity store.DatabaseIdentity
}

type Scope struct {
	Source Database
	Target Database
}

const (
	smokeSource    = "heliolytics_smoke"
	replayPageSize = 100
)

var (
	testDatabaseName    = regexp.MustCompile(`^heliolytics_test_[0-9a-f]{16}$`)
	rebuildSourceName   = regexp.MustCompile(`^heliolytics_rebuild_source_[0-9a-z]{1,32}$`)
	rebuildTargetName   = regexp.MustCompile(`^heliolytics_rebuild_target(_[0-9a-z]{1,32})?$`)
	errTargetNotFresh   = errors.New("rebuild target is not a fresh database with the current schema")
	errIdentityMismatch = errors.New("rebuild resource identity mismatch")
)

// All is restricted to distinct disposable test databases with an empty target.
func All(ctx context.Context, source, target *store.Store, scope Scope,
	log func(string)) error {
	if err := scope.Source.validate("source"); err != nil {
		return err
	}
	if err := scope.Target.validate("target"); err != nil {
		return err
	}
	if scope.Source.Identity == scope.Target.Identity {
		return ErrSameDatabase
	}
	if err := verifyIdentity(ctx, source, scope.Source, "source"); err != nil {
		return err
	}
	if err := verifyIdentity(ctx, target, scope.Target, "target"); err != nil {
		return err
	}
	logf(log, "rebuild: scope verified, replaying source into the empty target")

	return source.WithReadOnlyTx(ctx, func(src *store.Tx) error {
		profile, err := src.GetProfile(ctx)
		if err != nil {
			return err
		}
		goals, err := src.GetGoals(ctx)
		if err != nil {
			return err
		}
		checkIns, err := src.ListCheckIns(ctx)
		if err != nil {
			return err
		}
		notes, err := src.ListNotes(ctx)
		if err != nil {
			return err
		}
		sleepEdits, err := src.ListSleepEdits(ctx)
		if err != nil {
			return err
		}
		sleepPlan, err := src.GetSleepPlan(ctx)
		if err != nil {
			return err
		}
		habitWeeks, err := src.ListHabitWeekDays(ctx)
		if err != nil {
			return err
		}
		phoneWorkouts, err := src.ListPhoneWorkouts(ctx)
		if err != nil {
			return err
		}
		phoneSamples, err := src.ListAllPhoneWorkoutSamples(ctx)
		if err != nil {
			return err
		}
		samplesByClient := make(map[string][]store.PhoneWorkoutSample)
		for _, sample := range phoneSamples {
			samplesByClient[sample.ClientID] = append(samplesByClient[sample.ClientID], sample.PhoneWorkoutSample)
		}
		var phoneDays []time.Time
		for i := range phoneWorkouts {
			phoneWorkouts[i].Samples = samplesByClient[phoneWorkouts[i].ClientID]
			phoneDays = append(phoneDays, store.PhoneWorkoutDays(phoneWorkouts[i])...)
		}
		workoutPlans, err := src.ListWorkoutPlans(ctx)
		if err != nil {
			return err
		}
		manualWorkouts, err := src.ListManualWorkouts(ctx)
		if err != nil {
			return err
		}
		activityEdits, err := src.ListActivityEdits(ctx)
		if err != nil {
			return err
		}
		var activityDays []time.Time
		for _, manual := range manualWorkouts {
			activityDays = append(activityDays, manual.Days()...)
		}
		for _, edit := range activityEdits {
			if edit.EditedStart != nil {
				activityDays = append(activityDays, health.DayOf(*edit.EditedStart))
			}
			if edit.EditedEnd != nil {
				activityDays = append(activityDays, health.DayOf(*edit.EditedEnd))
			}
		}
		return target.WithTx(ctx, func(dst *store.Tx) error {
			fresh, err := dst.IsFreshTarget(ctx)
			if err != nil {
				return err
			}
			if !fresh {
				return errTargetNotFresh
			}
			if err := dst.PutProfile(ctx, profile); err != nil {
				return err
			}
			if err := dst.SetProfileRevision(ctx, profile.Revision); err != nil {
				return err
			}
			if goals != nil {
				if err := dst.PutGoals(ctx, *goals); err != nil {
					return err
				}
			}
			for _, checkIn := range checkIns {
				if err := dst.PutCheckIn(ctx, checkIn.Day, checkIn.Score, checkIn.AnsweredAt); err != nil {
					return err
				}
			}
			for _, note := range notes {
				if err := dst.PutNote(ctx, note.Day, note.Slot, note.Text); err != nil {
					return err
				}
			}
			for _, edit := range sleepEdits {
				if err := dst.PutSleepEditRow(ctx, edit); err != nil {
					return err
				}
			}
			if sleepPlan != nil {
				if err := dst.PutSleepPlan(ctx, *sleepPlan); err != nil {
					return err
				}
			}
			for _, workout := range phoneWorkouts {
				if err := dst.PutPhoneWorkoutRow(ctx, workout); err != nil {
					return err
				}
				if err := dst.ReplacePhoneWorkoutSamples(ctx, workout.ClientID, workout.Samples); err != nil {
					return err
				}
			}
			for _, plan := range workoutPlans {
				if err := dst.PutWorkoutPlanRow(ctx, plan); err != nil {
					return err
				}
			}
			for _, manual := range manualWorkouts {
				if err := dst.PutManualWorkoutRow(ctx, manual); err != nil {
					return err
				}
			}
			for _, edit := range activityEdits {
				if err := dst.PutActivityEditRow(ctx, edit); err != nil {
					return err
				}
			}
			if err := replay(ctx, src, dst, log, append(phoneDays, activityDays...)); err != nil {
				return err
			}
			for _, asOf := range habitWeeks {
				if err := dst.SaveHabitWeek(ctx, asOf); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

// replay stores every source session in ingest order, then rolls up the
// combined mutation once.
func replay(ctx context.Context, src, dst *store.Tx, log func(string), extraDays []time.Time) error {
	var (
		days     []time.Time
		spans    []health.InstantInterval
		changed  bool
		cursor   *store.ReplayCursor
		last     store.SessionMeta
		replayed int
	)
	for {
		page, err := src.ReadReplaySessions(ctx, cursor, replayPageSize)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		for _, session := range page {
			mutation, err := ingest.Persist(ctx, dst, session.Meta, session.Catalog, session.Blobs)
			if err != nil {
				return err
			}
			if session.Response != nil {
				if err := dst.SaveIngestResult(ctx, session.Meta.ID, session.Response); err != nil {
					return err
				}
			}
			if mutation.Changed {
				changed = true
				days = append(days, mutation.Days...)
				spans = append(spans, mutation.Intervals...)
			}
			last = session.Meta.Normalized()
			replayed++
		}
		cursor = &store.ReplayCursor{EndedAt: last.EndedAt, SessionID: last.ID}
	}
	logf(log, fmt.Sprintf("rebuild: replayed %d sessions", replayed))

	days = append(days, extraDays...)
	if !changed && len(days) == 0 {
		return nil
	}
	var auto *rollup.AutoTrigger
	if changed {
		auto = &rollup.AutoTrigger{SessionID: last.ID, ObservedAt: last.EndedAt}
	}
	return rollup.Run(ctx, dst, rollup.RunInput{
		TouchedDays:       days,
		MutationIntervals: spans,
		Auto:              auto,
	})
}

func (d Database) validate(role string) error {
	if d.ContainerID == "" {
		return fmt.Errorf("rebuild %s: disposable container id required", role)
	}
	if d.Project == "" || d.Project == disposable.ProductionProject {
		return fmt.Errorf("rebuild %s: disposable test project label required", role)
	}
	if d.Volume == "" || d.Volume == disposable.ProductionVolume {
		return fmt.Errorf("rebuild %s: disposable data volume required", role)
	}
	if d.Host != "127.0.0.1" && d.Host != "::1" {
		return fmt.Errorf("rebuild %s: loopback host required", role)
	}
	if d.Port <= 0 || d.Port > 65535 {
		return fmt.Errorf("rebuild %s: mapped loopback port required", role)
	}
	if d.Identity.SystemIdentifier == "" || d.Identity.DatabaseOID == 0 || d.Identity.Database == "" {
		return fmt.Errorf("rebuild %s: cluster identity required", role)
	}
	if d.SystemIdentifier != d.Identity.SystemIdentifier {
		return fmt.Errorf("rebuild %s: database system identifier %q is not the container cluster %q",
			role, d.Identity.SystemIdentifier, d.SystemIdentifier)
	}
	if !allowedDatabaseName(role, d.Identity.Database) {
		return fmt.Errorf("rebuild %s: database %q is not an allowed disposable name", role, d.Identity.Database)
	}
	return nil
}

func allowedDatabaseName(role, name string) bool {
	if name == disposable.ProductionDatabase {
		return false
	}
	if testDatabaseName.MatchString(name) {
		return true
	}
	if role == "source" {
		return rebuildSourceName.MatchString(name) || name == smokeSource
	}
	return rebuildTargetName.MatchString(name)
}

func verifyIdentity(ctx context.Context, st *store.Store, want Database, role string) error {
	got, err := st.Identity(ctx)
	if err != nil {
		return fmt.Errorf("rebuild %s identity: %w", role, err)
	}
	if got != want.Identity {
		return fmt.Errorf("%w: %s", errIdentityMismatch, role)
	}
	return nil
}

func logf(log func(string), message string) {
	if log != nil {
		log(message)
	}
}
