package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/journal"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxJournalBody int64 = 16 << 10
	maxOwnTags           = 20
)

type journalHandler struct {
	st  *store.Store
	now func() time.Time
}

type journalDay struct {
	DayKey string   `json:"dayKey"`
	Tags   []string `json:"tags"`
	Text   string   `json:"text"`
}

type journalResponse struct {
	Days    []journalDay `json:"days"`
	OwnTags []string     `json:"ownTags"`
}

type journalDifference struct {
	Metric string     `json:"metric"`
	With   toolNumber `json:"with"`
	Other  toolNumber `json:"other"`
	Change toolNumber `json:"change"`
	Unit   string     `json:"unit,omitempty"`
}

type journalEffect struct {
	Tag         string              `json:"tag"`
	WithNights  int                 `json:"withNights"`
	OtherNights int                 `json:"otherNights"`
	Metrics     []journalDifference `json:"metrics"`
}

type journalWaiting struct {
	Tag    string `json:"tag"`
	Nights int    `json:"nights"`
	Need   int    `json:"need"`
}

type journalEffectsResponse struct {
	From    string           `json:"from"`
	To      string           `json:"to"`
	Effects []journalEffect  `json:"effects"`
	Waiting []journalWaiting `json:"waiting"`
}

type journalPayload struct {
	day  time.Time
	tags []string
	text string
}

func (h *journalHandler) preparePut(r *http.Request, body []byte) (any, error) {
	day, failure := parseDay(pathParam(r, "date"))
	if failure != nil {
		return nil, failure
	}
	if day.After(health.DayOf(h.now())) {
		return nil, invalidDate()
	}
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	var rawTags []string
	if len(fields) != 2 || json.Unmarshal(fields["tags"], &rawTags) != nil || rawTags == nil {
		return nil, invalid
	}
	rawText, ok := decodeNonNullString(fields["text"])
	if !ok {
		return nil, invalid
	}
	tags, tagsOK := journal.CleanTags(rawTags)
	text, textOK := journal.CleanText(rawText)
	if !tagsOK || !textOK {
		return nil, invalid
	}
	return journalPayload{day: day, tags: tags, text: text}, nil
}

func (h *journalHandler) put(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(journalPayload)
	if err := h.st.PutJournal(r.Context(), payload.day, payload.tags, payload.text); err != nil {
		writeStoreFailure(w, "/api/journal/{date}", err, "")
		return
	}
	writeJSON(w, http.StatusOK, journalDay{DayKey: formatDay(payload.day), Tags: payload.tags, Text: payload.text})
}

func (h *journalHandler) get(w http.ResponseWriter, r *http.Request) {
	metrics := metricsHandler{now: h.now}
	from, to, failure := metrics.rangeBounds(r, maxDailyRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	days, err := h.days(r.Context(), from, to)
	if err != nil {
		writeStoreFailure(w, "/api/journal", err, "")
		return
	}
	ownTags, err := h.st.OwnJournalTags(r.Context(), journal.FixedTags, maxOwnTags)
	if err != nil {
		writeStoreFailure(w, "/api/journal", err, "")
		return
	}
	writeJSON(w, http.StatusOK, journalResponse{Days: days, OwnTags: ownTags})
}

func (h *journalHandler) days(ctx context.Context, from, to time.Time) ([]journalDay, error) {
	rows, err := h.st.ListJournal(ctx, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]journalDay, len(rows))
	for i, row := range rows {
		out[i] = journalDay{DayKey: formatDay(row.Day), Tags: row.Tags, Text: row.Text}
	}
	return out, nil
}

func (h *journalHandler) effects(w http.ResponseWriter, r *http.Request) {
	out, err := h.effectsNow(r.Context())
	if err != nil {
		writeStoreFailure(w, "/api/journal/effects", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// nightMetric is one value of a night, unrounded.
type nightMetric struct {
	id    string
	name  string
	unit  string
	value func(store.DayMetric) *float64
}

var nightMetrics = []nightMetric{
	{"hrv", "HRV", "ms", func(d store.DayMetric) *float64 { return d.HrvRmssd }},
	{"restingHr", "Resting heart rate", "bpm", func(d store.DayMetric) *float64 { return d.RestingHr }},
	{"sleepMins", "Sleep", "min", func(d store.DayMetric) *float64 { return intToFloat(d.SleepMins) }},
	{"sleepScore", "Sleep score", "points", func(d store.DayMetric) *float64 { return intToFloat(d.SleepScore) }},
	{"readiness", "Readiness", "points", func(d store.DayMetric) *float64 { return intToFloat(d.Readiness) }},
}

func (h *journalHandler) effectsNow(ctx context.Context) (journalEffectsResponse, error) {
	today := health.DayOf(h.now())
	out := journalEffectsResponse{
		From: formatDay(today), To: formatDay(today), Effects: []journalEffect{}, Waiting: []journalWaiting{},
	}
	first, err := h.st.FirstJournalDay(ctx)
	if err != nil || first == nil {
		return out, err
	}
	from, to := journal.Window(*first, today)
	out.From = formatDay(from)
	notes, err := h.st.ListJournal(ctx, from, to)
	if err != nil {
		return out, err
	}
	tagsByDay := make(map[string][]string, len(notes))
	for _, note := range notes {
		tagsByDay[formatDay(note.Day)] = note.Tags
	}
	rows, err := h.st.ListDays(ctx, formatDay(from.AddDate(0, 0, 1)), formatDay(to.AddDate(0, 0, 1)))
	if err != nil {
		return out, err
	}
	metrics := make([]journal.Metric, len(nightMetrics))
	for i, metric := range nightMetrics {
		nights := make(map[string]float64, len(rows))
		for _, row := range rows {
			if value := metric.value(row); value != nil {
				nights[row.DayKey] = *value
			}
		}
		metrics[i] = journal.Metric{ID: metric.id, Unit: metric.unit, Nights: nights}
	}
	effects, waiting := journal.Effects(from, to, tagsByDay, metrics)
	for _, effect := range effects {
		item := journalEffect{Tag: effect.Tag, WithNights: effect.WithNights, OtherNights: effect.OtherNights}
		for _, d := range effect.Metrics {
			item.Metrics = append(item.Metrics, journalDifference{
				Metric: d.Metric, With: tenths(&d.With), Other: tenths(&d.Other),
				Change: toolNumber{value: changeOf(d.With, d.Other)}, Unit: d.Unit,
			})
		}
		out.Effects = append(out.Effects, item)
	}
	for _, tag := range waiting {
		out.Waiting = append(out.Waiting, journalWaiting{Tag: tag.Tag, Nights: tag.Nights, Need: journal.NeedNights})
	}
	return out, nil
}

// changeOf is value minus other, rounded once. Adding zero turns -0 into 0.
func changeOf(value, other float64) *float64 {
	return new(roundOne(value-other) + 0)
}
