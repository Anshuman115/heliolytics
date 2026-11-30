package health

import "time"

// Upload type codes. Heart-rate samples carry the code of the upload type
// that produced them as their source.
const (
	TypeActivity      = "0x01"
	TypeWorkout       = "0x05"
	TypeWorkoutDetail = "0x06"
	TypePAI           = "0x0D"
	TypeStress        = "0x13"
	TypeSpO2          = "0x25"
	TypeSpO2Sleep     = "0x26"
	TypeTemperature   = "0x2E"
	TypeRespiration   = "0x38"
	TypeContinuousHR  = "0x46"
	TypeSleep         = "0x48"
	TypeHRV           = "0x49"
)

// UploadTypes are accepted upload parts. MeasuredTypes have canonical rows and
// coverage; 0x26 is retained raw only.
var (
	UploadTypes = []string{
		TypeActivity, TypeWorkout, TypeWorkoutDetail, TypePAI, TypeStress, TypeSpO2,
		TypeSpO2Sleep, TypeTemperature, TypeRespiration, TypeContinuousHR, TypeSleep, TypeHRV,
	}
	MeasuredTypes = []string{
		TypeActivity, TypeWorkout, TypeWorkoutDetail, TypePAI, TypeStress, TypeSpO2,
		TypeTemperature, TypeRespiration, TypeContinuousHR, TypeSleep, TypeHRV,
	}
)

const (
	SpO2ModeAuto   = "auto"
	SpO2ModeManual = "manual"

	KindWorkout = "workout"
	KindAuto    = "auto"
)

// Value domains shared by decoding (drop) and storage (reject). schema.sql
// carries the same bounds as CHECK constraints.
const (
	MinBPM             = 25
	MaxBPM             = 250
	MaxStepsPerMinute  = 400
	MaxCentiC          = 5000
	MaxRMSSDMS         = 300
	MinBreathsPerMin   = 4
	MaxBreathsPerMin   = 40
	MaxStress          = 100
	MinSpO2Pct         = 70
	MaxSpO2Pct         = 100
	MaxPAIScore        = 1000
	MaxSleepScore      = 100
	MinutesPerDay      = 1440
	MaxWorkoutCalories = 10000
	MaxSteps           = 2147483647
)

type HeartRateSample struct {
	At     time.Time
	Source string
	BPM    int
}

type StepSample struct {
	At    time.Time
	Steps int
}

type TemperatureSample struct {
	At     time.Time
	CentiC int
}

type HRVSample struct {
	At      time.Time
	RMSSDMS float64
}

type StressSample struct {
	At     time.Time
	Stress int
}

type RespSample struct {
	At    time.Time
	BRMin float64
}

type SpO2Sample struct {
	At     time.Time
	Source string
	Mode   string
	Pct    int
}

type SleepStagePoint struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Type  int       `json:"type"`
}

type SleepRow struct {
	StartedAt       time.Time
	EndedAt         time.Time
	DayKey          time.Time
	IsNap           bool
	Score           *int
	TotalMins       int
	DeepMins        int
	RemMins         int
	LightMins       int
	WakeMins        int
	Stages          []SleepStagePoint
	StagesTruncated bool
}

type ActivityRow struct {
	StartedAt time.Time
	EndedAt   time.Time
	Kind      string
	SportType int
	SportName string
	Calories  *int
	AvgHR     *int
	MaxHR     *int
	MinHR     *int
	Steps     *int
	HasDetail bool
}

type PAIScore struct {
	DayKey    time.Time
	SampledAt time.Time
	Score     int
}

// Observations are the canonical candidates decoded from one upload.
type Observations struct {
	HeartRate   []HeartRateSample
	Steps       []StepSample
	Temperature []TemperatureSample
	HRV         []HRVSample
	Stress      []StressSample
	Resp        []RespSample
	SpO2        []SpO2Sample
	Sleep       []SleepRow
	Workouts    []ActivityRow
	PAI         []PAIScore
}

type InstantInterval struct {
	From time.Time
	To   time.Time
}
