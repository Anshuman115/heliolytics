package parse

import (
	"encoding/binary"
	"math"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type workoutSummary struct {
	startedAt         *int64
	trackID           *int64
	durationSec       int64
	sportType         int
	sportSubtype      *int
	exerciseDurationS *int
	totalDurationS    *int
	calories          *int
	avgHR             *int
	maxHR             *int
	minHR             *int
	steps             *int
	aerobicTE         *float64
	anaerobicTE       *float64
	trainingLoad      *int64
	vo2MaxRaw         *int64
}

func decodeWorkoutSummary(blob []byte, offset int) (*workoutSummary, int, error) {
	fields, err := readFields(blob)
	if err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}
	var start uint64
	var startPresent bool
	if err := scanNestedFields(fields, 2, func(sub []protoField) {
		for _, field := range sub {
			if field.number == 1 && field.wire == protoWireVarint {
				start, startPresent = field.varint, true
			}
		}
	}); err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}

	var totalDuration, exerciseDuration uint64
	var totalPresent, exercisePresent bool
	if err := scanNestedFields(fields, 7, func(sub []protoField) {
		for _, field := range sub {
			if field.wire != protoWireVarint {
				continue
			}
			switch field.number {
			case 1:
				totalDuration, totalPresent = field.varint, true
			case 2:
				exerciseDuration, exercisePresent = field.varint, true
			}
		}
	}); err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}
	if startPresent && start > math.MaxInt64 {
		return nil, 0, nil
	}
	if !exercisePresent && !totalPresent {
		return nil, 0, nil
	}
	if (exercisePresent && exerciseDuration > math.MaxInt32) ||
		(totalPresent && totalDuration > math.MaxInt32) {
		return nil, 0, nil
	}
	durationSec := int64(totalDuration)
	if exercisePresent {
		durationSec = int64(exerciseDuration)
	}

	sport, subtype, err := workoutSport(fields)
	if err != nil {
		return nil, 0, newError(ErrCodeInvalidFraming, health.TypeWorkout, offset, "%v", err)
	}

	var caloriesValue, stepsValue uint64
	var caloriesPresent, stepsPresent bool
	if err := scanNestedFields(fields, 16, func(sub []protoField) {
		for _, field := range sub {
			if field.number == 1 && field.wire == protoWireVarint {
				caloriesValue, caloriesPresent = field.varint, true
			}
		}
	}); err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}
	if err := scanNestedFields(fields, 11, func(sub []protoField) {
		for _, field := range sub {
			if field.number == 4 && field.wire == protoWireVarint {
				stepsValue, stepsPresent = field.varint, true
			}
		}
	}); err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}

	var avgValue, maxValue, minValue uint64
	var avgPresent, maxPresent, minPresent bool
	if err := scanNestedFields(fields, 19, func(sub []protoField) {
		for _, field := range sub {
			if field.wire != protoWireVarint {
				continue
			}
			switch field.number {
			case 1:
				avgValue, avgPresent = field.varint, true
			case 2:
				maxValue, maxPresent = field.varint, true
			case 3:
				minValue, minPresent = field.varint, true
			}
		}
	}); err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}

	var aerobicBits, anaerobicBits uint32
	var aerobicPresent, anaerobicPresent bool
	var loadValue, vo2Value uint64
	var loadPresent, vo2Present bool
	if err := scanNestedFields(fields, 21, func(sub []protoField) {
		for _, field := range sub {
			switch field.number {
			case 4:
				if field.wire == protoWireFixed32 && len(field.fixed) == 4 {
					aerobicBits, aerobicPresent = binary.LittleEndian.Uint32(field.fixed), true
				}
			case 5:
				if field.wire == protoWireFixed32 && len(field.fixed) == 4 {
					anaerobicBits, anaerobicPresent = binary.LittleEndian.Uint32(field.fixed), true
				}
			case 6:
				if field.wire == protoWireVarint {
					loadValue, loadPresent = field.varint, true
				}
			case 7:
				if field.wire == protoWireVarint {
					vo2Value, vo2Present = field.varint, true
				}
			}
		}
	}); err != nil {
		return nil, 0, newError(ErrCodeMalformedProtobuf, health.TypeWorkout, offset, "%v", err)
	}

	dropped := 0
	calories, caloriesOut := statValue(caloriesValue, caloriesPresent, 0, health.MaxWorkoutCalories)
	if caloriesOut {
		dropped++
	}
	avgHR, avgOut := statValue(avgValue, avgPresent, health.MinBPM, health.MaxBPM)
	if avgOut {
		dropped++
	}
	maxHR, maxOut := statValue(maxValue, maxPresent, health.MinBPM, health.MaxBPM)
	if maxOut {
		dropped++
	}
	minHR, minOut := statValue(minValue, minPresent, health.MinBPM, health.MaxBPM)
	if minOut {
		dropped++
	}
	steps, stepsOut := statValue(stepsValue, stepsPresent, 0, health.MaxSteps)
	if stepsOut {
		dropped++
	}

	summary := &workoutSummary{
		durationSec:  durationSec,
		sportType:    sport,
		sportSubtype: subtype,
		calories:     calories,
		avgHR:        avgHR,
		maxHR:        maxHR,
		minHR:        minHR,
		steps:        steps,
	}
	if startPresent {
		value := int64(start)
		summary.startedAt = &value
		trackID := value
		summary.trackID = &trackID
	}
	if exercisePresent {
		value := int(exerciseDuration)
		summary.exerciseDurationS = &value
	}
	if totalPresent {
		value := int(totalDuration)
		summary.totalDurationS = &value
	}
	if aerobicPresent {
		value := float64(math.Float32frombits(aerobicBits))
		summary.aerobicTE = &value
	}
	if anaerobicPresent {
		value := float64(math.Float32frombits(anaerobicBits))
		summary.anaerobicTE = &value
	}
	if loadPresent && loadValue <= math.MaxInt64 {
		value := int64(loadValue)
		summary.trainingLoad = &value
	}
	if vo2Present {
		if value := int64(vo2Value); value > 0 {
			summary.vo2MaxRaw = &value
		}
	}
	return summary, dropped, nil
}

func scanNestedFields(fields []protoField, number int, visit func([]protoField)) error {
	for _, field := range fields {
		if field.number != number || field.wire != protoWireBytes {
			continue
		}
		sub, err := readFields(field.bytes)
		if err != nil {
			return err
		}
		visit(sub)
	}
	return nil
}

func statValue(value uint64, present bool, minimum, maximum int) (*int, bool) {
	if !present {
		return nil, false
	}
	if value < uint64(minimum) || value > uint64(maximum) {
		return nil, true
	}
	number := int(value)
	return &number, false
}
