package store

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

const (
	ActivityOriginStrap  = "strap"
	ActivityOriginPhone  = "phone"
	ActivityOriginManual = "manual"
)

// ServedActivity is one activity with the user edit overlay applied.
type ServedActivity struct {
	ID            string
	Origin        string
	Kind          string
	Row           health.ActivityRow
	OriginalKind  string
	OriginalStart time.Time
	OriginalEnd   time.Time
	SportID       *string
	DistanceM     *int
	Sets          *int
	ClientID      string
	Events        []byte
	Pauses        []byte
	Edit          *ActivityEdit
	// StrapCopy is the strap workout joined into a phone workout, unedited.
	StrapCopy *health.ActivityRow
}

// DurationSec is the served span minus the pauses inside it, and at most the
// strap's active time.
func (a ServedActivity) DurationSec() (int, error) {
	var pauses []health.Pause
	if len(a.Pauses) > 0 {
		if err := json.Unmarshal(a.Pauses, &pauses); err != nil {
			return 0, err
		}
	}
	start, end := a.Row.StartedAt, a.Row.EndedAt
	seconds := int(health.ActiveDuration(health.PauseIntervals(pauses, end), start, end) / time.Second)
	if active := a.Row.ExerciseDurationS; active != nil {
		seconds = min(seconds, *active)
	}
	return seconds, nil
}

// ActivityID is a parsed activity wire id.
type ActivityID struct {
	ID     string
	Origin string
	Kind   string
	Unix   int64
}

func ParseActivityID(id string) (ActivityID, bool) {
	if len(id) == 20 && (strings.HasPrefix(id, "act_") || strings.HasPrefix(id, "man_")) {
		for i := 4; i < len(id); i++ {
			c := id[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return ActivityID{}, false
			}
		}
		origin := ActivityOriginPhone
		if strings.HasPrefix(id, "man_") {
			origin = ActivityOriginManual
		}
		return ActivityID{ID: id, Origin: origin, Kind: health.KindWorkout}, true
	}
	if len(id) < 2 || (id[0] != 'w' && id[0] != 'u') {
		return ActivityID{}, false
	}
	seconds, err := strconv.ParseInt(id[1:], 10, 64)
	if err != nil || seconds < 0 || strconv.FormatInt(seconds, 10) != id[1:] {
		return ActivityID{}, false
	}
	kind := health.KindWorkout
	if id[0] == 'u' {
		kind = health.KindAuto
	}
	return ActivityID{ID: id, Origin: ActivityOriginStrap, Kind: kind, Unix: seconds}, true
}

type phoneActivitySource struct {
	id        string
	clientID  string
	sportID   string
	state     string
	startedAt time.Time
	endedAt   *time.Time
	distanceM *int
	steps     *int
	events    []byte
	pauses    []byte
}

func servedStrapActivity(row health.ActivityRow, edit *ActivityEdit) (ServedActivity, bool) {
	if edit != nil && edit.DeletedAt != nil {
		return ServedActivity{}, false
	}
	servedRow := row
	if edit != nil && edit.EditedStart != nil && edit.EditedEnd != nil {
		servedRow.StartedAt, servedRow.EndedAt = *edit.EditedStart, *edit.EditedEnd
	}
	servedKind := row.Kind
	if edit != nil && edit.Kept && row.Kind == health.KindAuto {
		servedKind = health.KindWorkout
	}
	servedRow.Kind = servedKind
	return ServedActivity{
		ID:            activityIDOf(row.Kind, row.StartedAt),
		Origin:        ActivityOriginStrap,
		Kind:          servedKind,
		Row:           servedRow,
		OriginalKind:  row.Kind,
		OriginalStart: row.StartedAt.UTC(),
		OriginalEnd:   row.EndedAt.UTC(),
		Edit:          edit,
	}, true
}

func servedPhoneActivity(src phoneActivitySource, edit *ActivityEdit) (ServedActivity, bool) {
	if src.state != "finished" || src.endedAt == nil {
		return ServedActivity{}, false
	}
	if edit != nil && edit.DeletedAt != nil {
		return ServedActivity{}, false
	}
	startedAt, endedAt := src.startedAt.UTC(), src.endedAt.UTC()
	if edit != nil && edit.EditedStart != nil && edit.EditedEnd != nil {
		startedAt, endedAt = *edit.EditedStart, *edit.EditedEnd
	}
	row := health.ActivityRow{
		StartedAt: startedAt,
		EndedAt:   endedAt,
		Kind:      health.KindWorkout,
		Steps:     src.steps,
	}
	return ServedActivity{
		ID:            src.id,
		Origin:        ActivityOriginPhone,
		Kind:          health.KindWorkout,
		Row:           row,
		OriginalKind:  health.KindWorkout,
		OriginalStart: src.startedAt.UTC(),
		OriginalEnd:   src.endedAt.UTC(),
		SportID:       new(src.sportID),
		ClientID:      src.clientID,
		DistanceM:     src.distanceM,
		Sets:          setEventCount(src.events),
		Events:        src.events,
		Pauses:        src.pauses,
		Edit:          edit,
	}, true
}

func servedManualActivity(workout ManualWorkout, edit *ActivityEdit) (ServedActivity, bool) {
	if edit != nil && edit.DeletedAt != nil {
		return ServedActivity{}, false
	}
	startedAt, endedAt := workout.StartedAt.UTC(), workout.EndedAt.UTC()
	if edit != nil && edit.EditedStart != nil && edit.EditedEnd != nil {
		startedAt, endedAt = *edit.EditedStart, *edit.EditedEnd
	}
	row := health.ActivityRow{
		StartedAt: startedAt,
		EndedAt:   endedAt,
		Kind:      health.KindWorkout,
	}
	return ServedActivity{
		ID:            workout.ID,
		Origin:        ActivityOriginManual,
		Kind:          health.KindWorkout,
		Row:           row,
		OriginalKind:  health.KindWorkout,
		OriginalStart: workout.StartedAt.UTC(),
		OriginalEnd:   workout.EndedAt.UTC(),
		SportID:       new(workout.SportID),
		Edit:          edit,
	}, true
}

// fillPhoneSampleStats marks a phone workout with samples inside its served
// bounds as having detail and sets its average, max and min HR (null without HR).
func fillPhoneSampleStats(ctx context.Context, q *db.Queries, acts []ServedActivity) error {
	var params db.PhoneWorkoutSampleStatsParams
	index := map[string]int{}
	for i, a := range acts {
		if a.Origin != ActivityOriginPhone {
			continue
		}
		index[a.ClientID] = i
		params.ClientIds = append(params.ClientIds, a.ClientID)
		params.Starts = append(params.Starts, tsAt(a.Row.StartedAt))
		params.Ends = append(params.Ends, tsAt(a.Row.EndedAt))
	}
	if len(params.ClientIds) == 0 {
		return nil
	}
	rows, err := q.PhoneWorkoutSampleStats(ctx, params)
	if err != nil {
		return err
	}
	for _, r := range rows {
		row := &acts[index[r.ClientID]].Row
		row.HasDetail = true
		if r.HrSamples > 0 {
			row.AvgHR, row.MaxHR, row.MinHR = new(int(r.AvgHr)), new(int(r.MaxHr)), new(int(r.MinHr))
		}
	}
	return nil
}

// ManualHeartRate returns the strap's minute heart rate inside the served
// bounds of each manual workout, by workout id, oldest first.
func (s *Store) ManualHeartRate(ctx context.Context, acts ...ServedActivity) (map[string][]health.HeartRateSample, error) {
	return manualHeartRate(ctx, s.q, acts)
}

func manualHeartRate(ctx context.Context, q *db.Queries, acts []ServedActivity) (map[string][]health.HeartRateSample, error) {
	var params db.ListHeartRateMinutesInWindowsParams
	for _, a := range acts {
		if a.Origin != ActivityOriginManual {
			continue
		}
		params.Ids = append(params.Ids, a.ID)
		params.Starts = append(params.Starts, tsAt(a.Row.StartedAt))
		params.Ends = append(params.Ends, tsAt(a.Row.EndedAt))
	}
	if len(params.Ids) == 0 {
		return nil, nil
	}
	rows, err := q.ListHeartRateMinutesInWindows(ctx, params)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]health.HeartRateSample, len(params.Ids))
	for _, r := range rows {
		out[r.ID] = append(out[r.ID], health.HeartRateSample{At: r.SampledAt.Time.UTC(), BPM: int(r.Bpm)})
	}
	return out, nil
}

// fillManualHeartRate gives a manual workout the average, max and min of the
// heart rate the strap stored during it, and marks it as having detail.
func fillManualHeartRate(ctx context.Context, q *db.Queries, acts []ServedActivity) error {
	samples, err := manualHeartRate(ctx, q, acts)
	if err != nil {
		return err
	}
	for i := range acts {
		own := samples[acts[i].ID]
		if len(own) == 0 {
			continue
		}
		sum, high, low := 0, own[0].BPM, own[0].BPM
		for _, sample := range own {
			sum += sample.BPM
			high, low = max(high, sample.BPM), min(low, sample.BPM)
		}
		row := &acts[i].Row
		row.HasDetail = true
		row.AvgHR = new(int(math.Round(float64(sum) / float64(len(own)))))
		row.MaxHR, row.MinHR = new(high), new(low)
	}
	return nil
}

func (s *Store) ListServedActivities(ctx context.Context, from, to time.Time) ([]ServedActivity, error) {
	return listServedActivities(ctx, s.q, from, to)
}

func listServedActivities(ctx context.Context, q *db.Queries, from, to time.Time) ([]ServedActivity, error) {
	copies, err := readWorkoutCopies(ctx, q, from, to)
	if err != nil {
		return nil, err
	}
	manualRows, err := q.ListManualWorkoutsOverlapping(ctx,
		db.ListManualWorkoutsOverlappingParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(copies.straps)+len(copies.phones)+len(manualRows))
	strapIDs := make([]string, len(copies.straps))
	for i, row := range copies.straps {
		strapIDs[i] = activityIDOf(row.Kind, row.StartedAt)
		ids = append(ids, strapIDs[i])
	}
	for _, r := range copies.phones {
		ids = append(ids, r.ID)
	}
	for _, r := range manualRows {
		ids = append(ids, r.ID)
	}
	edits, err := activityEditsByIDs(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	within := func(start, end time.Time) bool { return start.Before(to) && end.After(from) }
	joinedStraps := copies.joinedStrapIDs()
	out := make([]ServedActivity, 0, len(ids))
	for i, row := range copies.straps {
		if joinedStraps[strapIDs[i]] || !within(row.StartedAt, row.EndedAt) {
			continue
		}
		if served, ok := servedStrapActivity(row, edits[strapIDs[i]]); ok {
			out = append(out, served)
		}
	}
	for _, r := range copies.phones {
		strap := copies.joined[r.ID]
		if !within(r.StartedAt.Time, r.EndedAt.Time) && !within(strap.StartedAt, strap.EndedAt) {
			continue
		}
		src := phoneActivitySource{
			id: r.ID, clientID: r.ClientID, sportID: r.SportID, state: "finished",
			startedAt: r.StartedAt.Time.UTC(), endedAt: tsTime(r.EndedAt),
			distanceM: int4Val(r.DistanceM), steps: int4Val(r.Steps),
			events: r.Events, pauses: r.Pauses,
		}
		if served, ok := servedPhoneActivity(src, edits[r.ID]); ok {
			out = append(out, served)
		}
	}
	for _, r := range manualRows {
		if served, ok := servedManualActivity(manualWorkoutOf(r), edits[r.ID]); ok {
			out = append(out, served)
		}
	}
	if err := fillPhoneSampleStats(ctx, q, out); err != nil {
		return nil, err
	}
	for i := range out {
		if strap, ok := copies.joined[out[i].ID]; ok {
			out[i].takeStrapCopy(strap)
		}
	}
	if err := fillManualHeartRate(ctx, q, out); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.Row.StartedAt.Equal(b.Row.StartedAt) {
			return a.Row.StartedAt.Before(b.Row.StartedAt)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
	return out, nil
}

// GetServedActivity returns the listed activity with id, nil when none is.
func (s *Store) GetServedActivity(ctx context.Context, id string) (*ServedActivity, error) {
	origin, err := getActivityOrigin(ctx, s.q, id)
	if err != nil || origin == nil {
		return nil, err
	}
	served, err := s.ListServedActivities(ctx, origin.Start, origin.Start.Add(time.Microsecond))
	if err != nil {
		return nil, err
	}
	for i := range served {
		if served[i].ID == id {
			return &served[i], nil
		}
	}
	return nil, nil
}
