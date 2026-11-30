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
		if !slices.Contains(UploadTypes, code) {
			t.Fatalf("measured type %s is not an accepted upload type", code)
		}
	}
}
