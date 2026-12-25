package api

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	gpxNamespace                 = "http://www.topografix.com/GPX/1/1"
	gpxTrackPointExtensionSchema = "http://www.garmin.com/xmlschemas/TrackPointExtension/v1"
)

type routePointResponse struct {
	TS      string  `json:"ts"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	HR      *int    `json:"hr"`
	Zone    *int    `json:"zone"`
	AccM    *int    `json:"accM"`
	Segment int     `json:"segment"`
}

type activityRouteResponse struct {
	Points []routePointResponse        `json:"points"`
	Splits []activitydetail.RouteSplit `json:"splits"`
	GPXURL string                      `json:"gpxUrl"`
}

type gpxDocument struct {
	XMLName   xml.Name   `xml:"gpx"`
	Namespace string     `xml:"xmlns,attr"`
	TPX       string     `xml:"xmlns:gpxtpx,attr"`
	Version   string     `xml:"version,attr"`
	Creator   string     `xml:"creator,attr"`
	Segments  []gpxTrack `xml:"trk>trkseg"`
}

type gpxTrack struct {
	Points []gpxPoint `xml:"trkpt"`
}

type gpxPoint struct {
	Lat  string `xml:"lat,attr"`
	Lon  string `xml:"lon,attr"`
	Time string `xml:"time"`
	HR   *int   `xml:"extensions>gpxtpx:TrackPointExtension>gpxtpx:hr,omitempty"`
}

type activityRoute struct {
	served store.ServedActivity
	points []activitydetail.RoutePoint
}

// loadActivityRoute answers the request itself and returns false when there is
// no route to serve.
func (h *metricsHandler) loadActivityRoute(w http.ResponseWriter, r *http.Request) (activityRoute, bool) {
	const logRoute = "activity_route"
	ctx := r.Context()
	served, err := h.st.GetServedActivity(ctx, pathParam(r, "id"))
	if err != nil {
		writeStoreFailure(w, logRoute, err, "")
		return activityRoute{}, false
	}
	var workout *store.PhoneWorkout
	if served != nil && served.Origin == store.ActivityOriginPhone {
		workout, err = h.st.GetFinishedPhoneWorkoutByID(ctx, served.ID)
		if err != nil {
			writeStoreFailure(w, logRoute, err, "")
			return activityRoute{}, false
		}
	}
	if workout == nil || workout.EndedAt == nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return activityRoute{}, false
	}
	startedAt, endedAt := served.Row.StartedAt, served.Row.EndedAt
	points := make([]activitydetail.RoutePoint, 0, len(workout.Samples))
	phoneHR := false
	for _, sample := range workout.Samples {
		if !inActivityWindow(sample.TS, startedAt, endedAt) {
			continue
		}
		phoneHR = phoneHR || sample.HR != nil
		if sample.Lat == nil || sample.LNG == nil {
			continue
		}
		points = append(points, activitydetail.RoutePoint{
			At: sample.TS.UTC(), Lat: *sample.Lat, Lng: *sample.LNG,
			HR: sample.HR, AccM: sample.AccM, DistanceM: sample.DistanceM,
		})
	}
	if len(points) == 0 {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return activityRoute{}, false
	}
	sort.SliceStable(points, func(i, j int) bool { return points[i].At.Before(points[j].At) })
	if strapStart, ok := served.StrapWorkoutStart(); ok && !phoneHR {
		samples, _, err := h.strapHeartRate(ctx, strapStart, startedAt, endedAt)
		if err != nil {
			writeStoreFailure(w, logRoute, err, "")
			return activityRoute{}, false
		}
		activitydetail.FillHeartRate(points, samples)
	}
	var pauses []health.Pause
	if len(served.Pauses) > 0 {
		if err := json.Unmarshal(served.Pauses, &pauses); err != nil {
			writeStoreFailure(w, logRoute, err, "")
			return activityRoute{}, false
		}
	}
	activitydetail.SegmentRoute(points, pauses, endedAt)
	return activityRoute{served: *served, points: points}, true
}

func (h *metricsHandler) activityRoute(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	route, ok := h.loadActivityRoute(w, r)
	if !ok {
		return
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		writeStoreFailure(w, "activity_route", err, "")
		return
	}
	maxHrBpm, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		writeStoreFailure(w, "activity_route", err, "")
		return
	}
	bounds := activitydetail.Bounds(maxHrBpm, zoneStarts(profile))
	points := make([]routePointResponse, len(route.points))
	for i, point := range route.points {
		points[i] = routePointResponse{
			TS: point.At.Format(time.RFC3339Nano), Lat: point.Lat, Lng: point.Lng,
			HR: point.HR, AccM: point.AccM, Segment: point.Segment,
		}
		if point.HR != nil {
			points[i].Zone = new(activitydetail.ZoneOf(*point.HR, bounds))
		}
	}
	writeJSON(w, http.StatusOK, activityRouteResponse{
		Points: points,
		Splits: activitydetail.RouteSplits(route.points),
		GPXURL: "/api/activities/" + route.served.ID + "/route.gpx",
	})
}

func (h *metricsHandler) activityRouteGPX(w http.ResponseWriter, r *http.Request) {
	route, ok := h.loadActivityRoute(w, r)
	if !ok {
		return
	}
	document := gpxDocument{
		Namespace: gpxNamespace, TPX: gpxTrackPointExtensionSchema,
		Version: "1.1", Creator: "Heliolytics",
	}
	for _, point := range route.points {
		if point.Segment == len(document.Segments) {
			document.Segments = append(document.Segments, gpxTrack{})
		}
		last := &document.Segments[point.Segment]
		last.Points = append(last.Points, gpxPoint{
			Lat:  strconv.FormatFloat(point.Lat, 'f', -1, 64),
			Lon:  strconv.FormatFloat(point.Lng, 'f', -1, 64),
			Time: point.At.Format(time.RFC3339Nano),
			HR:   point.HR,
		})
	}
	body, err := xml.Marshal(document)
	if err != nil {
		writeStoreFailure(w, "activity_route", err, "")
		return
	}
	day := health.DayOf(route.served.Row.StartedAt).Format(health.DateLayout)
	w.Header().Set("Content-Type", "application/gpx+xml")
	w.Header().Set("Content-Disposition", `attachment; filename="`+day+`.gpx"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(xml.Header)); err == nil {
		_, _ = w.Write(body)
	}
}
