package store

import (
	"slices"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func isMeasuredType(code string) bool { return slices.Contains(health.MeasuredTypes, code) }
