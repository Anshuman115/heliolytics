package store

import (
	"encoding/json"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type RollupInputs struct {
	HR           []health.HeartRateSample
	Steps        []health.StepSample
	Temperatures []TemperatureReadRow
	HRV          []health.HRVSample
	Stress       []health.StressSample
	Resp         []health.RespSample
	SpO2         []health.SpO2Sample
	Sleep        []health.SleepRow
	Activities   []health.ActivityRow
	PAI          []health.PAIScore
}

type DailyAggregate struct {
	DayKey             time.Time
	Steps              *int
	AvgHR              *float64
	RestingHR          *float64
	HRVRMSSDMS         *float64
	RespRate           *float64
	SpO2Avg            *float64
	SpO2Min            *int
	SpO2SleepAvg       *float64
	SpO2SleepMin       *int
	SpO2N              int
	StressAvg          *float64
	SkinTempNightC     *float64
	SleepScore         *int
	SleepMins          *int
	SleepDeepMins      *int
	SleepRemMins       *int
	SleepLightMins     *int
	SleepWakeMins      *int
	TimeInBedMins      *int
	SleepEfficiencyPct *int
	NapCount           int
	WorkoutCount       int
	AutoActivityCount  int
	WorkoutCalories    *int
	PAIScore           *int
	TRIMP              *float64
}

type LoadUpdate struct {
	DayKey time.Time
	TRIMP  *float64
}

type ReadinessUpdate struct {
	DayKey         time.Time
	Score          *int
	Components     json.RawMessage
	TempDeviationC *float64
}
