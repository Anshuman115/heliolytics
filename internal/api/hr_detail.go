package api

import (
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const maxHRDetailWindow = 10 * time.Minute

type hrReading struct {
	BPM       int    `json:"bpm"`
	SampledAt string `json:"sampledAt"`
	Source    string `json:"source"`
}

type hrMinuteSummary struct {
	AvgBPM     int `json:"avgBpm"`
	MinBPM     int `json:"minBpm"`
	MaxBPM     int `json:"maxBpm"`
	PointCount int `json:"pointCount"`
}

type hrPoint struct {
	BPM       int    `json:"bpm"`
	SampledAt string `json:"sampledAt"`
	Source    string `json:"source"`
}

type hrSecondBySecond struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	MaxBPM *int      `json:"maxBpm"`
	MinBPM *int      `json:"minBpm"`
	Points []hrPoint `json:"points"`
}

type hrSpot struct {
	Kind      string  `json:"kind"`
	SampledAt string  `json:"sampledAt"`
	Value     float64 `json:"value"`
	Source    string  `json:"source"`
	Unit      string  `json:"unit"`
}

type hrResponse struct {
	Days           []store.CompactDay `json:"days"`
	Latest         *hrReading         `json:"latest"`
	MinuteSummary  *hrMinuteSummary   `json:"minuteSummary"`
	SecondBySecond *hrSecondBySecond  `json:"secondBySecond"`
	SpotReadings   *[]hrSpot          `json:"spotReadings"`
}

// detailBounds parses an optional paired [detailFrom, detailTo) window inside
// one requested IST day and returns it only when both are present.
func (h *metricsHandler) detailBounds(r *http.Request, from, to string) (time.Time, time.Time, bool, *middleware.Error) {
	query := r.URL.Query()
	hasFrom := query.Has("detailFrom")
	hasTo := query.Has("detailTo")
	if !hasFrom && !hasTo {
		return time.Time{}, time.Time{}, false, nil
	}
	if hasFrom != hasTo || len(query["detailFrom"]) != 1 || len(query["detailTo"]) != 1 {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	if from != to {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidRange)
	}
	start, err := time.Parse(time.RFC3339, query.Get("detailFrom"))
	if err != nil {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	end, err := time.Parse(time.RFC3339, query.Get("detailTo"))
	if err != nil {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	day, err := health.ParseDay(from)
	if err != nil {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	if start.After(end) {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidRange)
	}
	if end.Sub(start) > maxHRDetailWindow {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeRangeTooLarge)
	}
	if start.Before(day) || end.After(day.AddDate(0, 0, 1)) {
		return time.Time{}, time.Time{}, false, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidRange)
	}
	return start, end, true, nil
}

// hrSourcePriority ranks the continuous sources at one second; lower wins:
// 0x57 blocks, then 0x4C, then 0x55. 0x02 is a spot and never continuous.
func hrSourcePriority(source string) int {
	switch source {
	case health.TypeHRBlocks:
		return 0
	case health.TypeHRFlatOlder:
		return 1
	case health.TypeHRFlat:
		return 2
	default:
		return -1
	}
}

// selectHRPoints keeps one continuous reading per exact second, the highest
// priority source present, in time order.
func selectHRPoints(rows []store.HRPoint) []hrPoint {
	bySecond := make(map[time.Time]store.HRPoint, len(rows))
	order := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		if hrSourcePriority(r.Source) < 0 {
			continue
		}
		prev, seen := bySecond[r.At]
		if !seen {
			order = append(order, r.At)
		}
		if !seen || hrSourcePriority(r.Source) < hrSourcePriority(prev.Source) {
			bySecond[r.At] = r
		}
	}
	sort.Slice(order, func(i, j int) bool { return order[i].Before(order[j]) })
	out := make([]hrPoint, 0, len(order))
	for _, at := range order {
		r := bySecond[at]
		out = append(out, hrPoint{BPM: r.BPM, SampledAt: formatInstant(r.At), Source: r.Source})
	}
	return out
}

// windowExtremes returns the max and min of the window's points, both nil when
// it has none.
func windowExtremes(points []hrPoint) (*int, *int) {
	if len(points) == 0 {
		return nil, nil
	}
	minBPM, maxBPM := points[0].BPM, points[0].BPM
	for _, p := range points[1:] {
		minBPM = min(minBPM, p.BPM)
		maxBPM = max(maxBPM, p.BPM)
	}
	return &maxBPM, &minBPM
}

// latestReading is the newest eligible continuous reading, or the newest
// minute reading when no continuous source recorded anything that day.
func latestReading(latest *store.HRLatest, minutes []store.HeartRateMinuteMean) *hrReading {
	if latest != nil {
		return &hrReading{BPM: latest.BPM, SampledAt: formatInstant(latest.At), Source: latest.Source}
	}
	if len(minutes) == 0 {
		return nil
	}
	last := minutes[len(minutes)-1]
	return &hrReading{BPM: last.BPM, SampledAt: formatInstant(last.MinuteAt), Source: last.Source}
}

// summarizeMinutes reduces the day's one-per-minute values to their summary,
// or nil when the day has no minute packet.
func summarizeMinutes(rows []store.HeartRateMinuteMean) *hrMinuteSummary {
	if len(rows) == 0 {
		return nil
	}
	out := hrMinuteSummary{MinBPM: rows[0].BPM, MaxBPM: rows[0].BPM}
	total := 0
	for _, r := range rows {
		total += r.BPM
		out.MinBPM = min(out.MinBPM, r.BPM)
		out.MaxBPM = max(out.MaxBPM, r.BPM)
	}
	out.AvgBPM = int(math.Round(float64(total) / float64(len(rows))))
	out.PointCount = len(rows)
	return &out
}

func hrSpots(rows []store.HRSpot) []hrSpot {
	out := make([]hrSpot, 0, len(rows))
	for _, r := range rows {
		out = append(out, hrSpot{
			Kind: r.Kind, SampledAt: formatInstant(r.At), Value: float64(r.Value),
			Source: r.Source, Unit: r.Unit,
		})
	}
	return out
}
