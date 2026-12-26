package integration

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

type sleepInterval struct {
	start time.Time
	end   time.Time
}

func testSleepRecord(t *testing.T, day time.Time, main, nap *sleepInterval) []byte {
	t.Helper()
	record := make([]byte, 594)
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, istZone)
	binary.LittleEndian.PutUint32(record[4:], uint32(midnight.Unix()))
	base := midnight.Unix() - 86400
	minute := func(at time.Time) int {
		t.Helper()
		diff := at.Unix() - base
		if diff%60 != 0 {
			t.Fatalf("sleep instant %s is not on a minute boundary", at)
		}
		return int(diff / 60)
	}
	if main != nil {
		start, end := minute(main.start), minute(main.end)
		if start <= 0 || end <= start || end > 0xffff {
			t.Fatalf("main interval %s..%s does not fit the record", main.start, main.end)
		}
		record[8], record[9] = 1, 1
		record[0x16] = 60
		binary.LittleEndian.PutUint16(record[0x0a:], uint16(start))
		binary.LittleEndian.PutUint16(record[0x0c:], uint16(end))
		binary.LittleEndian.PutUint16(record[0x24a:], 0)
		binary.LittleEndian.PutUint16(record[0x24c:], uint16(end-start))
		binary.LittleEndian.PutUint16(record[0x24e:], 0)
		binary.LittleEndian.PutUint16(record[0x250:], 0)
	}
	if nap != nil {
		start, end := minute(nap.start), minute(nap.end)
		if start <= 0 || end <= start || end > 0xffff {
			t.Fatalf("nap interval %s..%s does not fit the record", nap.start, nap.end)
		}
		rawEnd := end - 1
		binary.LittleEndian.PutUint16(record[0x18:], uint16(start))
		binary.LittleEndian.PutUint16(record[0x18+2:], uint16(rawEnd))
		binary.LittleEndian.PutUint16(record[0x18+4:], uint16(end-start))
		binary.LittleEndian.PutUint16(record[0x155:], uint16(start))
		binary.LittleEndian.PutUint16(record[0x155+2:], uint16(rawEnd))
		record[0x155+4] = 4
	}
	return record
}

type sleepAPISession struct {
	ID              string `json:"id"`
	StartedAt       string `json:"startedAt"`
	EndedAt         string `json:"endedAt"`
	Score           *int   `json:"score"`
	TotalMins       int    `json:"totalMins"`
	DeepMins        int    `json:"deepMins"`
	RemMins         int    `json:"remMins"`
	LightMins       int    `json:"lightMins"`
	WakeMins        int    `json:"wakeMins"`
	StagesTruncated bool   `json:"stagesTruncated"`
}

type sleepAPIDay struct {
	DayKey string            `json:"dayKey"`
	Main   *sleepAPISession  `json:"main"`
	Naps   []sleepAPISession `json:"naps"`
}

type sleepAPIResponse struct {
	Days []sleepAPIDay `json:"days"`
}

func sleepJSON(t *testing.T, status int, body []byte) sleepAPIResponse {
	t.Helper()
	if status != http.StatusOK {
		t.Fatalf("sleep status %d: %s", status, body)
	}
	var out sleepAPIResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode sleep: %v", err)
	}
	return out
}

func sleepID(day time.Time, kind string, start time.Time) string {
	return fmt.Sprintf("s%s%s%d", day.In(istZone).Format("20060102"), kind, start.Unix())
}

func TestSleepJuneFixtureDaysIDsAndRebuild(t *testing.T) {
	s := newStack(t)
	result := s.uploadOK(t, realSession(t), realCatalog(t), realBlobs(t))
	if !result.Complete || result.Types["0x48"].Status != "accepted" ||
		result.Types["0x48"].Rows != 2 || result.Types["0x48"].Dropped != 0 {
		t.Fatalf("0x48 = %+v complete=%v", result.Types["0x48"], result.Complete)
	}

	response := s.get(t, appClient, "/api/sleep", "from=2026-06-21&to=2026-06-22")
	source := sleepJSON(t, response.Code, response.Body.Bytes())
	if len(source.Days) != 1 || source.Days[0].DayKey != "2026-06-22" {
		t.Fatalf("sleep days = %+v, want only 2026-06-22", source.Days)
	}
	day := source.Days[0]
	if day.Main == nil || len(day.Naps) != 1 {
		t.Fatalf("sleep day = %+v, want main and nap", day)
	}
	mainStart := time.Date(2026, 6, 21, 19, 50, 0, 0, time.UTC)
	mainEnd := time.Date(2026, 6, 22, 1, 0, 0, 0, time.UTC)
	napStart := time.Date(2026, 6, 22, 14, 36, 0, 0, time.UTC)
	napEnd := time.Date(2026, 6, 22, 15, 50, 0, 0, time.UTC)
	dayKey := time.Date(2026, 6, 22, 0, 0, 0, 0, istZone)
	if day.Main.ID != sleepID(dayKey, "m", mainStart) ||
		day.Main.StartedAt != mainStart.Format(time.RFC3339) ||
		day.Main.EndedAt != mainEnd.Format(time.RFC3339) ||
		day.Main.TotalMins != 307 || day.Main.Score == nil || *day.Main.Score != 62 {
		t.Fatalf("main = %+v, want the June fixture main", day.Main)
	}
	if day.Naps[0].ID != sleepID(dayKey, "n", napStart) ||
		day.Naps[0].StartedAt != napStart.Format(time.RFC3339) ||
		day.Naps[0].EndedAt != napEnd.Format(time.RFC3339) ||
		day.Naps[0].TotalMins != 74 || day.Naps[0].Score != nil {
		t.Fatalf("nap = %+v, want the June fixture nap", day.Naps[0])
	}

	prior := s.get(t, appClient, "/api/sleep", "from=2026-06-21&to=2026-06-21")
	if got := sleepJSON(t, prior.Code, prior.Body.Bytes()); len(got.Days) != 0 {
		t.Fatalf("sleep days before the record = %+v, want none", got.Days)
	}

	replayed := replayIntoFreshDB(t, s)
	response = replayed.get(t, appClient, "/api/sleep", "from=2026-06-21&to=2026-06-22")
	rebuilt := sleepJSON(t, response.Code, response.Body.Bytes())
	if !reflect.DeepEqual(rebuilt, source) {
		t.Fatalf("rebuilt sleep = %+v, want %+v", rebuilt, source)
	}
}

func TestSleepRouteContract(t *testing.T) {
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, istZone)
	main := &sleepInterval{day.Add(time.Hour), day.Add(2 * time.Hour)}

	t.Run("populated", func(t *testing.T) {
		s := newStack(t)
		s.uploadOK(t,
			sessionPart(t, "sleep-route", day, day.Add(3*time.Hour)),
			catalogPart(t),
			map[string][]byte{"0x48": testSleepRecord(t, day, main, nil)})
		recorder := s.get(t, dashboardClient, "/api/sleep", "from=2026-10-01&to=2026-10-01")
		body := sleepJSON(t, recorder.Code, recorder.Body.Bytes())
		if len(body.Days) != 1 || body.Days[0].DayKey != "2026-10-01" ||
			body.Days[0].Main == nil || body.Days[0].Main.ID != sleepID(day, "m", main.start) ||
			body.Days[0].Naps == nil || len(body.Days[0].Naps) != 0 {
			t.Fatalf("populated sleep = %+v", body)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := newStack(t)
		recorder := s.get(t, appClient, "/api/sleep", "from=2026-10-01&to=2026-10-01")
		body := sleepJSON(t, recorder.Code, recorder.Body.Bytes())
		if body.Days == nil || len(body.Days) != 0 {
			t.Fatalf("empty sleep days = %v, want []", body.Days)
		}
	})

	t.Run("bad parameter", func(t *testing.T) {
		s := newStack(t)
		recorder := s.get(t, appClient, "/api/sleep", "from=bad&to=2026-10-01")
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_date" {
			t.Fatalf("bad parameter status %d body %s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("wrong method", func(t *testing.T) {
		s := newStack(t)
		recorder := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/sleep", "", nil, ""))
		if recorder.Code != http.StatusMethodNotAllowed || errorCode(t, recorder) != "method_not_allowed" {
			t.Fatalf("wrong method status %d body %s", recorder.Code, recorder.Body.String())
		}
	})
}

func TestSleepIngestDayGroupsAndPrecedence(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, istZone)
	query := "from=2026-10-01&to=2026-10-01"

	observedA := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	mainA := &sleepInterval{day.Add(time.Hour), day.Add(2 * time.Hour)}
	napA := &sleepInterval{day.Add(5 * time.Hour), day.Add(5*time.Hour + 30*time.Minute)}
	s.uploadOK(t, sessionPart(t, "sleep-group-a", observedA, observedA), catalogPart(t),
		map[string][]byte{"0x48": testSleepRecord(t, day, mainA, napA)})
	recorder := s.get(t, appClient, "/api/sleep", query)
	body := sleepJSON(t, recorder.Code, recorder.Body.Bytes())
	if len(body.Days) != 1 || body.Days[0].Main == nil ||
		body.Days[0].Main.ID != sleepID(day, "m", mainA.start) ||
		len(body.Days[0].Naps) != 1 || body.Days[0].Naps[0].ID != sleepID(day, "n", napA.start) {
		t.Fatalf("initial sleep day = %+v", body)
	}

	observedB := time.Date(2026, 10, 1, 14, 0, 0, 0, time.UTC)
	mainB := &sleepInterval{day.Add(70 * time.Minute), day.Add(130 * time.Minute)}
	s.uploadOK(t, sessionPart(t, "sleep-group-b", observedB, observedB), catalogPart(t),
		map[string][]byte{"0x48": testSleepRecord(t, day, mainB, nil)})
	recorder = s.get(t, appClient, "/api/sleep", query)
	body = sleepJSON(t, recorder.Code, recorder.Body.Bytes())
	if len(body.Days) != 1 || body.Days[0].Main == nil ||
		body.Days[0].Main.ID != sleepID(day, "m", mainB.start) ||
		body.Days[0].Naps == nil || len(body.Days[0].Naps) != 0 {
		t.Fatalf("sleep day after a main-only correction = %+v", body)
	}
	if n := s.count(t, "sleep_sessions"); n != 1 {
		t.Fatalf("sleep_sessions after correction = %d, want 1", n)
	}

	observedC := time.Date(2026, 10, 1, 15, 0, 0, 0, time.UTC)
	invalidMain := &sleepInterval{day.Add(time.Hour), day.Add(time.Hour + 20*time.Hour + time.Minute)}
	result := s.uploadOK(t, sessionPart(t, "sleep-group-c", observedC, observedC), catalogPart(t),
		map[string][]byte{"0x48": testSleepRecord(t, day, invalidMain, nil)})
	invalid := result.Types["0x48"]
	if !result.Complete || invalid.Status != "accepted" || invalid.Rows != 0 || invalid.Dropped != 1 {
		t.Fatalf("over-20h upload = %+v complete=%v, want accepted with no rows", invalid, result.Complete)
	}
	recorder = s.get(t, appClient, "/api/sleep", query)
	body = sleepJSON(t, recorder.Code, recorder.Body.Bytes())
	if len(body.Days) != 1 || body.Days[0].Main == nil ||
		body.Days[0].Main.ID != sleepID(day, "m", mainB.start) {
		t.Fatalf("sleep day after an ineligible record = %+v", body)
	}

	observedD := time.Date(2026, 10, 1, 13, 0, 0, 0, time.UTC)
	mainD := &sleepInterval{day.Add(80 * time.Minute), day.Add(140 * time.Minute)}
	s.uploadOK(t, sessionPart(t, "sleep-group-d", observedD, observedD), catalogPart(t),
		map[string][]byte{"0x48": testSleepRecord(t, day, mainD, nil)})
	recorder = s.get(t, appClient, "/api/sleep", query)
	body = sleepJSON(t, recorder.Code, recorder.Body.Bytes())
	if len(body.Days) != 1 || body.Days[0].Main == nil ||
		body.Days[0].Main.ID != sleepID(day, "m", mainB.start) {
		t.Fatalf("sleep day after an older correction = %+v", body)
	}
	if n := s.count(t, "sleep_observations"); n != 4 {
		t.Fatalf("sleep_observations = %d, want 4 retained rows", n)
	}
}

func TestSleepTruncatedRecordRejectsTypeAndKeepsCursor(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, istZone)
	valid := testSleepRecord(t, day, &sleepInterval{day.Add(time.Hour), day.Add(2 * time.Hour)}, nil)
	blob := append(append([]byte{}, valid...), valid[:len(valid)-1]...)
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	catalog := []byte(`{"chunked":[{"code":"0x48","status":"ok","cursor":"2026-10-02T00:00:00Z"}]}`)
	recorder := s.upload(t, appClient, sessionPart(t, "sleep-truncated", at, at.Add(5*time.Minute)),
		catalog, map[string][]byte{"0x48": blob})
	if recorder.Code != http.StatusOK {
		t.Fatalf("truncated sleep status %d: %s", recorder.Code, recorder.Body.String())
	}
	result := decodeResult(t, recorder)
	rejected := result.Types["0x48"]
	wantWarning := "type_rejected key=0x48 reason=invalid_framing offset=594"
	if result.Complete || rejected.Status != "partial" || rejected.Rows != 0 ||
		rejected.DataThrough != nil || len(rejected.Warnings) != 1 || rejected.Warnings[0] != wantWarning {
		t.Fatalf("truncated 0x48 = %+v complete=%v", rejected, result.Complete)
	}
	if n := s.count(t, "raw_blobs"); n != 1 {
		t.Fatalf("raw_blobs = %d, want the truncated bytes kept", n)
	}
	if n := s.count(t, "sleep_sessions"); n != 0 {
		t.Fatalf("sleep_sessions = %d, want 0", n)
	}
	if n := s.count(t, "sleep_observations"); n != 0 {
		t.Fatalf("sleep_observations = %d, want 0", n)
	}
	if n := s.count(t, "transfer_cursors"); n != 0 {
		t.Fatalf("transfer_cursors = %d, want no cursor advance", n)
	}
	coverage := s.get(t, dashboardClient, "/api/metrics/coverage", "")
	if coverage.Code != http.StatusOK {
		t.Fatalf("coverage status %d: %s", coverage.Code, coverage.Body.String())
	}
	var cov struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	if err := json.Unmarshal(coverage.Body.Bytes(), &cov); err != nil {
		t.Fatalf("decode coverage: %v", err)
	}
	if cov.Types["0x48"] != nil || cov.Cursors["0x48"] != "" {
		t.Fatalf("truncated 0x48 coverage types=%v cursors=%v", cov.Types["0x48"], cov.Cursors["0x48"])
	}
}

func TestSleepNapWithoutStages(t *testing.T) {
	s := newStack(t)
	execute(t, s, `INSERT INTO profile (sleep_need_min) VALUES (480)`)
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, istZone)
	main := &sleepInterval{day.Add(time.Hour), day.Add(7 * time.Hour)}
	nap := &sleepInterval{day.Add(13 * time.Hour), day.Add(13*time.Hour + 17*time.Minute)}
	record := testSleepRecord(t, day, main, nap)
	// The only nap stage has an unknown type and lies after the nap.
	after := binary.LittleEndian.Uint16(record[0x18+2:]) + 1
	binary.LittleEndian.PutUint16(record[0x155:], after)
	binary.LittleEndian.PutUint16(record[0x155+2:], after+191)
	record[0x155+4] = 0x80
	session := sessionPart(t, "sleep-bare-nap", day.Add(15*time.Hour), day.Add(15*time.Hour))
	blobs := map[string][]byte{"0x48": record}

	result := s.uploadOK(t, session, catalogPart(t), blobs)
	if got := result.Types["0x48"]; got.Rows != 2 || got.Dropped != 0 {
		t.Fatalf("0x48 = %+v, want the main sleep and the nap", got)
	}
	read := func() sleepAPISession {
		rec := s.get(t, appClient, "/api/sleep", "from=2026-10-01&to=2026-10-01")
		body := sleepJSON(t, rec.Code, rec.Body.Bytes())
		if len(body.Days) != 1 || len(body.Days[0].Naps) != 1 {
			t.Fatalf("sleep = %+v, want one nap", body)
		}
		return body.Days[0].Naps[0]
	}
	id := sleepID(day, "n", nap.start)
	want := sleepAPISession{
		ID:        id,
		StartedAt: nap.start.UTC().Format(time.RFC3339), EndedAt: nap.end.UTC().Format(time.RFC3339),
		TotalMins: 17, StagesTruncated: true,
	}
	if got := read(); got != want {
		t.Fatalf("nap = %+v, want %+v", got, want)
	}
	if n := s.countWhere(t, "sleep_sessions", "is_nap AND stages = '[]'::jsonb AND total_mins = 17"); n != 1 {
		t.Fatalf("stored naps without stages = %d, want 1", n)
	}
	if debt := sleepDebtOf(t, s, "2026-10-01"); debt == nil || *debt != 480-360-17 {
		t.Fatalf("sleepDebtMin = %v, want 103", formatIntPtr(debt))
	}

	s.uploadOK(t, session, catalogPart(t), blobs)
	if got := read(); got != want || s.count(t, "sleep_sessions") != 2 || s.count(t, "sleep_observations") != 2 {
		t.Fatalf("after a second upload nap = %+v", got)
	}

	times := func(rec *httptest.ResponseRecorder) sleepTimesJSON {
		if rec.Code != http.StatusOK {
			t.Fatalf("session status %d: %s", rec.Code, rec.Body.String())
		}
		var out sleepTimesJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode session: %v", err)
		}
		return out
	}
	if got := times(s.get(t, appClient, "/api/sleep/"+id, "")); got.EfficiencyPct != nil {
		t.Fatalf("efficiencyPct = %d, want null without stages", *got.EfficiencyPct)
	}
	trim := fmt.Sprintf(`{"start":%q,"end":%q}`, nap.start.UTC().Format(time.RFC3339),
		nap.start.Add(10*time.Minute).UTC().Format(time.RFC3339))
	if got := times(patchSleep(t, s, appClient, id, trim)); got.EfficiencyPct != nil {
		t.Fatalf("trimmed efficiencyPct = %d, want null without stages", *got.EfficiencyPct)
	}
	if got := read(); got.TotalMins != 10 {
		t.Fatalf("trimmed totalMins = %d, want 10", got.TotalMins)
	}
}
