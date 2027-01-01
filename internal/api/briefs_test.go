package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/briefs"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type briefModel struct {
	text   string
	hang   bool
	asked  chan struct{}
	inputs []string
}

func (m *briefModel) Name() string                              { return "fake" }
func (m *briefModel) Current(context.Context) (ai.Model, error) { return m, nil }

func (m *briefModel) Stream(ctx context.Context, req ai.Request, _ func(string)) (ai.Reply, error) {
	m.inputs = append(m.inputs, req.Messages[0].Text)
	m.asked <- struct{}{}
	if m.hang {
		<-ctx.Done()
		return ai.Reply{}, ctx.Err()
	}
	return ai.Reply{Text: m.text}, nil
}

// briefsRig stands at 08:00 on Monday 7 December 2026.
type briefsRig struct {
	st     *store.Store
	facts  *briefFacts
	writer *briefs.Writer
	model  *briefModel
	routes http.Handler
	stop   func()
}

func newBriefsRig(t *testing.T, model *briefModel, run IngestFunc) *briefsRig {
	t.Helper()
	st := testStore(t)
	now := func() time.Time { return health.Day(2026, time.December, 7).Add(8 * time.Hour) }
	model.asked = make(chan struct{}, 10)
	metrics := &metricsHandler{st: st, now: now}
	facts := &briefFacts{st: st, metrics: metrics, normal: &yourNormalHandler{st: st, now: now}}
	writer := briefs.New(st, model, facts, now)
	upload := &ingestHandler{run: afterUpload(run, writer.Kick)}
	guard := middleware.NewGuard(middleware.Guard{
		Devices: fakeDevices{}, Slots: middleware.NewSemaphore(1),
		IPLimit:     middleware.NewLimiter(100, time.Minute, 10, now),
		DeviceLimit: middleware.NewLimiter(100, time.Minute, 10, now),
	})
	routes := http.NewServeMux()
	routes.Handle("GET /api/briefs", guard.Protect(middleware.Rule{Only: auth.ClientApp},
		http.HandlerFunc((&briefsHandler{writer: writer, now: now}).get)))
	routes.Handle("POST /api/ingest", guard.Protect(middleware.Rule{MaxBody: maxIngestLargeBody, Prepare: upload.prepare},
		http.HandlerFunc(upload.serve)))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { writer.Run(ctx); close(done) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	seed(t, st, `INSERT INTO ai_settings (service, base_url, model, format, tested_at)
		VALUES ('custom', 'http://127.0.0.1', 'fake', 'chat', now())`)
	return &briefsRig{st: st, facts: facts, writer: writer, model: model, routes: routes, stop: stop}
}

// seedBriefNights gives 6 days before today and today a night. Last week is
// 30 November to 6 December.
func seedBriefNights(t *testing.T, st *store.Store) {
	t.Helper()
	seedStepsGoal(t, st, 8000)
	seedSession(t, st, "journal")
	for i := range 7 {
		day := health.Day(2026, time.December, 1+i)
		seed(t, st, `INSERT INTO daily_metrics (day_key, steps, hrv_rmssd_ms, sleep_mins, sleep_score, workout_count, trimp)
			VALUES ($1, $2, $3, 440, 80, 1, 83.44)`, formatDay(day), 7000+500*i, 40.0+float64(i))
		seed(t, st, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, score, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES ($1, $2, $3, false, 80, 440, 0, 0, 440, 10, '[]'::jsonb, false, $2, 'journal')`,
			day.Add(-20*time.Minute), day.Add(430*time.Minute), formatDay(day))
	}
	seedStrapScore(t, st, health.Day(2026, time.December, 7), 71)
	if err := st.PutJournal(t.Context(), health.Day(2026, time.December, 6), []string{"alcohol"}, "a private note"); err != nil {
		t.Fatal(err)
	}
}

func (r *briefsRig) get(t *testing.T, client auth.Client, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/briefs"+query, nil)
	authorize(req, client)
	return serve(r.routes, req)
}

func (r *briefsRig) read(t *testing.T, query string) briefsResponse {
	t.Helper()
	recorder := r.get(t, auth.ClientApp, query)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var out briefsResponse
	decodeJSON(t, recorder, &out)
	return out
}

func TestBriefFactsMatchTheRoutes(t *testing.T) {
	r := newBriefsRig(t, &briefModel{}, (&stubIngest{}).run)
	seedBriefNights(t, r.st)
	morning, err := r.facts.Morning(t.Context(), health.Day(2026, time.December, 7))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(morning.Input)
	// No earlier score for an average, and too few nights for a usual band.
	sleepGoal := r.sleepGoal(t)
	want, _ := json.Marshal(briefs.MorningInput{
		Weekday:   "Monday",
		Readiness: briefs.Readiness{Score: new(71), Band: new("fair"), Verdict: new("Easy")},
		LastNight: briefs.Night{FellAsleep: "23:40", WokeUp: "07:10", AsleepMin: new(440), NeedMin: &sleepGoal,
			ShortByMin: new(max(0, sleepGoal-440)), SleepScore: new(80)},
		Signals: []briefs.Signal{{Name: "HRV", Unit: "ms", Value: 46}},
		Yesterday: briefs.Yesterday{TrainingLoad: new(83.4), Workouts: new(1), Steps: new(9500),
			JournalTags: []string{"alcohol"}},
	})
	if string(got) != string(want) || !morning.Scored || !morning.SleepEnd.Equal(health.Day(2026, time.December, 7).Add(430*time.Minute)) {
		t.Fatalf("morning = %s\nwant      %s", got, want)
	}

	week, err := r.facts.Week(t.Context(), health.Day(2026, time.November, 30))
	if err != nil {
		t.Fatal(err)
	}
	// Six days: steps 7000 to 9500 and HRV 40 to 45. No week before to compare.
	averages := map[string]briefs.Average{}
	for _, average := range week.Input.Averages {
		averages[average.Name] = average
	}
	steps, hrv := averages["Steps a day"], averages["HRV"]
	if week.RecordedDays != 6 || steps.Average != 8250 || steps.Days != 6 || hrv.Average != 42.5 || hrv.WeekBefore != nil ||
		*week.Input.StepGoalDays != 4 || *week.Input.BusiestDay != (briefs.Busiest{Weekday: "Sunday", Steps: 9500}) {
		t.Fatalf("week = %+v", week)
	}
}

// The goal is 480 minutes and the main session 440. An earlier session of 60
// and a later nap of 25 lower the day's debt, not last night's shortfall.
func TestMorningBriefIsAboutTheMainSession(t *testing.T) {
	r := newBriefsRig(t, &briefModel{}, (&stubIngest{}).run)
	seedBriefNights(t, r.st)
	today := health.Day(2026, time.December, 7)
	for _, extra := range []struct {
		start, mins int
		nap         bool
	}{{-180, 60, false}, {450, 25, true}} {
		start := today.Add(time.Duration(extra.start) * time.Minute)
		seed(t, r.st, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES ($1, $2, $3, $4, $5, 0, 0, $5, 0, '[]'::jsonb, false, $2, 'journal')`,
			start, start.Add(time.Duration(extra.mins)*time.Minute), formatDay(today), extra.nap, extra.mins)
	}
	seed(t, r.st, `UPDATE daily_metrics SET sleep_mins = 500 WHERE day_key = $1`, formatDay(today))
	morning, err := r.facts.Morning(t.Context(), today)
	if err != nil {
		t.Fatal(err)
	}
	night := morning.Input.LastNight
	if night.AsleepMin == nil || *night.AsleepMin != 440 || night.ShortByMin == nil || *night.ShortByMin != 40 {
		got, _ := json.Marshal(night)
		t.Fatalf("last night = %s, want 440 asleep and 40 short", got)
	}
}

func (r *briefsRig) sleepGoal(t *testing.T) int {
	t.Helper()
	need, err := r.facts.metrics.sleepNeed(t.Context())
	if err != nil || need == nil {
		t.Fatalf("sleep need = %v, %v", need, err)
	}
	return *need
}

func TestBriefsRouteStartsAndServesBoth(t *testing.T) {
	r := newBriefsRig(t, &briefModel{text: "Readiness and rest go together. Take it easy."}, (&stubIngest{}).run)
	if out := r.read(t, ""); out.DayKey != "2026-12-07" || out.Writing || out.Morning != nil || out.Week != nil {
		t.Fatalf("without a night = %+v", out)
	}
	seedBriefNights(t, r.st)
	if out := r.read(t, "?date=2026-12-07"); !out.Writing {
		t.Fatalf("first read = %+v, want writing", out)
	}
	<-r.model.asked
	<-r.model.asked
	deadline := time.Now().Add(5 * time.Second)
	out := r.read(t, "")
	for out.Writing && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		out = r.read(t, "")
	}
	if out.Writing || out.Morning == nil || out.Morning.Text != r.model.text || out.Morning.CreatedAt != "2026-12-07T02:30:00Z" ||
		out.Week == nil || out.Week.WeekStart != "2026-11-30" || out.Week.Text != r.model.text {
		t.Fatalf("filled = %+v", out)
	}
	if out := r.read(t, "?date=2026-12-06"); out.Morning != nil || out.Week != nil || out.Writing {
		t.Fatalf("the day before = %+v", out)
	}
	r.stop()
	for _, input := range r.model.inputs {
		if !json.Valid([]byte(input)) || strings.Contains(input, "private") {
			t.Fatalf("input = %s", input)
		}
	}
	seed(t, r.st, `UPDATE ai_settings SET briefs = false`)
	if out := r.read(t, ""); out.Morning != nil || out.Week != nil || out.Writing {
		t.Fatalf("switched off = %+v", out)
	}
	if recorder := r.get(t, auth.ClientDashboard, ""); recorder.Code != http.StatusForbidden {
		t.Fatalf("dashboard = %d", recorder.Code)
	}
}

func TestUploadAnswersWhileTheModelHangs(t *testing.T) {
	r := newBriefsRig(t, &briefModel{hang: true}, func(context.Context, store.SessionMeta, []byte,
		map[string][]byte) (ingest.Result, error) {
		return ingest.Result{}, nil
	})
	seedBriefNights(t, r.st)
	upload := func() {
		t.Helper()
		body, contentType := buildUpload(t, []part{
			{name: "session", filename: "session.json", body: validSessionJSON},
			{name: "catalog", filename: "catalog.json", body: `{"sessionId":"session-1","chunked":[]}`},
			{name: "0x0D_raw.bin", filename: "0x0D_raw.bin", body: "x"},
		})
		answered := make(chan int, 1)
		go func() { answered <- postIngest(t, r.routes, body, contentType).Code }()
		select {
		case code := <-answered:
			if code != http.StatusOK {
				t.Errorf("upload = %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the upload waited for the model")
		}
	}
	upload()
	<-r.model.asked
	upload()
	if out := r.read(t, ""); !out.Writing {
		t.Fatalf("read = %+v, want writing", out)
	}
	r.stop()
	if n := tableCount(t, r.st, "ai_briefs"); n != 0 {
		t.Fatalf("briefs after a stop = %d", n)
	}
}

func TestAFailedUploadStartsNothing(t *testing.T) {
	kicked := false
	run := afterUpload((&stubIngest{err: store.ErrSessionConflict}).run, func() { kicked = true })
	if _, err := run(t.Context(), store.SessionMeta{}, nil, nil); err == nil || kicked {
		t.Fatalf("err = %v kicked = %v", err, kicked)
	}
}
