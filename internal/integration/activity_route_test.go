package integration

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"
)

type routeBody struct {
	Points []struct {
		TS      string  `json:"ts"`
		Lat     float64 `json:"lat"`
		Lng     float64 `json:"lng"`
		HR      *int    `json:"hr"`
		Zone    *int    `json:"zone"`
		AccM    *int    `json:"accM"`
		Segment int     `json:"segment"`
	} `json:"points"`
	Splits []struct {
		Km  int  `json:"km"`
		Sec int  `json:"sec"`
		HR  *int `json:"hr"`
	} `json:"splits"`
	GPXURL string `json:"gpxUrl"`
}

type routeGPX struct {
	XMLName xml.Name `xml:"http://www.topografix.com/GPX/1/1 gpx"`
	Version string   `xml:"version,attr"`
	Creator string   `xml:"creator,attr"`
	Tracks  []struct {
		Segments []struct {
			Points []struct {
				Lat  float64 `xml:"lat,attr"`
				Lon  float64 `xml:"lon,attr"`
				Time string  `xml:"time"`
				HR   *int    `xml:"extensions>TrackPointExtension>hr"`
			} `xml:"trkpt"`
		} `xml:"trkseg"`
	} `xml:"trk"`
}

// seedRouteRun records a run with a pause between its second and third point.
func seedRouteRun(t *testing.T, s *stack) string {
	t.Helper()
	sample := func(clock string, lat float64, distanceM int, hr any) map[string]any {
		return map[string]any{
			"ts": "2026-12-06T" + clock + "Z", "lat": lat, "lng": 77.59, "distanceM": distanceM, "hr": hr,
		}
	}
	first := sample("04:00:00.250", 12.970, 0, 100)
	first["accM"] = 6
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_route_run", "sportId": "run", "state": "finished",
		"startedAt": "2026-12-06T04:00:00Z", "endedAt": "2026-12-06T04:20:00Z",
		"pauses": []any{map[string]any{"startedAt": "2026-12-06T04:05:30Z", "endedAt": "2026-12-06T04:07:00Z"}},
		"samples": []any{
			first,
			sample("04:05:00", 12.9704, 1000, 150),
			sample("04:08:00", 12.9708, 1100, 160),
			sample("04:13:00", 12.9712, 2100, nil),
			map[string]any{"ts": "2026-12-06T04:14:00Z", "hr": 190},
		},
	}), "w_route_run")
	id, _ := reply["id"].(string)
	if id == "" {
		t.Fatalf("workout reply id missing: %+v", reply)
	}
	return id
}

func decodeRoute(t *testing.T, s *stack, id string) routeBody {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/activities/"+id+"/route", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("route status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body routeBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode route: %v", err)
	}
	return body
}

func routeSummary(body routeBody) string {
	got := ""
	for _, point := range body.Points {
		got += fmt.Sprintf("%s/%s/%s/%s/%d ", point.TS, optionalIntText(point.HR),
			optionalIntText(point.Zone), optionalIntText(point.AccM), point.Segment)
	}
	for _, split := range body.Splits {
		got += fmt.Sprintf("km%d:%d:%s ", split.Km, split.Sec, optionalIntText(split.HR))
	}
	return got
}

func TestActivityRouteRecordedRunAndGPX(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)
	id := seedRouteRun(t, s)

	body := decodeRoute(t, s, id)
	unknown := optionalIntText(nil)
	point := func(ts string, hr, zone, accM, segment string) string {
		return "2026-12-06T" + ts + "Z/" + hr + "/" + zone + "/" + accM + "/" + segment + " "
	}
	want := point("04:00:00.25", "100", "1", "6", "0") +
		point("04:05:00", "150", "3", unknown, "0") +
		point("04:08:00", "160", "4", unknown, "1") +
		point("04:13:00", unknown, unknown, unknown, "1") +
		"km1:300:125 km2:300:160 "
	if got := routeSummary(body); got != want {
		t.Fatalf("route = %s\nwant %s", got, want)
	}
	if body.GPXURL != "/api/activities/"+id+"/route.gpx" {
		t.Fatalf("gpxUrl = %q", body.GPXURL)
	}

	recorder := s.get(t, dashboardClient, body.GPXURL, "")
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/gpx+xml" ||
		recorder.Header().Get("Content-Disposition") != `attachment; filename="2026-12-06.gpx"` {
		t.Fatalf("gpx = %d %v", recorder.Code, recorder.Header())
	}
	var document routeGPX
	if err := xml.Unmarshal(recorder.Body.Bytes(), &document); err != nil {
		t.Fatalf("parse gpx: %v", err)
	}
	if document.Version != "1.1" || document.Creator != "Heliolytics" || len(document.Tracks) != 1 ||
		len(document.Tracks[0].Segments) != 2 {
		t.Fatalf("gpx version=%q creator=%q tracks=%d", document.Version, document.Creator, len(document.Tracks))
	}
	index := 0
	for segment, track := range document.Tracks[0].Segments {
		for _, got := range track.Points {
			want := body.Points[index]
			if got.Lat != want.Lat || got.Lon != want.Lng || got.Time != want.TS || segment != want.Segment ||
				optionalIntText(got.HR) != optionalIntText(want.HR) {
				t.Fatalf("trkpt %d time=%s hr=%s segment=%d differs from the JSON point", index,
					got.Time, optionalIntText(got.HR), segment)
			}
			index++
		}
	}
	if index != len(body.Points) {
		t.Fatalf("gpx points = %d, want %d", index, len(body.Points))
	}

	if rec := patchActivity(t, s, appClient, id,
		`{"start":"2026-12-06T04:04:00Z","end":"2026-12-06T04:09:00Z"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
	}
	trimmed := decodeRoute(t, s, id)
	want = point("04:05:00", "150", "3", unknown, "0") + point("04:08:00", "160", "4", unknown, "1")
	if got := routeSummary(trimmed); got != want || trimmed.Splits == nil {
		t.Fatalf("trimmed route = %s\nwant %s", got, want)
	}

	if rec := deleteActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
	}
	assertNoRoute(t, s, id)
}

func TestActivityRouteTakesStrapHeartRateWithoutPhoneHeartRate(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)
	seedActivityDetailSession(t, s)
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	track := start.Unix()
	seedDetailWorkout(t, s, start, start.Add(20*time.Minute), 1, &track, nil, nil, true)
	seedDetailSamples(t, s, track, start,
		detailSampleSeed{at: start.Add(59 * time.Second), bpm: 120},
		detailSampleSeed{at: start.Add(61 * time.Second), bpm: 160},
	)
	body := func(extra ...any) []byte {
		return workoutBody(t, map[string]any{
			"clientId": "w_strap_hr", "sportId": "run", "state": "finished",
			"startedAt": "2026-12-06T04:00:00Z", "endedAt": "2026-12-06T04:20:00Z",
			"samples": append([]any{
				map[string]any{"ts": "2026-12-06T04:01:01Z", "lat": 12.97, "lng": 77.59},
				map[string]any{"ts": "2026-12-06T04:02:00Z", "lat": 12.97, "lng": 77.59},
			}, extra...),
		})
	}
	id, _ := workoutReply(t, s, body(), "w_strap_hr")["id"].(string)
	points := decodeRoute(t, s, id).Points
	if len(points) != 2 || optionalIntText(points[0].HR) != "160" || optionalIntText(points[0].Zone) != "4" || points[1].HR != nil {
		t.Fatalf("strap heart rate on the route = %+v", points)
	}

	workoutReply(t, s, body(map[string]any{"ts": "2026-12-06T04:03:00Z", "hr": 140}), "w_strap_hr")
	if points := decodeRoute(t, s, id).Points; points[0].HR != nil {
		t.Fatalf("strap heart rate was mixed into a phone recording: %+v", points)
	}
}

func assertNoRoute(t *testing.T, s *stack, id string) {
	t.Helper()
	for _, suffix := range []string{"/route", "/route.gpx"} {
		recorder := s.get(t, dashboardClient, "/api/activities/"+id+suffix, "")
		if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != "not_found" {
			t.Fatalf("%s%s = %d %s", id, suffix, recorder.Code, recorder.Body.String())
		}
	}
}

func TestActivityRouteNotFoundAndWrongMethod(t *testing.T) {
	s := newStack(t)
	assertNoRoute(t, s, "act_0000000000000000")
	assertNoRoute(t, s, "nope")

	noGPS := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_no_gps", "sportId": "run", "state": "finished",
		"startedAt": "2026-12-06T04:00:00Z", "endedAt": "2026-12-06T04:20:00Z",
		"samples": []any{map[string]any{"ts": "2026-12-06T04:00:05Z", "hr": 140}},
	}), "w_no_gps")
	noGPSID, _ := noGPS["id"].(string)
	assertNoRoute(t, s, noGPSID)

	seedActivityDetailSession(t, s)
	start := time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)
	seedDetailWorkout(t, s, start, start.Add(time.Hour), 92, nil, nil, nil, false)
	assertNoRoute(t, s, "w"+strconv.FormatInt(start.Unix(), 10))

	created := postActivity(t, s, appClient, map[string]any{
		"dayKey": "2026-12-04", "start": "2026-12-04T04:00:00Z", "end": "2026-12-04T05:00:00Z", "sportId": "run",
	})
	var manual struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &manual); err != nil || manual.ID == "" {
		t.Fatalf("manual create = %d %s", created.Code, created.Body.String())
	}
	assertNoRoute(t, s, manual.ID)

	for _, path := range []string{"/api/activities/w123/route", "/api/activities/w123/route.gpx"} {
		wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, path, "", nil, ""))
		if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != "GET" {
			t.Fatalf("POST %s = %d allow=%q", path, wrong.Code, wrong.Header().Get("Allow"))
		}
		if anonymous := s.serve(mustNewRequest(t, http.MethodGet, path)); anonymous.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s = %d", path, anonymous.Code)
		}
	}
}
