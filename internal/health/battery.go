package health

import "time"

type BatteryReading struct {
	EntryIndex       int
	ReceivedAt       time.Time
	Source           string
	Flags            int
	Level            int
	ChargeState      *int
	LastFullChargeAt *time.Time
	LastChargeAt     *time.Time
	LastChargeLevel  *int
	BatteryLifeMin   *int64
	ChargeTimeMin    *int
	Raw              []byte
	OutOfRange       bool
}

type BatteryModuleInfo struct {
	EntryIndex    int
	ReceivedAt    time.Time
	Version       int
	TrickleCharge *bool
	SolarCharge   *bool
	Raw           []byte
}
