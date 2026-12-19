package health

import (
	"slices"
	"testing"
)

func TestMeasuredTypesAreTheCoverageContract(t *testing.T) {
	want := []string{
		"0x01", "0x05", "0x06", "0x0D", "0x13",
		"0x25", "0x2E", "0x38", "0x46", "0x48", "0x49",
	}
	if !slices.Equal(MeasuredTypes, want) {
		t.Fatalf("MeasuredTypes = %v, want %v", MeasuredTypes, want)
	}
	for _, code := range MeasuredTypes {
		if !slices.Contains(ParsedTypes, code) {
			t.Fatalf("measured type %s has no parser", code)
		}
	}
	for _, code := range []string{TypeSDNN, TypeDailyRestingHR, TypeDailyMaxHR, TypeBreathing, TypeActivityDetail, TypeWorkoutEffect} {
		if !slices.Contains(ParsedTypes, code) || slices.Contains(MeasuredTypes, code) {
			t.Fatalf("cursor-only type %s has wrong parser or coverage membership", code)
		}
	}
}

func TestKnownRawKeysAreTheRawOnlyContract(t *testing.T) {
	want := []string{
		"0x07", "0x08", "0x0B", "0x11", "0x1E", "0x2C", "0x30",
		"0x39", "0x3F", "0x40", "0x42",
		"0x27",
		"ch0049_08", "ch0049_0c", "ch0049_06",
	}
	if !slices.Equal(KnownRawKeys, want) {
		t.Fatalf("KnownRawKeys = %v, want %v", KnownRawKeys, want)
	}
	for _, code := range KnownRawKeys {
		if !PartKeyPattern.MatchString(code) {
			t.Fatalf("known raw key %q does not match the part grammar", code)
		}
		if slices.Contains(ParsedTypes, code) {
			t.Fatalf("known raw key %q also has a parser", code)
		}
	}
}

func TestPartKeyPattern(t *testing.T) {
	accepted := []string{
		"0x00", "0x07", "0x4C", "0x5A",
		"ch0049_08", "ch0049_0c", "ch0022_0c", "probe",
	}
	for _, key := range accepted {
		if !PartKeyPattern.MatchString(key) {
			t.Fatalf("PartKeyPattern rejected %q", key)
		}
	}
	rejected := []string{
		"", "0x5", "0x005", "0x5a", "0X5A", "0xGG",
		"ch0049_8", "ch0049_08_raw", "ch0049_08.bin", "probe_raw.bin", "foo",
	}
	for _, key := range rejected {
		if PartKeyPattern.MatchString(key) {
			t.Fatalf("PartKeyPattern accepted %q", key)
		}
	}
}
