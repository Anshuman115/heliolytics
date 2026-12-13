package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const errCodeBatteryEntryMalformed = "battery_entry_malformed"

// batteryFieldSizes are the optional fields after flags and level, in flag
// bit order: charge state, last-full-charge time, last-charge time,
// last-charge level, battery life and charge time.
var batteryFieldSizes = [...]int{1, 8, 8, 1, 4, 2}

// parseBattery decodes the battery and battery_version probe entries. An
// unrecognized marker or layout stays raw-only; a recognized reply too short
// for its known fields rejects the probe type atomically.
func parseBattery(entries []probeEntry) ([]health.BatteryReading, []health.BatteryModuleInfo, error) {
	var readings []health.BatteryReading
	var modules []health.BatteryModuleInfo
	for i, entry := range entries {
		raw := entry.Bytes
		if len(raw) == 0 {
			continue
		}
		malformed := func() error {
			err := newError(errCodeBatteryEntryMalformed, health.TypeProbe, entry.offset,
				"probe entry %d is a truncated %s reply", i, entry.Kind)
			err.entryIndex = new(i)
			return err
		}
		switch entry.Kind {
		case "battery":
			if raw[0] != 4 && raw[0] != 5 {
				continue
			}
			if len(raw) < 3 {
				return nil, nil, malformed()
			}
			flags := raw[1]
			if flags&0xc0 != 0 {
				continue
			}
			var fields [len(batteryFieldSizes)][]byte
			rest := raw[3:]
			for bit, size := range batteryFieldSizes {
				if flags&(1<<bit) == 0 {
					continue
				}
				if len(rest) < size {
					return nil, nil, malformed()
				}
				fields[bit], rest = rest[:size], rest[size:]
			}
			if len(rest) != 0 {
				continue
			}
			row := health.BatteryReading{
				EntryIndex: i, ReceivedAt: entry.ReceivedAt, Source: "reply", Flags: int(flags),
				Level: int(raw[2]), Raw: raw,
				LastFullChargeAt: batteryTime(fields[1]), LastChargeAt: batteryTime(fields[2]),
			}
			if raw[0] == 5 {
				row.Source = "push"
			}
			if fields[0] != nil {
				row.ChargeState = new(int(fields[0][0]))
			}
			if fields[3] != nil {
				row.LastChargeLevel = new(int(fields[3][0]))
			}
			if fields[4] != nil {
				row.BatteryLifeMin = new(int64(binary.LittleEndian.Uint32(fields[4])))
			}
			if fields[5] != nil {
				row.ChargeTimeMin = new(int(binary.LittleEndian.Uint16(fields[5])))
			}
			row.OutOfRange = row.Level > 100 || row.ChargeState != nil && *row.ChargeState > 2
			readings = append(readings, row)
		case "battery_version":
			if raw[0] != 2 {
				continue
			}
			if len(raw) < 2 {
				return nil, nil, malformed()
			}
			if len(raw) > 4 {
				continue
			}
			row := health.BatteryModuleInfo{EntryIndex: i, ReceivedAt: entry.ReceivedAt, Version: int(raw[1]), Raw: raw}
			if len(raw) >= 3 {
				if raw[2] > 1 {
					continue
				}
				row.TrickleCharge = new(raw[2] == 1)
			}
			if len(raw) == 4 {
				if raw[3] > 1 {
					continue
				}
				row.SolarCharge = new(raw[3] == 1)
			}
			modules = append(modules, row)
		}
	}
	return readings, modules, nil
}

// batteryTime reads a local wall-clock time: 8 bytes of year u16, month, day,
// hour, minute, second and tz i8 in quarter-hours. Epoch zero means unset.
func batteryTime(raw []byte) *time.Time {
	if raw == nil {
		return nil
	}
	year := int(binary.LittleEndian.Uint16(raw))
	month := time.Month(raw[2])
	if year < 1 || year > 9999 || month < 1 || month > 12 || raw[3] < 1 || raw[3] > 31 ||
		raw[4] > 23 || raw[5] > 59 || raw[6] > 59 {
		return nil
	}
	wall := time.Date(year, month, int(raw[3]), int(raw[4]), int(raw[5]), int(raw[6]), 0, time.UTC)
	if wall.Month() != month || wall.Day() != int(raw[3]) {
		return nil
	}
	at := wall.Add(-time.Duration(int8(raw[7])) * 15 * time.Minute)
	if at.Unix() == 0 || at.Year() < 1 || at.Year() > 9999 {
		return nil
	}
	return &at
}
