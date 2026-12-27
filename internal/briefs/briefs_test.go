package briefs

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

type memoryStore struct {
	mu     sync.Mutex
	off    bool
	closed bool
	briefs map[string]store.Brief
}

func briefKey(kind string, day time.Time) string { return kind + day.Format(health.DateLayout) }

func (s *memoryStore) BriefsWanted(context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.off, nil
}

func (s *memoryStore) GetBrief(_ context.Context, kind string, day time.Time) (*store.Brief, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if brief, ok := s.briefs[briefKey(kind, day)]; ok {
		return &brief, nil
	}
	return nil, nil
}

func (s *memoryStore) PutBrief(_ context.Context, brief store.Brief) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("closed")
	}
	s.briefs[briefKey(brief.Kind, brief.Day)] = brief
	return nil
}

// fakeModel answers with each reply in turn, then repeats the last one.
type fakeModel struct {
	mu       sync.Mutex
	err      error
	replies  []string
	requests []ai.Request
	hang     bool
}

func (m *fakeModel) Name() string { return "fake" }

func (m *fakeModel) Stream(ctx context.Context, req ai.Request, _ func(string)) (ai.Reply, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	hang, err := m.hang, m.err
	text := m.replies[min(len(m.requests), len(m.replies))-1]
	m.mu.Unlock()
	if hang {
		<-ctx.Done()
		return ai.Reply{}, ctx.Err()
	}
	return ai.Reply{Text: text}, err
}

func (m *fakeModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

type fakeSource struct {
	model ai.Model
	err   error
	panic bool
}

func (s *fakeSource) Current(context.Context) (ai.Model, error) {
	if s.panic {
		panic("hrv 41")
	}
	return s.model, s.err
}

type fakeFacts struct {
	morning Morning
	week    Week
}

func (f *fakeFacts) WeekStart(_ context.Context, day time.Time) (time.Time, error) {
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7), nil
}
func (f *fakeFacts) Morning(context.Context, time.Time) (Morning, error) { return f.morning, nil }
func (f *fakeFacts) Week(context.Context, time.Time) (Week, error)       { return f.week, nil }

type rig struct {
	writer *Writer
	st     *memoryStore
	model  *fakeModel
	source *fakeSource
	facts  *fakeFacts
	now    time.Time
}

// newRig stands at 08:00 on Wednesday 9 December 2026, after a scored night.
func newRig(replies ...string) *rig {
	if len(replies) == 0 {
		replies = []string{"Readiness is 71. Take it easy."}
	}
	r := &rig{
		st:    &memoryStore{briefs: map[string]store.Brief{}},
		model: &fakeModel{replies: replies},
		now:   health.Day(2026, time.December, 9).Add(8 * time.Hour),
	}
	r.source = &fakeSource{model: r.model}
	r.facts = &fakeFacts{morning: Morning{
		SleepEnd: new(r.now.Add(-time.Hour)), Scored: true,
		Input: MorningInput{Readiness: Readiness{Score: new(71)}},
	}}
	r.writer = New(r.st, r.source, r.facts, func() time.Time { return r.now })
	return r
}

func (r *rig) pass(t *testing.T) {
	t.Helper()
	if err := r.writer.writeDue(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) today() time.Time { return health.DayOf(r.now) }

func (r *rig) read(t *testing.T, date time.Time) Day {
	t.Helper()
	day, err := r.writer.Day(t.Context(), date)
	if err != nil {
		t.Fatal(err)
	}
	return day
}

func (r *rig) wantCalls(t *testing.T, want int) {
	t.Helper()
	if got := r.model.calls(); got != want {
		t.Fatalf("model calls = %d, want %d", got, want)
	}
}

func TestMorningIsWrittenOnceForTheSameInput(t *testing.T) {
	r := newRig()
	if day := r.read(t, r.today()); !day.Writing || day.Morning != nil {
		t.Fatalf("before = %+v, want writing", day)
	}
	r.pass(t)
	r.pass(t)
	r.wantCalls(t, 1)
	day := r.read(t, r.today())
	if day.Writing || day.Morning == nil || day.Morning.Text != "Readiness is 71. Take it easy." || !day.Morning.WrittenAt.Equal(r.now) {
		t.Fatalf("after = %+v", day)
	}
	request := r.model.requests[0]
	if len(request.Tools) != 0 || request.SessionID == "" || !strings.Contains(request.Messages[0].Text, `"score":71`) {
		t.Fatalf("request = %+v", request)
	}
}

func TestMorningIsRewrittenForANewInputThreeTimesADay(t *testing.T) {
	r := newRig("Take it easy.")
	for score := 60; score < 65; score++ {
		r.facts.morning.Input.Readiness.Score = &score
		r.pass(t)
	}
	r.wantCalls(t, 3)
	if day := r.read(t, r.today()); day.Morning == nil || day.Writing {
		t.Fatalf("after the limit = %+v, want the last text", day)
	}
	r.now = r.now.AddDate(0, 0, 1)
	r.facts.morning.SleepEnd = new(r.now)
	r.pass(t)
	r.wantCalls(t, 4)
}

func TestMorningNeedsANightAndAScoreOrTwoHours(t *testing.T) {
	r := newRig("Take it easy.")
	end := r.facts.morning.SleepEnd
	r.facts.morning.SleepEnd = nil
	r.pass(t)
	r.wantCalls(t, 0)

	r.facts.morning.SleepEnd, r.facts.morning.Scored = end, false
	r.now = end.Add(2*time.Hour - time.Second)
	r.pass(t)
	if day := r.read(t, r.today()); day.Writing {
		t.Fatal("writing before the score or two hours")
	}
	r.wantCalls(t, 0)
	r.now = end.Add(2 * time.Hour)
	r.pass(t)
	r.wantCalls(t, 1)
}

func TestOlderDaysOnlyReadWhatIsSaved(t *testing.T) {
	r := newRig()
	yesterday := r.today().AddDate(0, 0, -1)
	if day := r.read(t, yesterday); day.Writing || day.Morning != nil {
		t.Fatalf("yesterday = %+v", day)
	}
	if len(r.writer.kick) != 0 {
		t.Fatal("reading an older day started a brief")
	}
}

func TestWeekOnTheFirstTwoDaysWithFourRecordedDays(t *testing.T) {
	monday := health.Day(2026, time.December, 7).Add(8 * time.Hour)
	cases := []struct {
		name     string
		offset   int
		recorded int
		calls    int
	}{
		{"first day", 0, 4, 1},
		{"second day", 1, 4, 1},
		{"third day", 2, 7, 0},
		{"three recorded days", 0, 3, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig("A steady week.")
			r.now = monday.AddDate(0, 0, tc.offset)
			r.facts.morning = Morning{}
			r.facts.week = Week{RecordedDays: tc.recorded}
			r.pass(t)
			r.wantCalls(t, tc.calls)
			day := r.read(t, r.today())
			if (day.Week != nil) != (tc.calls == 1) {
				t.Fatalf("day = %+v", day)
			}
			if day.Week != nil && !day.WeekStart.Equal(health.Day(2026, time.November, 30)) {
				t.Fatalf("week start = %v", day.WeekStart)
			}
		})
	}

	r := newRig("A steady week.")
	r.now, r.facts.morning, r.facts.week = monday, Morning{}, Week{RecordedDays: 5}
	r.pass(t)
	if day := r.read(t, r.today().AddDate(0, 0, 2)); day.Week != nil {
		t.Fatal("the week was served on its third day")
	}
}

func TestARefusedTextIsRetriedOnceThenStoredAsNone(t *testing.T) {
	r := newRig("Readiness is 99.", "Readiness is 71.")
	r.pass(t)
	r.wantCalls(t, 2)
	if day := r.read(t, r.today()); day.Morning == nil || day.Morning.Text != "Readiness is 71." {
		t.Fatalf("second text = %+v", day)
	}

	r = newRig("Readiness is 99.")
	r.pass(t)
	r.pass(t)
	r.wantCalls(t, 2)
	saved := r.st.briefs[briefKey(KindMorning, r.today())]
	if saved.Text != nil || saved.Attempts != 1 {
		t.Fatalf("saved = %+v, want no text after one attempt", saved)
	}
	if day := r.read(t, r.today()); day.Morning != nil || day.Writing {
		t.Fatalf("day = %+v", day)
	}
}

func TestAServiceFailureIsNoAttemptAndWaitsTenMinutes(t *testing.T) {
	for _, where := range []string{"answer", "source"} {
		t.Run(where, func(t *testing.T) {
			r := newRig()
			failure := &ai.Failure{Code: ai.CodeRateLimited}
			if where == "answer" {
				r.model.err = failure
			} else {
				r.source.err = failure
			}
			r.pass(t)
			if len(r.st.briefs) != 0 {
				t.Fatalf("saved = %+v", r.st.briefs)
			}
			before := r.model.calls()
			r.model.err, r.source.err = nil, nil
			r.now = r.now.Add(10*time.Minute - time.Second)
			r.pass(t)
			if day := r.read(t, r.today()); day.Writing {
				t.Fatal("writing while the service is left alone")
			}
			r.wantCalls(t, before)
			r.now = r.now.Add(time.Second)
			r.pass(t)
			r.wantCalls(t, before+1)
			if saved := r.st.briefs[briefKey(KindMorning, r.today())]; saved.Text == nil || saved.Attempts != 1 {
				t.Fatalf("saved = %+v", saved)
			}
		})
	}
}

func TestResumeEndsTheWaitAfterAFailure(t *testing.T) {
	r := newRig()
	r.model.err = &ai.Failure{Code: ai.CodeKeyRejected}
	r.pass(t)
	before := r.model.calls()
	r.model.err = nil
	r.writer.Resume()
	r.pass(t)
	r.wantCalls(t, before+1)
	if saved := r.st.briefs[briefKey(KindMorning, r.today())]; saved.Text == nil {
		t.Fatalf("saved = %+v", saved)
	}
}

func TestNothingIsAskedOrServedWhileOff(t *testing.T) {
	cases := map[string]func(*rig){
		"briefs off": func(r *rig) { r.st.off = true },
		"ai off":     func(r *rig) { r.source.err = ai.ErrOff },
		"not set up": func(r *rig) { r.source.err = ai.ErrNotSetUp },
	}
	for name, turnOff := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			r.pass(t)
			turnOff(r)
			r.facts.morning.Input.Weekday = "Friday"
			r.pass(t)
			r.wantCalls(t, 1)
			if day := r.read(t, r.today()); day.Morning != nil || day.Writing {
				t.Fatalf("day = %+v", day)
			}
		})
	}
}

// offAfterSave turns AI off as soon as one brief is saved.
type offAfterSave struct{ *memoryStore }

func (s offAfterSave) PutBrief(ctx context.Context, brief store.Brief) error {
	err := s.memoryStore.PutBrief(ctx, brief)
	s.off = true
	return err
}

func TestTurningOffBetweenTheBriefsStopsTheSecond(t *testing.T) {
	r := newRig("Take it easy.")
	r.now = health.Day(2026, time.December, 7).Add(8 * time.Hour)
	r.facts.week = Week{RecordedDays: MinWeekDays}
	r.writer = New(offAfterSave{r.st}, r.source, r.facts, func() time.Time { return r.now })
	r.pass(t)
	r.wantCalls(t, 1)
}

func TestAPanicDoesNotEndTheWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig()
		r.source.panic = true
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { r.writer.Run(ctx); close(done) }()
		r.writer.Kick()
		synctest.Wait()
		if !r.writer.backingOff() {
			t.Error("a broken brief is tried again at once")
		}
		r.source.panic = false
		r.now = r.now.Add(retryAfter)
		r.writer.Kick()
		synctest.Wait()
		r.wantCalls(t, 1)
		cancel()
		<-done
	})
}

func TestRunStopsWhileWritingAndSavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig()
		r.model.hang = true
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { r.writer.Run(ctx); close(done) }()

		for range 5 {
			r.writer.Kick()
		}
		synctest.Wait()
		r.wantCalls(t, 1)
		if day := r.read(t, r.today()); !day.Writing {
			t.Fatal("not writing during a run")
		}
		cancel()
		<-done
		r.st.closed = true
		if len(r.st.briefs) != 0 || r.writer.writing.Load() || r.writer.backingOff() {
			t.Fatalf("after shutdown: briefs = %v", r.st.briefs)
		}
	})
}

func TestAHangingServiceTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig()
		r.model.hang = true
		r.pass(t)
		r.wantCalls(t, 1)
		if len(r.st.briefs) != 0 || !r.writer.backingOff() {
			t.Fatal("a timeout counted as an attempt")
		}
	})
}

func TestKicksDuringARunBecomeOneMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig("Take it easy.")
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { r.writer.Run(ctx); close(done) }()
		r.writer.Kick()
		synctest.Wait()
		r.facts.morning.Input.Readiness.Score = new(80)
		for range 5 {
			r.writer.Kick()
		}
		synctest.Wait()
		r.wantCalls(t, 2)
		cancel()
		<-done
	})
}
