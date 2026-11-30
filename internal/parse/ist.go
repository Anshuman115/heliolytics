package parse

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func parseRoundStart(raw string) (sec int64, fraction bool, ok bool) {
	if len(raw) < 19 {
		return 0, false, false
	}
	if len(raw) > 19 {
		if raw[19] != '.' || len(raw) == 20 || len(raw) > 29 {
			return 0, false, false
		}
		for i := 20; i < len(raw); i++ {
			if raw[i] < '0' || raw[i] > '9' {
				return 0, false, false
			}
			if raw[i] != '0' {
				fraction = true
			}
		}
	}
	parsed, err := time.ParseInLocation("2006-01-02T15:04:05", raw[:19], health.IST)
	if err != nil {
		return 0, false, false
	}
	return parsed.Unix(), fraction, true
}
