package health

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
		fraction := (float64(*hr) - *rest) / (*max - *rest)
		switch {
		case fraction >= 0.6:
			return IntensityVigorous
		case fraction >= 0.4:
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
