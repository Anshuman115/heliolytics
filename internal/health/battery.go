package health

import "time"

type BatteryReading struct {
	EntryIndex       int
	ReceivedAt       time.Time
	Level            int
	ChargeState      *int
	LastFullChargeAt *time.Time
	BatteryLifeMin   *int64
	ChargeTimeMin    *int
	OutOfRange       bool
}
