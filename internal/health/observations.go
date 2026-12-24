package health

import (
	"regexp"
	"time"
)

// Upload type codes. Heart-rate and stress samples carry the code of the upload type
// that produced them as their source.
const (
	TypeActivity       = "0x01"
	TypeActivityDetail = "0x58"
	TypeWorkout        = "0x05"
	TypeWorkoutDetail  = "0x06"
	TypePAI            = "0x0D"
	TypePAIChannel     = "ch0022_0c"
	TypeStressSpot     = "0x12"
	TypeStress         = "0x13"
	TypeSpO2           = "0x25"
	TypeSpO2Sleep      = "0x26"
	TypeTemperature    = "0x2E"
	TypeRespiration    = "0x38"
	TypeRecoveryHR     = "0x46"
	TypeSleep          = "0x48"
	TypeHRV            = "0x49"
	TypeBreathing      = "0x4A"
	TypeSDNN           = "0x4E"
	TypeHRBlocks       = "0x57"
	TypeDailyRestingHR = "0x3A"
	TypeDailyMaxHR     = "0x3D"
	TypeHRManual       = "0x02"
	TypeHRFlatOlder    = "0x4C"
	TypeHRFlat         = "0x55"
	TypeWorkoutEffect  = "0x3B"
	TypeStrapReadiness = "ch0049_08"
	TypeProbe          = "probe"
)

// PartKeyPattern matches the key of a "<key>_raw.bin" upload part.
var PartKeyPattern = regexp.MustCompile(`^(0x[0-9A-F]{2}|ch[0-9a-f]{4}_[0-9a-f]{2}|probe)$`)

// ParsedTypes are the upload types that have a parser. Every key that matches
// PartKeyPattern is accepted; a key outside this list is stored raw only.
// MeasuredTypes have canonical rows and coverage; 0x26 is retained raw only.
var (
	ParsedTypes = []string{
		TypeActivity, TypeWorkout, TypeWorkoutDetail, TypePAI, TypeStress, TypeSpO2,
		TypeSpO2Sleep, TypeTemperature, TypeRespiration, TypeRecoveryHR, TypeSleep, TypeHRV,
		TypeHRBlocks, TypeProbe, TypePAIChannel, TypeStressSpot,
		TypeHRManual, TypeHRFlatOlder, TypeHRFlat,
		TypeDailyRestingHR, TypeDailyMaxHR, TypeSDNN, TypeBreathing, TypeActivityDetail, TypeWorkoutEffect,
		TypeStrapReadiness,
	}
	MeasuredTypes = []string{
		TypeActivity, TypeWorkout, TypeWorkoutDetail, TypePAI, TypeStress, TypeSpO2,
		TypeTemperature, TypeRespiration, TypeRecoveryHR, TypeSleep, TypeHRV,
	}
	// KnownRawKeys are accepted keys with no parser. They are stored raw and
	// reported raw_only without an unknown_part warning.
	KnownRawKeys = []string{
		"0x07", "0x08", "0x0B", "0x11", "0x1E", "0x2C", "0x30",
		"0x39", "0x3F", "0x40", "0x42",
		"0x27",
		"ch0049_0c", "ch0049_06",
	}
)

const (
	SpO2ModeAuto   = "auto"
	SpO2ModeManual = "manual"

	KindWorkout = "workout"
	KindAuto    = "auto"
)

// Value domains shared by decoding (drop) and storage (reject). The schema
// carries the same bounds as CHECK constraints.
const (
	MinBPM             = 25
	MaxBPM             = 250
	MinPerSecondBPM    = 30
	MaxPerSecondBPM    = 220
	MinDailyBPM        = 30
	MaxDailyRestingBPM = 120
	MaxDailyPeakBPM    = 220
	MaxStepsPerMinute  = 400
	MaxCentiC          = 5000
	MaxRMSSDMS         = 300
	MinSDNNCentiMS     = 100
	MaxSDNNCentiMS     = 40000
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
	MinSleepNeedMin    = 300
	MaxSleepNeedMin    = 720
	MinMaxHR           = 120
	MaxMaxHR           = 230
)

type HeartRateSample struct {
	At             time.Time
	Source         string
	BPM            int
	TZQuarterHours int8 // Only set for TypeHRManual.
	OutOfRange     bool
}

type ActivityMinute struct {
	At         time.Time
	Raw        [8]byte
	Blank      bool
	OutOfRange bool
	OffWrist   bool
}

type ActivityDetailMinute struct {
	At           time.Time
	Version      int
	DistanceType int
	Floors       int
	Run          int
	FatBurn      int
	Stand        int
	Walk         int
	Sit          int
	Steps        int
	Calories     int
	DistanceCm   int
	Blank        bool
	OutOfRange   bool
}

// WearMinute is one usable activity minute: not blank and not flagged.
// Raw is the first wire byte; its low nibble is the wear mode.
type WearMinute struct {
	At       time.Time
	Raw      byte
	OffWrist bool
}

type StepSample struct {
	At         time.Time
	Steps      int
	OutOfRange bool
}

type TemperatureSample struct {
	At         time.Time
	CentiC     int
	OutOfRange bool
}

type HRVSample struct {
	At         time.Time
	RMSSDMS    float64
	OutOfRange bool
}

type SDNNSample struct {
	At             time.Time
	TZQuarterHours int8
	SDNNCentiMS    int64
	OutOfRange     bool
}

// SleepOxygenNight is one 0x4A header. Units for the oxygen fields are not
// established, so values stay as sent.
type SleepOxygenNight struct {
	BelongTime  time.Time
	ValidTime   uint32
	ODIRefined  uint32
	ODIScore    uint8
	ODIDispCode uint8
	Version     uint8
	EventCount  uint8
	OutOfRange  bool
}

// SleepOxygenEvent is one of the 240 fixed 0x4A event slots.
type SleepOxygenEvent struct {
	BelongTime time.Time
	Slot       uint8
	ODTime     uint32
	ODValue    int32
	ODDuration int32
	OutOfRange bool
}

type StressSample struct {
	At         time.Time
	Source     string
	Stress     int
	OutOfRange bool
}

type RespSample struct {
	At         time.Time
	BRMin      float64
	OutOfRange bool
}

type SpO2Sample struct {
	At         time.Time
	Source     string
	Mode       string
	Pct        int
	OutOfRange bool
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
	StartedAt         time.Time
	EndedAt           time.Time
	Kind              string
	SportType         int
	SportName         string
	Calories          *int
	AvgHR             *int
	MaxHR             *int
	MinHR             *int
	Steps             *int
	TrackID           *int64
	SportSubtype      *int
	ExerciseDurationS *int
	TotalDurationS    *int
	AerobicTE         *float64
	AnaerobicTE       *float64
	TrainingLoad      *int64
	VO2MaxRaw         *int64
	HasDetail         bool
}

// WorkoutHRSample is one per-second 0x06 reading for a workout track id.
type WorkoutHRSample struct {
	TrackID    int64
	At         time.Time
	BPM        int
	OutOfRange bool
}

// RecoveryHRBlock is one 0x46 block of bpm bytes after a workout, keyed by the
// workout track id. It has no per-sample time.
type RecoveryHRBlock struct {
	TrackID    time.Time
	Count      int
	BPM        []byte
	OutOfRange bool
}

// PAIScore is the served score of one IST day. Sources are the part keys that
// supplied the winning record, sorted.
type PAIScore struct {
	DayKey    time.Time
	SampledAt time.Time
	Score     int
	Sources   []string
}

// PAIRecord is one decoded PAI record. A field a version does not carry is
// nil. Index, Kind, Timezone, Gender, Age and ZoneLimits are stored as sent.
// OutOfRange marks a non-finite or out-of-range TotalPAI or an implausible time.
type PAIRecord struct {
	SampledAt   time.Time
	Version     int
	Timezone    uint32
	Activity    []float32
	ZonePAI     []float32
	ZoneMinutes []uint16
	DailyPAI    float32
	TotalPAI    float32
	RestingHR   uint16
	MaxHR       uint16
	Index       uint8
	Kind        uint8
	NextDay     []float32
	Gender      *uint8
	Age         *uint8
	ZoneLimits  []uint8
	Sources     []string
	OutOfRange  bool
}

type DailyHRSample struct {
	At             time.Time
	TZQuarterHours int16
	BPM            int16
	OutOfRange     bool
}

// WorkoutEffect is one 0x3B protobuf page. Named columns keep the first
// occurrence of the expected wire type; Fields keeps every field as JSON.
type WorkoutEffect struct {
	EffectTime      time.Time
	MaxHR           *int64
	RecoveryMin     *int64
	OptimalLoadMin  *int64
	OptimalLoadMax  *int64
	LastValidVO2Max *int64
	EndTime         *int64
	EPOC            *float64
	VO2Max          *float64
	AerobicTE       *float64
	AnaerobicTE     *float64
	WeeklyLoad      *float64
	MonthlyLoad     *float64
	Fields          []byte
	OutOfRange      bool
}

// StrapReadiness is one 0x0049 readiness record. The strap may revise a day's
// score, so the greater StrapUpdatedAt wins. A nil sub-score was unset.
type StrapReadiness struct {
	ScoredAt       time.Time
	StrapUpdatedAt uint32
	TZQuarterHours int8
	Status         uint8
	SleepHRVMs     uint8
	SleepRHRBpm    uint8
	InsightID      uint8
	AlgorithmMajor uint8
	AlgorithmMinor uint8
	Score          uint8
	Physical       *uint8
	Mental         *uint8
	HRVScore       *uint8
	SkinTempScore  *uint8
	RestingHRScore *uint8
	BreathingScore *uint8
	Tail           [22]byte
	OutOfRange     bool
}

// Observations are the canonical candidates decoded from one upload.
type Observations struct {
	HeartRate         []HeartRateSample
	Steps             []StepSample
	ActivityMinutes   []ActivityMinute
	ActivityDetail    []ActivityDetailMinute
	Temperature       []TemperatureSample
	HRV               []HRVSample
	SDNN              []SDNNSample
	SleepOxygenNights []SleepOxygenNight
	SleepOxygenEvents []SleepOxygenEvent
	Stress            []StressSample
	Resp              []RespSample
	SpO2              []SpO2Sample
	Sleep             []SleepRow
	Workouts          []ActivityRow
	WorkoutHRSamples  []WorkoutHRSample
	PAI               []PAIScore
	RecoveryHR        []RecoveryHRBlock
	DailyRestingHR    []DailyHRSample
	DailyMaxHR        []DailyHRSample
	WorkoutEffects    []WorkoutEffect
	StrapReadiness    []StrapReadiness

	PAIRecords []PAIRecord
}

type InstantInterval struct {
	From time.Time
	To   time.Time
}
