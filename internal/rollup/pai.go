package rollup

import "github.com/Anshuman115/heliolytics/internal/health"

func paiScore(rows []health.PAIScore) *int {
	if len(rows) == 0 {
		return nil
	}
	return new(rows[0].Score)
}
