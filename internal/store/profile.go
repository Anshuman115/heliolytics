package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

type Profile struct {
	Name           *string
	BirthDate      *time.Time
	Sex            *string
	HeightCm       *float64
	WeightKg       *float64
	Units          *string
	TimeFormat     *string
	WeekStart      *string
	ActivityLevel  *string
	OnBetaBlockers *bool
	Pregnant       *bool
	SleepNeedMin   *int
	MaxHR          *int
	Revision       int64
}

// Optional tracks whether a patch field was supplied (including explicit null)
// or omitted.
type Optional[T any] struct {
	Set   bool
	Value *T
}

// ProfilePatch carries a partial update to the singleton profile.
type ProfilePatch struct {
	Name           Optional[string]
	BirthDate      Optional[time.Time]
	Sex            Optional[string]
	HeightCm       Optional[float64]
	WeightKg       Optional[float64]
	Units          Optional[string]
	TimeFormat     Optional[string]
	WeekStart      Optional[string]
	ActivityLevel  Optional[string]
	OnBetaBlockers Optional[bool]
	Pregnant       Optional[bool]
	SleepNeedMin   Optional[int]
	MaxHR          Optional[int]
}

// Apply returns a copy of p with only the fields marked Set in patch replaced.
func (p Profile) Apply(patch ProfilePatch) Profile {
	applyOpt(&p.Name, patch.Name)
	applyOpt(&p.BirthDate, patch.BirthDate)
	applyOpt(&p.Sex, patch.Sex)
	applyOpt(&p.HeightCm, patch.HeightCm)
	applyOpt(&p.WeightKg, patch.WeightKg)
	applyOpt(&p.Units, patch.Units)
	applyOpt(&p.TimeFormat, patch.TimeFormat)
	applyOpt(&p.WeekStart, patch.WeekStart)
	applyOpt(&p.ActivityLevel, patch.ActivityLevel)
	applyOpt(&p.OnBetaBlockers, patch.OnBetaBlockers)
	applyOpt(&p.Pregnant, patch.Pregnant)
	applyOpt(&p.SleepNeedMin, patch.SleepNeedMin)
	applyOpt(&p.MaxHR, patch.MaxHR)
	return p
}

func applyOpt[T any](dst **T, opt Optional[T]) {
	if !opt.Set {
		return
	}
	if opt.Value == nil {
		*dst = nil
		return
	}
	v := *opt.Value
	*dst = &v
}

func (s *Store) GetProfile(ctx context.Context) (Profile, error) { return getProfile(ctx, s.q) }

func (t *Tx) GetProfile(ctx context.Context) (Profile, error) { return getProfile(ctx, t.q) }

func (t *Tx) SetProfileRevision(ctx context.Context, revision int64) error {
	return t.q.SetProfileRevision(ctx, revision)
}

func getProfile(ctx context.Context, q *db.Queries) (Profile, error) {
	row, err := q.SelectProfile(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Profile{}, nil
		}
		return Profile{}, err
	}
	var p Profile
	p.Name = textVal(row.Name)
	p.Sex = textVal(row.Sex)
	p.HeightCm = numericVal(row.HeightCm)
	p.WeightKg = numericVal(row.WeightKg)
	if row.BirthDate.Valid {
		p.BirthDate = new(dateOf(row.BirthDate))
	}
	p.Units = textVal(row.Units)
	p.TimeFormat = textVal(row.TimeFormat)
	p.WeekStart = textVal(row.WeekStart)
	p.ActivityLevel = textVal(row.ActivityLevel)
	p.OnBetaBlockers = boolVal(row.OnBetaBlockers)
	p.Pregnant = boolVal(row.Pregnant)
	p.SleepNeedMin = int2Val(row.SleepNeedMin)
	p.MaxHR = int2Val(row.MaxHr)
	p.Revision = row.Revision
	return p, nil
}

func (t *Tx) PutProfile(ctx context.Context, p Profile) error {
	if err := checkEnum("sex", p.Sex, "male", "female"); err != nil {
		return err
	}
	if p.HeightCm != nil && (*p.HeightCm < 50 || *p.HeightCm > 250) {
		return invalidRow("profile", "height_cm out of range")
	}
	if p.WeightKg != nil && (*p.WeightKg < 20 || *p.WeightKg > 300) {
		return invalidRow("profile", "weight_kg out of range")
	}
	if err := checkEnum("units", p.Units, "metric", "imperial"); err != nil {
		return err
	}
	if err := checkEnum("time_format", p.TimeFormat, "24h", "12h"); err != nil {
		return err
	}
	if err := checkEnum("week_start", p.WeekStart, "monday", "sunday", "saturday"); err != nil {
		return err
	}
	if err := checkEnum("activity_level", p.ActivityLevel, "none", "light", "low", "mid", "high"); err != nil {
		return err
	}
	if p.SleepNeedMin != nil && (*p.SleepNeedMin < health.MinSleepNeedMin || *p.SleepNeedMin > health.MaxSleepNeedMin) {
		return invalidRow("profile", "sleep_need_min out of range")
	}
	if p.MaxHR != nil && (*p.MaxHR < health.MinMaxHR || *p.MaxHR > health.MaxMaxHR) {
		return invalidRow("profile", "max_hr out of range")
	}
	birthDate := p.BirthDate
	if birthDate != nil {
		day := health.DayOf(*birthDate)
		if !day.After(health.Day(1900, time.January, 1)) {
			return invalidRow("profile", "birth_date must be after 1900-01-01")
		}
		birthDate = new(day)
	}
	height, err := numericPtr(p.HeightCm)
	if err != nil {
		return invalidRow("profile", "height_cm not representable")
	}
	weight, err := numericPtr(p.WeightKg)
	if err != nil {
		return invalidRow("profile", "weight_kg not representable")
	}
	return t.q.UpsertProfile(ctx, db.UpsertProfileParams{
		Name:           textPtr(p.Name),
		BirthDate:      datePtr(birthDate),
		Sex:            textPtr(p.Sex),
		HeightCm:       height,
		WeightKg:       weight,
		Units:          textPtr(p.Units),
		TimeFormat:     textPtr(p.TimeFormat),
		WeekStart:      textPtr(p.WeekStart),
		ActivityLevel:  textPtr(p.ActivityLevel),
		OnBetaBlockers: boolPtr(p.OnBetaBlockers),
		Pregnant:       boolPtr(p.Pregnant),
		SleepNeedMin:   int2Ptr(p.SleepNeedMin),
		MaxHr:          int2Ptr(p.MaxHR),
	})
}

func checkEnum(field string, v *string, allowed ...string) error {
	if v == nil || slices.Contains(allowed, *v) {
		return nil
	}
	return invalidRow("profile", "%s invalid", field)
}
