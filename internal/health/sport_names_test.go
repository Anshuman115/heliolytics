package health

import "testing"

func TestSportNameList(t *testing.T) {
	listed := []struct {
		id   int
		name string
	}{
		{1, "Outdoor run"}, {2, "Treadmill"}, {3, "Walk"}, {4, "Outdoor cycling"},
		{5, "Free training"}, {6, "Pool swim"}, {7, "Open water swim"},
		{8, "Indoor cycling"}, {9, "Elliptical"}, {10, "Climbing"}, {11, "Trail run"},
		{12, "Skiing"}, {15, "Hike"}, {16, "Free training"}, {17, "Tennis"},
		{18, "Football"}, {21, "Jump rope"}, {23, "Rowing"}, {24, "Indoor fitness"},
		{40, "Indoor walk"}, {49, "HIIT"}, {50, "Core training"},
		{51, "Mixed aerobic"}, {52, "Strength training"}, {53, "Stretching"},
		{55, "Flexibility"}, {57, "Step training"}, {58, "Stair stepper"},
		{60, "Yoga"}, {61, "Pilates"}, {70, "Rock climbing"}, {76, "Dance"},
		{83, "Golf"}, {85, "Basketball"}, {88, "Volleyball"}, {89, "Table tennis"},
		{92, "Badminton"}, {97, "Boxing"}, {108, "Stair climbing"}, {109, "Aerobics"},
		{130, "Cross-training"}, {143, "Spinning"},
		{191, "Football (soccer without GPS)"}, {204, "Pickleball"}, {205, "Padel"},
		{215, "Dog walking"}, {216, "Padel (Padel Pro)"}, {222, "HYROX training"},
		{223, "Activity"}, {224, "Mountain hike"}, {225, "Rucking"},
		{226, "Hybrid training"}, {227, "Pickleball (swing variant)"},
	}
	for _, tc := range listed {
		if got := SportName(tc.id); got != tc.name {
			t.Errorf("SportName(%d) = %q, want %q", tc.id, got, tc.name)
		}
	}

	unlisted := []struct {
		id   int
		name string
	}{
		{0, "Workout"},
		{19, "Activity 19"},
		{20, "Activity 20"},
		{9999, "Activity 9999"},
	}
	for _, tc := range unlisted {
		if got := SportName(tc.id); got != tc.name {
			t.Errorf("SportName(%d) = %q, want %q", tc.id, got, tc.name)
		}
	}
}
