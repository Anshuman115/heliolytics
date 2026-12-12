package store

import (
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	sampleBatchSize = 4096
	pointInterval   = time.Microsecond
)

type SessionMeta struct {
	ID         string
	DeviceMAC  string
	StartedAt  time.Time
	EndedAt    time.Time
	BatteryPct *int
	// ReceivedAt is the server clock the upload was parsed with. Zero lets the
	// database stamp the insert time; replay passes the stored value back.
	ReceivedAt time.Time
}

// Normalized returns envelope instants at the precision used for observation
// ordering and PostgreSQL persistence. Device measurement times are unchanged.
func (m SessionMeta) Normalized() SessionMeta {
	m.StartedAt = normInstant(m.StartedAt)
	m.EndedAt = normInstant(m.EndedAt)
	m.ReceivedAt = normInstant(m.ReceivedAt)
	return m
}

type RawBlob struct {
	TypeCode string
	SHA256   [32]byte
	Payload  []byte
}

type TemperatureReadRow struct {
	At      time.Time
	CentiC  int
	OnWrist bool
}

type Mutation struct {
	Days      []time.Time
	Intervals []health.InstantInterval
	Changed   bool
}

type DataCoverage struct {
	HasData      bool                  `json:"hasData"`
	LastIngestAt *time.Time            `json:"lastIngestAt"`
	DataThrough  *time.Time            `json:"dataThrough"`
	Types        map[string]*time.Time `json:"types"`
	// Cursors are confirmed transfer marks, independent of Types.
	Cursors map[string]time.Time `json:"cursors"`
}

type mutationBuilder struct {
	days  map[time.Time]struct{}
	spans []health.InstantInterval
}

func newMutation() *mutationBuilder {
	return &mutationBuilder{days: map[time.Time]struct{}{}}
}

func (m *mutationBuilder) addDay(d time.Time) {
	m.days[health.DayOf(d)] = struct{}{}
}

func (m *mutationBuilder) addSpan(from, to time.Time) {
	if !to.After(from) {
		return
	}
	m.spans = append(m.spans, health.InstantInterval{From: from, To: to})
}

func (m *mutationBuilder) addPoint(at time.Time) {
	m.addDay(at)
	m.addSpan(at, at.Add(pointInterval))
}

func (m *mutationBuilder) result() Mutation {
	out := Mutation{Changed: len(m.days) > 0 || len(m.spans) > 0}
	out.Days = make([]time.Time, 0, len(m.days))
	for d := range m.days {
		out.Days = append(out.Days, d)
	}
	sort.Slice(out.Days, func(i, j int) bool { return out.Days[i].Before(out.Days[j]) })
	out.Intervals = mergeIntervals(m.spans)
	return out
}

func mergeIntervals(spans []health.InstantInterval) []health.InstantInterval {
	if len(spans) == 0 {
		return nil
	}
	sorted := make([]health.InstantInterval, len(spans))
	copy(sorted, spans)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].From.Equal(sorted[j].From) {
			return sorted[i].To.Before(sorted[j].To)
		}
		return sorted[i].From.Before(sorted[j].From)
	})
	out := make([]health.InstantInterval, 0, len(sorted))
	out = append(out, sorted[0])
	for _, s := range sorted[1:] {
		last := &out[len(out)-1]
		if !s.From.After(last.To) {
			if s.To.After(last.To) {
				last.To = s.To
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

func normInstant(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

type sampleKey struct {
	at      int64
	source  string
	flagged bool
}

func keyOf(at time.Time, source string) sampleKey {
	return sampleKey{at: at.UTC().UnixNano(), source: source}
}

// keyOfFlag separates a flagged row from the eligible row for the same
// instant; the two are stored side by side.
func keyOfFlag(at time.Time, source string, flagged bool) sampleKey {
	return sampleKey{at: at.UTC().UnixNano(), source: source, flagged: flagged}
}

// tupleGE compares observation tuples; equal tuples stay writable so an exact
// retry is idempotent and deterministic.
func tupleGE(observedAt time.Time, sessionID string, storedAt time.Time, storedSessionID string) bool {
	if observedAt.After(storedAt) {
		return true
	}
	if observedAt.Before(storedAt) {
		return false
	}
	return sessionID >= storedSessionID
}

func tupleAfter(observedAt time.Time, sessionID string, storedAt time.Time, storedSessionID string) bool {
	if observedAt.After(storedAt) {
		return true
	}
	if observedAt.Before(storedAt) {
		return false
	}
	return sessionID > storedSessionID
}
