package integration

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

type sleepTestStage struct {
	from time.Time
	to   time.Time
	kind int
}

func sleepStagedRecord(t *testing.T, sleepDay, start, end time.Time, score int, stages []sleepTestStage) []byte {
	t.Helper()
	record := make([]byte, 594)
	midnight := time.Date(sleepDay.Year(), sleepDay.Month(), sleepDay.Day(), 0, 0, 0, 0, istZone)
	binary.LittleEndian.PutUint32(record[4:], uint32(midnight.Unix()))
	record[8], record[9] = 1, 1
	record[0x16] = byte(score)
	base := midnight.Unix() - 86400
	minutes := func(at time.Time) int {
		t.Helper()
		diff := at.Unix() - base
		if diff%60 != 0 {
			t.Fatalf("sleep instant %s is not on a minute boundary", at)
		}
		return int(diff / 60)
	}
	startMinute, endMinute := minutes(start), minutes(end)
	if startMinute <= 0 || endMinute <= startMinute || endMinute > 0xffff {
		t.Fatalf("sleep interval %s..%s does not fit the record", start, end)
	}
	binary.LittleEndian.PutUint16(record[0x0a:], uint16(startMinute))
	binary.LittleEndian.PutUint16(record[0x0c:], uint16(endMinute))
	if len(stages) > 51 {
		t.Fatal("too many sleep stages")
	}
	record[0x54] = byte(len(stages))
	var deep, rem, light, wake int
	for i, stage := range stages {
		off := 0x56 + 5*i
		fromMinute, toMinute := minutes(stage.from), minutes(stage.to)
		if fromMinute < startMinute || toMinute <= fromMinute || toMinute > endMinute {
			t.Fatalf("stage %d outside session", i)
		}
		binary.LittleEndian.PutUint16(record[off:], uint16(fromMinute))
		binary.LittleEndian.PutUint16(record[off+2:], uint16(toMinute-1))
		record[off+4] = byte(stage.kind)
		switch stage.kind {
		case 4:
			light += toMinute - fromMinute
		case 5:
			deep += toMinute - fromMinute
		case 7:
			wake += toMinute - fromMinute
		case 8:
			rem += toMinute - fromMinute
		}
	}
	binary.LittleEndian.PutUint16(record[0x24a:], uint16(rem))
	binary.LittleEndian.PutUint16(record[0x24c:], uint16(light))
	binary.LittleEndian.PutUint16(record[0x24e:], uint16(deep))
	binary.LittleEndian.PutUint16(record[0x250:], uint16(wake))
	return record
}

func uploadSleepRecord(t *testing.T, s *stack, id string, record []byte, start, end time.Time) {
	t.Helper()
	s.uploadOK(t,
		sessionPart(t, id, start.Add(-time.Hour), end.Add(time.Hour)),
		catalogPart(t),
		map[string][]byte{"0x48": record})
}

type sleepStageMinJSON struct {
	Deep  int `json:"deep"`
	Rem   int `json:"rem"`
	Light int `json:"light"`
	Wake  int `json:"wake"`
}

type sleepTimesJSON struct {
	ID            string            `json:"id"`
	DayKey        string            `json:"dayKey"`
	Nap           bool              `json:"nap"`
	Start         string            `json:"start"`
	End           string            `json:"end"`
	OriginalStart string            `json:"originalStart"`
	OriginalEnd   string            `json:"originalEnd"`
	Edited        bool              `json:"edited"`
	Score         *int              `json:"score"`
	EfficiencyPct *int              `json:"efficiencyPct"`
	StageMin      sleepStageMinJSON `json:"stageMin"`
}

type sleepDailyJSON struct {
	SleepScore         *int `json:"sleepScore"`
	SleepMins          *int `json:"sleepMins"`
	SleepDeepMins      *int `json:"sleepDeepMins"`
	SleepRemMins       *int `json:"sleepRemMins"`
	SleepLightMins     *int `json:"sleepLightMins"`
	SleepWakeMins      *int `json:"sleepWakeMins"`
	TimeInBedMins      *int `json:"timeInBedMins"`
	SleepEfficiencyPct *int `json:"sleepEfficiencyPct"`
	NapCount           int  `json:"napCount"`
}

type sleepDeletedItemJSON struct {
	ID           string `json:"id"`
	DayKey       string `json:"dayKey"`
	Start        string `json:"start"`
	End          string `json:"end"`
	Nap          bool   `json:"nap"`
	Score        *int   `json:"score"`
	DeletedAt    string `json:"deletedAt"`
	RestoreUntil string `json:"restoreUntil"`
}

type sleepDeletedJSON struct {
	Count int                    `json:"count"`
	Items []sleepDeletedItemJSON `json:"items"`
}

func patchSleep(t *testing.T, s *stack, client auth.Client, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPatch, "/api/sleep/"+id, "",
		[]byte(body), "application/json"))
}

func deleteSleep(t *testing.T, s *stack, client auth.Client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodDelete, "/api/sleep/"+id, "", nil, ""))
}

func restoreSleep(t *testing.T, s *stack, client auth.Client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPost, "/api/sleep/"+id+"/restore", "", nil, ""))
}

func sleepTimesOf(t *testing.T, s *stack, client auth.Client, id string) sleepTimesJSON {
	t.Helper()
	rec := s.get(t, client, "/api/sleep/"+id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sleep/%s status %d: %s", id, rec.Code, rec.Body.String())
	}
	var body sleepTimesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode sleep/id: %v", err)
	}
	return body
}

func sleepDailyMetric(t *testing.T, s *stack, dayKey string) sleepDailyJSON {
	t.Helper()
	rec := s.get(t, dashboardClient, "/api/daily-metrics", "from="+dayKey+"&to="+dayKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("daily-metrics status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Days []sleepDailyJSON `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode daily metrics: %v", err)
	}
	if len(body.Days) != 1 {
		t.Fatalf("daily-metrics %s days = %d, want 1", dayKey, len(body.Days))
	}
	return body.Days[0]
}

func deletedSleepList(t *testing.T, s *stack) sleepDeletedJSON {
	t.Helper()
	rec := s.get(t, dashboardClient, "/api/sleep/deleted", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sleep/deleted status %d: %s", rec.Code, rec.Body.String())
	}
	var body sleepDeletedJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode sleep/deleted: %v", err)
	}
	return body
}

func sortedJSONKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("decode object: %v", err)
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sleepTrimFixture(t *testing.T, s *stack) (time.Time, string, time.Time, time.Time, []sleepTestStage) {
	t.Helper()
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	stages := []sleepTestStage{
		{start, start.Add(2 * time.Hour), 4},
		{start.Add(2 * time.Hour), start.Add(4 * time.Hour), 5},
		{start.Add(4 * time.Hour), start.Add(6 * time.Hour), 8},
		{start.Add(6 * time.Hour), start.Add(7 * time.Hour), 7},
		{start.Add(7 * time.Hour), end, 4},
	}
	record := sleepStagedRecord(t, day, start, end, 81, stages)
	uploadSleepRecord(t, s, "sleep-stages", record, start, end)
	return day, "2026-12-05", start, end, stages
}

func TestSleepEditTrimCrossesMidnightAndSurvivesRebuild(t *testing.T) {
	s := newStack(t)
	day, dayKey, start, end, _ := sleepTrimFixture(t, s)
	id := sleepID(day, "m", start)

	rec := s.get(t, dashboardClient, "/api/sleep/"+id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET session status %d: %s", rec.Code, rec.Body.String())
	}
	wantKeys := []string{"dayKey", "edited", "efficiencyPct", "end", "id", "nap",
		"originalEnd", "originalStart", "score", "stageMin", "start"}
	if got := sortedJSONKeys(t, rec.Body.Bytes()); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("sleep-id keys = %v, want %v", got, wantKeys)
	}
	var initial sleepTimesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil {
		t.Fatalf("decode sleep/id: %v", err)
	}
	if initial.ID != id || initial.DayKey != dayKey || initial.Nap || initial.Edited ||
		initial.Start != formatUTC(start) || initial.End != formatUTC(end) ||
		initial.OriginalStart != formatUTC(start) || initial.OriginalEnd != formatUTC(end) ||
		initial.Score == nil || *initial.Score != 81 ||
		initial.EfficiencyPct == nil || *initial.EfficiencyPct != 88 ||
		initial.StageMin != (sleepStageMinJSON{Deep: 120, Rem: 120, Light: 180, Wake: 60}) {
		t.Fatalf("initial sleep-id = %+v", initial)
	}

	rec = patchSleep(t, s, appClient, id,
		`{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status %d: %s", rec.Code, rec.Body.String())
	}
	var trimmed sleepTimesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &trimmed); err != nil {
		t.Fatalf("decode PATCH: %v", err)
	}
	if trimmed.ID != id || trimmed.DayKey != dayKey || trimmed.Nap || !trimmed.Edited ||
		trimmed.Start != "2026-12-05T18:00:00Z" || trimmed.End != "2026-12-06T00:00:00Z" ||
		trimmed.OriginalStart != "2026-12-05T17:00:00Z" || trimmed.OriginalEnd != "2026-12-06T01:00:00Z" ||
		trimmed.Score != nil ||
		trimmed.EfficiencyPct == nil || *trimmed.EfficiencyPct != 83 ||
		trimmed.StageMin != (sleepStageMinJSON{Deep: 120, Rem: 120, Light: 60, Wake: 60}) {
		t.Fatalf("trimmed sleep-id = %+v", trimmed)
	}

	rec = s.get(t, dashboardClient, "/api/sleep", "from="+dayKey+"&to="+dayKey)
	list := sleepJSON(t, rec.Code, rec.Body.Bytes())
	if len(list.Days) != 1 || list.Days[0].Main == nil || list.Days[0].Main.ID != id ||
		list.Days[0].Main.StartedAt != "2026-12-05T18:00:00Z" ||
		list.Days[0].Main.EndedAt != "2026-12-06T00:00:00Z" ||
		list.Days[0].Main.Score != nil || list.Days[0].Main.TotalMins != 300 ||
		list.Days[0].Main.DeepMins != 120 || list.Days[0].Main.RemMins != 120 ||
		list.Days[0].Main.LightMins != 60 || list.Days[0].Main.WakeMins != 60 {
		t.Fatalf("served sleep day = %+v", list.Days)
	}

	daily := sleepDailyMetric(t, s, dayKey)
	if daily.SleepMins == nil || *daily.SleepMins != 300 ||
		daily.SleepDeepMins == nil || *daily.SleepDeepMins != 120 ||
		daily.SleepRemMins == nil || *daily.SleepRemMins != 120 ||
		daily.SleepLightMins == nil || *daily.SleepLightMins != 60 ||
		daily.SleepWakeMins == nil || *daily.SleepWakeMins != 60 ||
		daily.TimeInBedMins == nil || *daily.TimeInBedMins != 360 ||
		daily.SleepEfficiencyPct == nil || *daily.SleepEfficiencyPct != 83 ||
		daily.SleepScore != nil {
		t.Fatalf("daily metrics after trim = %+v", daily)
	}

	rebuilt := replayIntoFreshDB(t, s)
	if got := sleepTimesOf(t, rebuilt, dashboardClient, id); !reflect.DeepEqual(got, trimmed) {
		t.Fatalf("rebuilt sleep-id = %+v, want %+v", got, trimmed)
	}
	if got := sleepDailyMetric(t, rebuilt, dayKey); !reflect.DeepEqual(got, daily) {
		t.Fatalf("rebuilt daily metrics = %+v, want %+v", got, daily)
	}
	rec = rebuilt.get(t, dashboardClient, "/api/sleep", "from="+dayKey+"&to="+dayKey)
	rebuiltList := sleepJSON(t, rec.Code, rec.Body.Bytes())
	if !reflect.DeepEqual(rebuiltList, list) {
		t.Fatalf("rebuilt sleep day = %+v, want %+v", rebuiltList, list)
	}

	rec = patchSleep(t, s, appClient, id,
		`{"start":"2026-12-05T17:00:00Z","end":"2026-12-06T01:00:00Z"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH original status %d: %s", rec.Code, rec.Body.String())
	}
	var cleared sleepTimesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("decode clear: %v", err)
	}
	if cleared.Edited || cleared.Start != formatUTC(start) || cleared.End != formatUTC(end) ||
		cleared.Score == nil || *cleared.Score != 81 ||
		cleared.EfficiencyPct == nil || *cleared.EfficiencyPct != 88 ||
		cleared.StageMin != (sleepStageMinJSON{Deep: 120, Rem: 120, Light: 180, Wake: 60}) {
		t.Fatalf("cleared sleep-id = %+v", cleared)
	}
	if n := s.count(t, "sleep_edits"); n != 0 {
		t.Fatalf("sleep_edits after clearing = %d, want 0", n)
	}
	daily = sleepDailyMetric(t, s, dayKey)
	if daily.SleepMins == nil || *daily.SleepMins != 420 ||
		daily.SleepScore == nil || *daily.SleepScore != 81 {
		t.Fatalf("daily metrics after clearing = %+v", daily)
	}
}

func TestSleepEditRejectsInvalidBoundsAndBody(t *testing.T) {
	s := newStack(t)
	day, dayKey, start, _, _ := sleepTrimFixture(t, s)
	id := sleepID(day, "m", start)
	baseline := sleepTimesOf(t, s, dashboardClient, id)
	baselineDaily := sleepDailyMetric(t, s, dayKey)
	assertUnchanged := func(t *testing.T) {
		t.Helper()
		if got := sleepTimesOf(t, s, dashboardClient, id); !reflect.DeepEqual(got, baseline) {
			t.Fatalf("rejected edit changed session: %+v, want %+v", got, baseline)
		}
		if got := sleepDailyMetric(t, s, dayKey); !reflect.DeepEqual(got, baselineDaily) {
			t.Fatalf("rejected edit changed daily metrics: %+v, want %+v", got, baselineDaily)
		}
		if n := s.count(t, "sleep_edits"); n != 0 {
			t.Fatalf("sleep_edits = %d after rejected edit, want 0", n)
		}
	}

	badBodies := []struct {
		name string
		body string
	}{
		{"missing end", `{"start":"2026-12-05T18:00:00Z"}`},
		{"extra field", `{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z","extra":true}`},
		{"malformed instant", `{"start":"2026-12-05 18:00","end":"2026-12-06T00:00:00Z"}`},
		{"non-string", `{"start":123,"end":"2026-12-06T00:00:00Z"}`},
		{"not object", `["2026-12-05T18:00:00Z"]`},
		{"empty object", `{}`},
	}
	for _, tc := range badBodies {
		t.Run("body "+tc.name, func(t *testing.T) {
			rec := patchSleep(t, s, appClient, id, tc.body)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_body" {
				t.Fatalf("status %d body %s, want 400 invalid_body", rec.Code, rec.Body.String())
			}
			assertUnchanged(t)
		})
	}

	badRanges := []struct {
		name string
		body string
	}{
		{"inverted", `{"start":"2026-12-06T00:00:00Z","end":"2026-12-05T18:00:00Z"}`},
		{"equal", `{"start":"2026-12-05T18:00:00Z","end":"2026-12-05T18:00:00Z"}`},
		{"before original start", `{"start":"2026-12-05T16:59:00Z","end":"2026-12-06T00:00:00Z"}`},
		{"after original end", `{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T01:01:00Z"}`},
	}
	for _, tc := range badRanges {
		t.Run("range "+tc.name, func(t *testing.T) {
			rec := patchSleep(t, s, appClient, id, tc.body)
			if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_range" {
				t.Fatalf("status %d body %s, want 422 invalid_range", rec.Code, rec.Body.String())
			}
			assertUnchanged(t)
		})
	}
}

func TestSleepDeleteRestoreLifecycle(t *testing.T) {
	s := newStack(t)
	day, dayKey, start, end, _ := sleepTrimFixture(t, s)
	id := sleepID(day, "m", start)

	rec := deleteSleep(t, s, appClient, id)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE status %d body %q", rec.Code, rec.Body.String())
	}
	execute(t, s, `UPDATE sleep_edits SET deleted_at = now() - interval '1 hour'`)
	first := deletedSleepList(t, s)
	if first.Count != 1 || len(first.Items) != 1 {
		t.Fatalf("deleted list = %+v, want one item", first)
	}
	item := first.Items[0]
	if item.ID != id || item.DayKey != dayKey ||
		item.Start != formatUTC(start) || item.End != formatUTC(end) ||
		item.Nap || item.Score == nil || *item.Score != 81 {
		t.Fatalf("deleted item = %+v", item)
	}
	deletedAt, err := time.Parse(time.RFC3339, item.DeletedAt)
	if err != nil {
		t.Fatalf("deletedAt %q: %v", item.DeletedAt, err)
	}
	restoreUntil, err := time.Parse(time.RFC3339, item.RestoreUntil)
	if err != nil {
		t.Fatalf("restoreUntil %q: %v", item.RestoreUntil, err)
	}
	if !restoreUntil.Equal(deletedAt.Add(7 * 24 * time.Hour)) {
		t.Fatalf("restoreUntil = %v, want deletedAt + 7 days %v", restoreUntil, deletedAt.Add(7*24*time.Hour))
	}

	rec = deleteSleep(t, s, appClient, id)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("repeat DELETE status %d: %s", rec.Code, rec.Body.String())
	}
	second := deletedSleepList(t, s)
	if second.Count != 1 || len(second.Items) != 1 ||
		second.Items[0].DeletedAt != item.DeletedAt ||
		second.Items[0].RestoreUntil != item.RestoreUntil {
		t.Fatalf("repeat DELETE changed the list: %+v, want %+v", second, first)
	}

	rec = s.get(t, appClient, "/api/sleep/"+id, "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("deleted GET session = %d %s", rec.Code, rec.Body.String())
	}
	rec = patchSleep(t, s, appClient, id,
		`{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("deleted PATCH = %d %s", rec.Code, rec.Body.String())
	}
	rec = s.get(t, dashboardClient, "/api/sleep", "from="+dayKey+"&to="+dayKey)
	if days := sleepJSON(t, rec.Code, rec.Body.Bytes()); len(days.Days) != 0 {
		t.Fatalf("deleted session still served: %+v", days.Days)
	}
	daily := sleepDailyMetric(t, s, dayKey)
	if daily.SleepMins != nil || daily.SleepScore != nil || daily.TimeInBedMins != nil {
		t.Fatalf("deleted session left daily totals: %+v", daily)
	}

	unknown := "s20261205m999999"
	cases := []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"GET", s.get(t, appClient, "/api/sleep/"+unknown, "")},
		{"PATCH", patchSleep(t, s, appClient, unknown, `{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)},
		{"DELETE", deleteSleep(t, s, appClient, unknown)},
		{"restore", restoreSleep(t, s, appClient, unknown)},
	}
	for _, tc := range cases {
		if tc.rec.Code != http.StatusNotFound || errorCode(t, tc.rec) != "not_found" {
			t.Fatalf("unknown %s = %d %s", tc.name, tc.rec.Code, tc.rec.Body.String())
		}
	}

	rec = restoreSleep(t, s, appClient, id)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("restore status %d body %q", rec.Code, rec.Body.String())
	}
	restored := sleepTimesOf(t, s, dashboardClient, id)
	if restored.Edited || restored.Start != formatUTC(start) || restored.End != formatUTC(end) ||
		restored.Score == nil || *restored.Score != 81 {
		t.Fatalf("restored session = %+v", restored)
	}
	empty := s.get(t, dashboardClient, "/api/sleep/deleted", "")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(empty.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode deleted list: %v", err)
	}
	if empty.Code != http.StatusOK || string(raw["count"]) != "0" || string(raw["items"]) != "[]" {
		t.Fatalf("empty deleted list = %d %s", empty.Code, empty.Body.String())
	}
	daily = sleepDailyMetric(t, s, dayKey)
	if daily.SleepMins == nil || *daily.SleepMins != 420 ||
		daily.SleepScore == nil || *daily.SleepScore != 81 {
		t.Fatalf("daily metrics after restore = %+v", daily)
	}

	rec = restoreSleep(t, s, appClient, id)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("repeat restore status %d: %s", rec.Code, rec.Body.String())
	}
	if got := sleepTimesOf(t, s, dashboardClient, id); !reflect.DeepEqual(got, restored) {
		t.Fatalf("repeat restore changed session: %+v, want %+v", got, restored)
	}

	rec = patchSleep(t, s, dashboardClient, id,
		`{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
		t.Fatalf("web PATCH = %d %s", rec.Code, rec.Body.String())
	}
	rec = deleteSleep(t, s, dashboardClient, id)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
		t.Fatalf("web DELETE = %d %s", rec.Code, rec.Body.String())
	}
	rec = restoreSleep(t, s, dashboardClient, id)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
		t.Fatalf("web restore = %d %s", rec.Code, rec.Body.String())
	}
	if got := sleepTimesOf(t, s, dashboardClient, id); !reflect.DeepEqual(got, restored) {
		t.Fatalf("web writes changed session: %+v, want %+v", got, restored)
	}
	if n := s.count(t, "sleep_edits"); n != 0 {
		t.Fatalf("sleep_edits after web writes = %d, want 0", n)
	}
}

func TestSleepRestoreAfterSevenDaysIsConflict(t *testing.T) {
	s := newStack(t)
	day, dayKey, start, _, _ := sleepTrimFixture(t, s)
	id := sleepID(day, "m", start)
	if rec := deleteSleep(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status %d: %s", rec.Code, rec.Body.String())
	}
	execute(t, s, `UPDATE sleep_edits SET deleted_at = now() - interval '7 days 1 second'`)
	if expired := deletedSleepList(t, s); expired.Count != 0 || len(expired.Items) != 0 {
		t.Fatalf("expired deleted list = %+v", expired)
	}
	rec := restoreSleep(t, s, appClient, id)
	if rec.Code != http.StatusConflict || errorCode(t, rec) != "restore_expired" {
		t.Fatalf("expired restore = %d %s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil ||
		envelope.Error.Message != "the restore window has passed" {
		t.Fatalf("expired restore message = %+v (%v)", envelope, err)
	}
	if rec := s.get(t, appClient, "/api/sleep/"+id, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expired session GET status %d", rec.Code)
	}
	if daily := sleepDailyMetric(t, s, dayKey); daily.SleepMins != nil {
		t.Fatalf("expired session daily metrics = %+v", daily)
	}

	execute(t, s, `UPDATE sleep_edits SET deleted_at = now() - interval '6 days 23 hours'`)
	if rec := restoreSleep(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("inside-window restore status %d: %s", rec.Code, rec.Body.String())
	}
	if daily := sleepDailyMetric(t, s, dayKey); daily.SleepMins == nil || *daily.SleepMins != 420 {
		t.Fatalf("inside-window restored daily metrics = %+v", daily)
	}
}

func TestSleepDeletedListFieldsAndOrder(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, istZone)
	mainStart := time.Date(2026, 12, 5, 17, 28, 0, 0, time.UTC)
	mainEnd := time.Date(2026, 12, 6, 1, 14, 0, 0, time.UTC)
	napStart := time.Date(2026, 12, 5, 8, 40, 0, 0, time.UTC)
	napEnd := time.Date(2026, 12, 5, 9, 22, 0, 0, time.UTC)
	uploadSleepRecord(t, s, "deleted-day1",
		testSleepRecord(t, day, &sleepInterval{mainStart, mainEnd}, &sleepInterval{napStart, napEnd}),
		mainStart, mainEnd)
	day2 := time.Date(2026, 12, 2, 0, 0, 0, 0, istZone)
	main2Start := time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC)
	main2End := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	uploadSleepRecord(t, s, "deleted-day2",
		testSleepRecord(t, day2, &sleepInterval{main2Start, main2End}, nil),
		main2Start, main2End)

	mainID := sleepID(day, "m", mainStart)
	napID := sleepID(day, "n", napStart)
	main2ID := sleepID(day2, "m", main2Start)
	for _, id := range []string{mainID, napID, main2ID} {
		if rec := deleteSleep(t, s, appClient, id); rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE %s status %d: %s", id, rec.Code, rec.Body.String())
		}
	}

	list := deletedSleepList(t, s)
	if list.Count != 3 || len(list.Items) != 3 {
		t.Fatalf("deleted list = %+v, want three items", list)
	}
	wantOrder := []string{mainID, napID, main2ID}
	for i, want := range wantOrder {
		if list.Items[i].ID != want {
			t.Fatalf("item %d id = %q, want %q", i, list.Items[i].ID, want)
		}
	}
	if got := list.Items[0]; got.DayKey != "2026-12-05" ||
		got.Start != formatUTC(mainStart) || got.End != formatUTC(mainEnd) ||
		got.Nap || got.Score == nil || *got.Score != 60 {
		t.Fatalf("main deleted item = %+v", got)
	}
	if got := list.Items[1]; got.DayKey != "2026-12-05" ||
		got.Start != formatUTC(napStart) || got.End != formatUTC(napEnd) ||
		!got.Nap || got.Score != nil {
		t.Fatalf("nap deleted item = %+v", got)
	}
	if got := list.Items[2]; got.DayKey != "2026-12-02" ||
		got.Start != formatUTC(main2Start) || got.End != formatUTC(main2End) ||
		got.Nap || got.Score == nil || *got.Score != 60 {
		t.Fatalf("second day deleted item = %+v", got)
	}
	rec := s.get(t, dashboardClient, "/api/sleep/deleted", "")
	var raw struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || len(raw.Items) != 3 {
		t.Fatalf("decode raw deleted list: %v", err)
	}
	wantKeys := []string{"dayKey", "deletedAt", "end", "id", "nap", "restoreUntil", "score", "start"}
	if keys := sortedJSONKeys(t, raw.Items[0]); !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("deleted item keys = %v, want %v", keys, wantKeys)
	}
}

func TestSleepEditStageLessKeepsStrapMinutes(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	uploadSleepRecord(t, s, "sleep-no-stages", sleepRecord(t, day, start, end), start, end)
	id := sleepID(day, "m", start)

	initial := sleepTimesOf(t, s, dashboardClient, id)
	if initial.Score == nil || *initial.Score != 60 ||
		initial.EfficiencyPct == nil || *initial.EfficiencyPct != 100 ||
		initial.StageMin != (sleepStageMinJSON{Deep: 10, Rem: 20, Light: 30}) {
		t.Fatalf("initial stage-less session = %+v", initial)
	}

	rec := patchSleep(t, s, appClient, id,
		`{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status %d: %s", rec.Code, rec.Body.String())
	}
	var trimmed sleepTimesJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &trimmed); err != nil {
		t.Fatalf("decode trim: %v", err)
	}
	if !trimmed.Edited || trimmed.Score != nil ||
		trimmed.Start != "2026-12-05T18:00:00Z" || trimmed.End != "2026-12-06T00:00:00Z" ||
		trimmed.OriginalStart != formatUTC(start) || trimmed.OriginalEnd != formatUTC(end) ||
		trimmed.EfficiencyPct == nil || *trimmed.EfficiencyPct != 100 ||
		trimmed.StageMin != (sleepStageMinJSON{Deep: 10, Rem: 20, Light: 30}) {
		t.Fatalf("trimmed stage-less session = %+v", trimmed)
	}
	rec = s.get(t, dashboardClient, "/api/sleep", "from=2026-12-05&to=2026-12-05")
	list := sleepJSON(t, rec.Code, rec.Body.Bytes())
	if len(list.Days) != 1 || list.Days[0].Main == nil ||
		list.Days[0].Main.StartedAt != "2026-12-05T18:00:00Z" ||
		list.Days[0].Main.EndedAt != "2026-12-06T00:00:00Z" ||
		list.Days[0].Main.TotalMins != 60 || list.Days[0].Main.DeepMins != 10 ||
		list.Days[0].Main.RemMins != 20 || list.Days[0].Main.LightMins != 30 {
		t.Fatalf("served stage-less day = %+v", list.Days)
	}
	daily := sleepDailyMetric(t, s, "2026-12-05")
	if daily.SleepMins == nil || *daily.SleepMins != 60 ||
		daily.SleepDeepMins == nil || *daily.SleepDeepMins != 10 ||
		daily.SleepRemMins == nil || *daily.SleepRemMins != 20 ||
		daily.SleepLightMins == nil || *daily.SleepLightMins != 30 ||
		daily.SleepEfficiencyPct == nil || *daily.SleepEfficiencyPct != 100 ||
		daily.SleepScore != nil {
		t.Fatalf("stage-less daily metrics = %+v", daily)
	}
}

func TestSleepEditRoutesWrongMethod(t *testing.T) {
	s := newStack(t)
	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/api/sleep/abc", "DELETE, GET, PATCH"},
		{http.MethodPut, "/api/sleep/abc", "DELETE, GET, PATCH"},
		{http.MethodGet, "/api/sleep/abc/restore", "POST"},
		{http.MethodPut, "/api/sleep/abc/restore", "POST"},
		{http.MethodPut, "/api/sleep/deleted", "GET"},
		{http.MethodPost, "/api/sleep/deleted", "GET"},
	}
	for _, tc := range cases {
		rec := s.serve(s.newRequest(t, appClient, tc.method, tc.path, "", nil, ""))
		if rec.Code != http.StatusMethodNotAllowed || errorCode(t, rec) != "method_not_allowed" {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if allow := rec.Header().Get("Allow"); allow != tc.allow {
			t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.path, allow, tc.allow)
		}
	}
}

func formatUTC(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
