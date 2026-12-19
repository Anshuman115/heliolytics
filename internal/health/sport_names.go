package health

import "fmt"

// SportName is the display name for a strap workout sport id (0x05 field 3).
// Id 0 is a workout without a sport, and an id outside the list is "Activity <id>".
func SportName(id int) string {
	if name, ok := sportNames[id]; ok {
		return name
	}
	if id == 0 {
		return "Workout"
	}
	return fmt.Sprintf("Activity %d", id)
}

var sportNames = map[int]string{
	1:   "Outdoor run",
	2:   "Treadmill",
	3:   "Walk",
	4:   "Outdoor cycling",
	5:   "Free training",
	6:   "Pool swim",
	7:   "Open water swim",
	8:   "Indoor cycling",
	9:   "Elliptical",
	10:  "Climbing",
	11:  "Trail run",
	12:  "Skiing",
	15:  "Hike",
	16:  "Free training",
	17:  "Tennis",
	18:  "Football",
	21:  "Jump rope",
	23:  "Rowing",
	24:  "Indoor fitness",
	40:  "Indoor walk",
	49:  "HIIT",
	50:  "Core training",
	51:  "Mixed aerobic",
	52:  "Strength training",
	53:  "Stretching",
	55:  "Flexibility",
	57:  "Step training",
	58:  "Stair stepper",
	60:  "Yoga",
	61:  "Pilates",
	70:  "Rock climbing",
	76:  "Dance",
	83:  "Golf",
	85:  "Basketball",
	88:  "Volleyball",
	89:  "Table tennis",
	92:  "Badminton",
	97:  "Boxing",
	108: "Stair climbing",
	109: "Aerobics",
	130: "Cross-training",
	143: "Spinning",
	191: "Football (soccer without GPS)",
	204: "Pickleball",
	205: "Padel",
	215: "Dog walking",
	216: "Padel (Padel Pro)",
	222: "HYROX training",
	223: "Activity",
	224: "Mountain hike",
	225: "Rucking",
	226: "Hybrid training",
	227: "Pickleball (swing variant)",
}
