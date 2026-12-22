package store

import (
	"encoding/json"
	"regexp"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

var macPattern = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2}){5}$`)

// Validate applies the session envelope domain rules shared by the API
// boundary and persistence.
func (m SessionMeta) Validate() error {
	if len(m.ID) == 0 || len(m.ID) > 64 {
		return invalidRow("sync_sessions", "session_id must be 1 to 64 characters")
	}
	for i := range m.ID {
		if m.ID[i] < 0x20 || m.ID[i] > 0x7e {
			return invalidRow("sync_sessions", "session_id must be printable ASCII")
		}
	}
	if !macPattern.MatchString(m.DeviceMAC) {
		return invalidRow("sync_sessions", "device_mac invalid")
	}
	if m.StartedAt.IsZero() {
		return invalidRow("sync_sessions", "started_at required")
	}
	if m.EndedAt.IsZero() {
		return invalidRow("sync_sessions", "ended_at required")
	}
	if m.EndedAt.Before(m.StartedAt) {
		return invalidRow("sync_sessions", "ended_at before started_at")
	}
	if m.BatteryPct != nil && (*m.BatteryPct < 0 || *m.BatteryPct > 100) {
		return invalidRow("sync_sessions", "battery_pct out of range")
	}
	return nil
}

func validateTypeCode(code string) error {
	if !health.PartKeyPattern.MatchString(code) {
		return invalidRow("raw_blobs", "type_code %q invalid", code)
	}
	return nil
}

func validateSessionRef(sessionID, table string) error {
	if sessionID == "" {
		return invalidRow(table, "session_id required")
	}
	return nil
}

func validateObservedAt(observedAt time.Time, table string) error {
	if observedAt.IsZero() {
		return invalidRow(table, "observed_at required")
	}
	return nil
}

func validateInstant(at time.Time, table, field string) error {
	if at.IsZero() {
		return invalidRow(table, "%s required", field)
	}
	return nil
}

// validateInterval requires two set instants with end after start.
func validateInterval(start, end time.Time, table string) error {
	if err := validateInstant(start, table, "started_at"); err != nil {
		return err
	}
	if err := validateInstant(end, table, "ended_at"); err != nil {
		return err
	}
	if !end.After(start) {
		return invalidRow(table, "ended_at must be after started_at")
	}
	return nil
}

func canonicalJSON(raw []byte) ([]byte, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
