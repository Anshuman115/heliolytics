package health

// Heart-rate reserve thresholds as fractions of max minus resting heart rate.
const (
	HRReserveModerate = 0.4
	HRReserveVigorous = 0.6
)

// HRReserveFraction is the heart-rate reserve fraction of hr between rest and max.
func HRReserveFraction(hr int, rest, max float64) float64 {
	return (float64(hr) - rest) / (max - rest)
}

// Intensity is the intensity level of one eligible minute.
type Intensity int

const (
	IntensityLight Intensity = iota
	IntensityModerate
	IntensityVigorous
)

// MinuteIntensity classifies one eligible minute. A valid heart-rate reserve
// (minute reading present, rest and max present, max above rest) wins over
// steps; otherwise steps decide.
func MinuteIntensity(hr *int, steps int, rest, max *float64) Intensity {
	if hr != nil && rest != nil && max != nil && *max > *rest {
		fraction := HRReserveFraction(*hr, *rest, *max)
		switch {
		case fraction >= HRReserveVigorous:
			return IntensityVigorous
		case fraction >= HRReserveModerate:
			return IntensityModerate
		default:
			return IntensityLight
		}
	}
	switch {
	case steps >= 130:
		return IntensityVigorous
	case steps >= 100:
		return IntensityModerate
	default:
		return IntensityLight
	}
}
