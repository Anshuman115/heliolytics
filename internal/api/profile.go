package api

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/maxhr"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type profileHandler struct {
	st     *store.Store
	update ProfileFunc
	now    func() time.Time
}

type profilePayload struct {
	name           store.Optional[string]
	birthDate      store.Optional[string]
	sex            store.Optional[string]
	heightCm       store.Optional[json.Number]
	weightKg       store.Optional[json.Number]
	units          store.Optional[string]
	timeFormat     store.Optional[string]
	weekStart      store.Optional[string]
	activityLevel  store.Optional[string]
	onBetaBlockers store.Optional[bool]
	pregnant       store.Optional[bool]
	sleepNeedMin   store.Optional[json.Number]
	maxHr          store.Optional[json.Number]
}

type hrZonesPayload struct {
	maxHr      *int
	zoneStarts *[5]int
}

type profileResponse struct {
	Name                 *string  `json:"name"`
	BirthDate            *string  `json:"birthDate"`
	Sex                  *string  `json:"sex"`
	HeightCm             *float64 `json:"heightCm"`
	WeightKg             *float64 `json:"weightKg"`
	Units                *string  `json:"units"`
	TimeFormat           *string  `json:"timeFormat"`
	WeekStart            *string  `json:"weekStart"`
	ActivityLevel        *string  `json:"activityLevel"`
	OnBetaBlockers       *bool    `json:"onBetaBlockers"`
	Pregnant             *bool    `json:"pregnant"`
	SleepNeedMin         *int     `json:"sleepNeedMin"`
	SleepNeedSource      *string  `json:"sleepNeedSource"`
	SleepNeedAgeRangeMin *int     `json:"sleepNeedAgeRangeMin"`
	SleepNeedAgeRangeMax *int     `json:"sleepNeedAgeRangeMax"`
	BodyConfirmedAt      *string  `json:"bodyConfirmedAt"`
	ActivityAnsweredAt   *string  `json:"activityAnsweredAt"`
}

type hrZonesResponse struct {
	MaxHrBpm        int       `json:"maxHrBpm"`
	Source          string    `json:"source"`
	ZoneStartsPct   [5]int    `json:"zoneStartsPct"`
	ProfileRevision int64     `json:"profileRevision"`
	ModelVersion    string    `json:"modelVersion"`
	ResolvedAt      time.Time `json:"resolvedAt"`
}

func (h *profileHandler) get(w http.ResponseWriter, r *http.Request) {
	p, err := h.st.GetProfile(r.Context())
	if err != nil {
		writeStoreFailure(w, "profile", err, "")
		return
	}
	writeJSON(w, http.StatusOK, profileResponseOf(p, health.DayOf(h.now())))
}

func (h *profileHandler) hrZones(w http.ResponseWriter, r *http.Request) {
	out, err := h.resolveHRZones(r.Context(), h.now())
	if err != nil {
		writeStoreFailure(w, "hr_zones", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *profileHandler) resolveHRZones(ctx context.Context, now time.Time) (hrZonesResponse, error) {
	p, err := h.st.GetProfile(ctx)
	if err != nil {
		return hrZonesResponse{}, err
	}
	bpm, source, err := resolveMaxHR(ctx, h.st, p, now)
	if err != nil {
		return hrZonesResponse{}, err
	}
	return hrZonesResponse{
		MaxHrBpm:        bpm,
		Source:          source,
		ZoneStartsPct:   zoneStarts(p),
		ProfileRevision: p.Revision,
		ModelVersion:    maxhr.ModelVersion,
		ResolvedAt:      now.UTC().Truncate(time.Second),
	}, nil
}

func prepareHRZones(_ *http.Request, body []byte) (any, error) {
	invalidBody := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidProfile)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	if len(fields) != 2 {
		return nil, invalidBody
	}
	rawMax, hasMax := fields["maxHrBpm"]
	rawStarts, hasStarts := fields["zoneStartsPct"]
	if !hasMax || !hasStarts {
		return nil, invalidBody
	}
	var payload hrZonesPayload
	number, ok := decodeNullableNumber(rawMax)
	if !ok {
		return nil, invalidBody
	}
	if number != nil {
		bpm, ok := boundedInt(*number, health.MinMaxHR, health.MaxMaxHR)
		if !ok {
			return nil, invalid
		}
		payload.maxHr = &bpm
	}
	if trimmed := bytes.TrimSpace(rawStarts); string(trimmed) != "null" {
		var values []json.RawMessage
		if err := json.Unmarshal(trimmed, &values); err != nil {
			return nil, invalidBody
		}
		if len(values) != 5 {
			return nil, invalid
		}
		var starts [5]int
		for i, raw := range values {
			value, ok := decodeNullableNumber(raw)
			if !ok || value == nil {
				return nil, invalidBody
			}
			pct, ok := boundedInt(*value, 30, 99)
			if !ok {
				return nil, invalid
			}
			starts[i] = pct
		}
		for i := 1; i < len(starts); i++ {
			if starts[i] <= starts[i-1] {
				return nil, invalid
			}
		}
		payload.zoneStarts = &starts
	}
	return payload, nil
}

func (h *profileHandler) putHrZones(w http.ResponseWriter, r *http.Request) {
	payload, ok := middleware.Payload(r).(hrZonesPayload)
	if !ok {
		middleware.WriteCode(w, http.StatusInternalServerError, middleware.CodeInternal)
		return
	}
	patch := store.ProfilePatch{
		MaxHR:         store.Optional[int]{Set: true, Value: payload.maxHr},
		ZoneStartsPct: store.Optional[[5]int]{Set: true, Value: payload.zoneStarts},
	}
	if err := h.update(r.Context(), patch); err != nil {
		writeStoreFailure(w, "hr_zones", err, middleware.CodeInvalidProfile)
		return
	}
	out, err := h.resolveHRZones(r.Context(), h.now())
	if err != nil {
		writeStoreFailure(w, "hr_zones", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func zoneStarts(p store.Profile) [5]int {
	if p.ZoneStartsPct != nil {
		return *p.ZoneStartsPct
	}
	return maxhr.ZoneStartsPct
}

// resolveMaxHR builds the shared max-HR input for a profile at now.
func resolveMaxHR(ctx context.Context, st *store.Store, p store.Profile, now time.Time) (int, string, error) {
	obs, err := st.MaxHRObservations(ctx, now.Add(-maxhr.Window), now)
	if err != nil {
		return 0, "", err
	}
	in := maxhr.Input{ManualBPM: p.MaxHR, Observations: obs}
	if p.BirthDate != nil {
		in.Age = new(health.CompletedAge(now, *p.BirthDate))
	}
	bpm, source := maxhr.Resolve(in)
	return bpm, source, nil
}

func profileResponseOf(p store.Profile, today time.Time) profileResponse {
	var birthDate *string
	if p.BirthDate != nil {
		formatted := p.BirthDate.Format(health.DateLayout)
		birthDate = &formatted
	}
	var rangeMin, rangeMax *int
	if p.BirthDate != nil {
		if age := health.CompletedAge(today, *p.BirthDate); age >= 0 {
			lo, hi, _ := sleepGuideline(age)
			rangeMin, rangeMax = &lo, &hi
		}
	}
	needMin := profileSleepNeed(p, today)
	var needSource *string
	if p.SleepNeedMin != nil {
		src := "profile"
		needSource = &src
	} else if needMin != nil {
		src := "age"
		needSource = &src
	}
	return profileResponse{
		Name:                 p.Name,
		BirthDate:            birthDate,
		Sex:                  p.Sex,
		HeightCm:             p.HeightCm,
		WeightKg:             p.WeightKg,
		Units:                p.Units,
		TimeFormat:           p.TimeFormat,
		WeekStart:            p.WeekStart,
		ActivityLevel:        p.ActivityLevel,
		OnBetaBlockers:       p.OnBetaBlockers,
		Pregnant:             p.Pregnant,
		SleepNeedMin:         needMin,
		SleepNeedSource:      needSource,
		SleepNeedAgeRangeMin: rangeMin,
		SleepNeedAgeRangeMax: rangeMax,
		BodyConfirmedAt:      formatOptional(p.BodyConfirmedAt),
		ActivityAnsweredAt:   formatOptional(p.ActivityAnsweredAt),
	}
}

// sleepTarget is the goals sleep target, else the profile sleep need.
func sleepTarget(goals *health.Goals[int32], profile store.Profile, today time.Time) (*int, *string) {
	if goals != nil {
		target := int(goals.SleepMin)
		source := "goal"
		return &target, &source
	}
	if need := profileSleepNeed(profile, today); need != nil {
		target := *need
		source := "need"
		return &target, &source
	}
	return nil, nil
}

// profileSleepNeed is the explicit sleep need, else the age guideline midpoint.
func profileSleepNeed(p store.Profile, today time.Time) *int {
	if p.SleepNeedMin != nil {
		v := *p.SleepNeedMin
		return &v
	}
	if p.BirthDate != nil {
		if age := health.CompletedAge(today, *p.BirthDate); age >= 0 {
			_, _, mid := sleepGuideline(age)
			return &mid
		}
	}
	return nil
}

func sleepGuideline(age int) (min, max, mid int) {
	switch {
	case age >= 65:
		return 420, 480, 450
	case age >= 18:
		return 420, 540, 480
	case age >= 14:
		return 480, 600, 540
	case age >= 6:
		return 540, 660, 600
	case age >= 3:
		return 600, 780, 690
	case age >= 1:
		return 660, 840, 750
	default:
		return 720, 900, 810
	}
}

func (h *profileHandler) prepare(r *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	if len(fields) == 0 {
		return nil, invalid
	}

	var payload profilePayload
	for key, raw := range fields {
		switch key {
		case "name":
			if !parseOpt(raw, decodeNullableString, &payload.name) {
				return nil, invalid
			}
		case "birthDate":
			if !parseOpt(raw, decodeNullableString, &payload.birthDate) {
				return nil, invalid
			}
		case "sex":
			if !parseOpt(raw, decodeNullableString, &payload.sex) {
				return nil, invalid
			}
		case "activityLevel":
			if !parseOpt(raw, decodeNullableString, &payload.activityLevel) {
				return nil, invalid
			}
		case "units":
			if !parseRequiredOpt(raw, decodeNonNullString, &payload.units) {
				return nil, invalid
			}
		case "timeFormat":
			if !parseRequiredOpt(raw, decodeNonNullString, &payload.timeFormat) {
				return nil, invalid
			}
		case "weekStart":
			if !parseRequiredOpt(raw, decodeNonNullString, &payload.weekStart) {
				return nil, invalid
			}
		case "heightCm":
			if !parseOpt(raw, decodeNullableNumber, &payload.heightCm) {
				return nil, invalid
			}
		case "weightKg":
			if !parseOpt(raw, decodeNullableNumber, &payload.weightKg) {
				return nil, invalid
			}
		case "sleepNeedMin":
			if !parseOpt(raw, decodeNullableNumber, &payload.sleepNeedMin) {
				return nil, invalid
			}
		case "maxHr":
			if !parseOpt(raw, decodeNullableNumber, &payload.maxHr) {
				return nil, invalid
			}
		case "onBetaBlockers":
			if !parseRequiredOpt(raw, decodeBool, &payload.onBetaBlockers) {
				return nil, invalid
			}
		case "pregnant":
			if !parseRequiredOpt(raw, decodeBool, &payload.pregnant) {
				return nil, invalid
			}
		default:
			return nil, invalid
		}
	}
	return &payload, nil
}

func parseOpt[T any](raw json.RawMessage, decode func(json.RawMessage) (*T, bool), dst *store.Optional[T]) bool {
	val, ok := decode(raw)
	if !ok {
		return false
	}
	dst.Set = true
	dst.Value = val
	return true
}

func parseRequiredOpt[T any](raw json.RawMessage, decode func(json.RawMessage) (T, bool), dst *store.Optional[T]) bool {
	val, ok := decode(raw)
	if !ok {
		return false
	}
	dst.Set = true
	dst.Value = &val
	return true
}

func decodeNonNullString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return "", false
	}
	return decodeString(trimmed)
}

func decodeBool(raw json.RawMessage) (bool, bool) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func (h *profileHandler) put(w http.ResponseWriter, r *http.Request) {
	payload, ok := middleware.Payload(r).(*profilePayload)
	if !ok {
		middleware.WriteCode(w, http.StatusInternalServerError, middleware.CodeInternal)
		return
	}
	patch, failure := h.validate(payload)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	if err := h.update(r.Context(), patch); err != nil {
		writeStoreFailure(w, "profile", err, middleware.CodeInvalidProfile)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *profileHandler) validate(payload *profilePayload) (store.ProfilePatch, *middleware.Error) {
	invalid := middleware.Fail(http.StatusUnprocessableEntity, middleware.CodeInvalidProfile)
	var patch store.ProfilePatch

	if payload.name.Set {
		patch.Name.Set = true
		if payload.name.Value != nil {
			if utf8.RuneCountInString(*payload.name.Value) > 100 || hasControl(*payload.name.Value) {
				return store.ProfilePatch{}, invalid
			}
			name := *payload.name.Value
			patch.Name.Value = &name
		}
	}
	if payload.birthDate.Set {
		patch.BirthDate.Set = true
		if payload.birthDate.Value != nil {
			birthDate, err := health.ParseDay(*payload.birthDate.Value)
			if err != nil {
				return store.ProfilePatch{}, invalid
			}
			if !birthDate.After(health.Day(1900, time.January, 1)) || birthDate.After(health.DayOf(h.now())) {
				return store.ProfilePatch{}, invalid
			}
			patch.BirthDate.Value = &birthDate
		}
	}

	var ok bool
	if patch.Sex, ok = validateEnum(payload.sex, "male", "female"); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.HeightCm, ok = validateFloatOpt(payload.heightCm, 50, 250); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.WeightKg, ok = validateFloatOpt(payload.weightKg, 20, 300); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.Units, ok = validateEnum(payload.units, "metric", "imperial"); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.TimeFormat, ok = validateEnum(payload.timeFormat, "24h", "12h"); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.WeekStart, ok = validateEnum(payload.weekStart, "monday", "sunday", "saturday"); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.ActivityLevel, ok = validateEnum(payload.activityLevel, "none", "light", "low", "mid", "high"); !ok {
		return store.ProfilePatch{}, invalid
	}
	if payload.onBetaBlockers.Set {
		v := *payload.onBetaBlockers.Value
		patch.OnBetaBlockers = store.Optional[bool]{Set: true, Value: &v}
	}
	if payload.pregnant.Set {
		v := *payload.pregnant.Value
		patch.Pregnant = store.Optional[bool]{Set: true, Value: &v}
	}
	if patch.SleepNeedMin, ok = validateIntOpt(payload.sleepNeedMin, health.MinSleepNeedMin, health.MaxSleepNeedMin); !ok {
		return store.ProfilePatch{}, invalid
	}
	if patch.MaxHR, ok = validateIntOpt(payload.maxHr, health.MinMaxHR, health.MaxMaxHR); !ok {
		return store.ProfilePatch{}, invalid
	}
	return patch, nil
}

func validateEnum(opt store.Optional[string], allowed ...string) (store.Optional[string], bool) {
	if !opt.Set {
		return store.Optional[string]{}, true
	}
	if opt.Value == nil {
		return store.Optional[string]{Set: true}, true
	}
	if !slices.Contains(allowed, *opt.Value) {
		return store.Optional[string]{}, false
	}
	v := *opt.Value
	return store.Optional[string]{Set: true, Value: &v}, true
}

func validateFloatOpt(opt store.Optional[json.Number], min, max float64) (store.Optional[float64], bool) {
	if !opt.Set {
		return store.Optional[float64]{}, true
	}
	if opt.Value == nil {
		return store.Optional[float64]{Set: true}, true
	}
	v, ok := boundedNumber(*opt.Value, min, max)
	if !ok {
		return store.Optional[float64]{}, false
	}
	return store.Optional[float64]{Set: true, Value: &v}, true
}

func validateIntOpt(opt store.Optional[json.Number], min, max int) (store.Optional[int], bool) {
	if !opt.Set {
		return store.Optional[int]{}, true
	}
	if opt.Value == nil {
		return store.Optional[int]{Set: true}, true
	}
	v, ok := boundedInt(*opt.Value, min, max)
	if !ok {
		return store.Optional[int]{}, false
	}
	return store.Optional[int]{Set: true, Value: &v}, true
}

func boundedNumber(number json.Number, min, max float64) (float64, bool) {
	value, err := strconv.ParseFloat(string(number), 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return 0, false
	}
	if value < min || value > max {
		return 0, false
	}
	return value, true
}

func boundedInt(number json.Number, min, max int) (int, bool) {
	value, err := strconv.ParseFloat(string(number), 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) || math.Trunc(value) != value {
		return 0, false
	}
	if value < float64(min) || value > float64(max) {
		return 0, false
	}
	return int(value), true
}

func hasControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
