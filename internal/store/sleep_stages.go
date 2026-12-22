package store

import (
	"encoding/json"
	"fmt"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func encodeSleepStages(st []health.SleepStagePoint) ([]byte, error) {
	if st == nil {
		st = []health.SleepStagePoint{}
	}
	return json.Marshal(st)
}

func decodeSleepStages(raw []byte) ([]health.SleepStagePoint, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("sleep session stages missing")
	}
	var out []health.SleepStagePoint
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("sleep session stages invalid: %w", err)
	}
	return out, nil
}
