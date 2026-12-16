package parse

import (
	"encoding/binary"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	errCodeDeviceInfoMalformed = "device_info_malformed"
	// authInfoTailUnparsed reports a tail kept raw because the channel feature
	// bit is not established.
	authInfoTailUnparsed = "auth_info_tail_unparsed"
)

type featureState int

const (
	featureUnknown featureState = iota
	featureSet
	featureClear
)

// parseDeviceInfo decodes auth_info and connection_size probe entries. The
// auth tail is read only when the same part's feature_blob entries agree on
// channel feature bit 0.
func parseDeviceInfo(entries []probeEntry) ([]health.StrapAuthInfo, []health.StrapConnectionSize, []Warning, error) {
	var auth []health.StrapAuthInfo
	var sizes []health.StrapConnectionSize
	var warnings []Warning
	feature := channelFeatureBit(entries)
	for i, entry := range entries {
		raw := entry.Bytes
		if len(raw) == 0 {
			continue
		}
		malformed := func() error {
			err := newError(errCodeDeviceInfoMalformed, health.TypeProbe, entry.offset,
				"probe entry %d is a truncated %s reply", i, entry.Kind)
			err.entryIndex = new(i)
			return err
		}
		switch entry.Kind {
		case "auth_info":
			if raw[0] != 0x10 || len(raw) > 1 && raw[1] != 0x00 {
				continue
			}
			if len(raw) < 3 {
				return nil, nil, nil, malformed()
			}
			row := health.StrapAuthInfo{EntryIndex: i, ReceivedAt: entry.ReceivedAt, Status: int(raw[2]), Raw: raw}
			if raw[2] != 0x01 {
				auth = append(auth, row)
				continue
			}
			if len(raw) < 8 {
				return nil, nil, nil, malformed()
			}
			row.Version = new(int(raw[3]))
			row.APILevel = new(int(binary.LittleEndian.Uint16(raw[4:6])))
			row.AllowLocalBinding = new(int(raw[6]))
			row.SupportsPrepareBind = new(int(raw[7]))
			switch feature {
			case featureSet, featureClear:
				if err := decodeAuthTail(&row, raw[8:], feature == featureSet); err != nil {
					return nil, nil, nil, malformed()
				}
			default:
				warnings = append(warnings, Warning{Code: authInfoTailUnparsed, ByteOffset: entry.offset})
			}
			auth = append(auth, row)
		case "connection_size":
			if raw[0] != 0x02 {
				continue
			}
			if len(raw) < 3 {
				return nil, nil, nil, malformed()
			}
			sizes = append(sizes, health.StrapConnectionSize{
				EntryIndex: i, ReceivedAt: entry.ReceivedAt,
				N: int(binary.LittleEndian.Uint16(raw[1:3])), Raw: raw,
			})
		}
	}
	return auth, sizes, warnings, nil
}

// decodeAuthTail fills the layout fields. With ids it reads count, ids,
// device-ready and up to two optionals; without ids it reads device-ready and
// the optionals. A missing required byte is an error; a longer suffix is kept
// only in raw.
func decodeAuthTail(row *health.StrapAuthInfo, tail []byte, ids bool) error {
	if ids {
		if len(tail) < 1 {
			return errShortTail
		}
		count := int(tail[0])
		tail = tail[1:]
		if len(tail) < count {
			return errShortTail
		}
		row.BoundAppIDs = make([]int, count)
		for j, id := range tail[:count] {
			row.BoundAppIDs[j] = int(id)
		}
		tail = tail[count:]
	}
	if len(tail) < 1 {
		return errShortTail
	}
	row.SupportsDeviceReady = new(int(tail[0]))
	tail = tail[1:]
	if len(tail) >= 1 {
		row.NewBindingProcedure = new(int(tail[0]))
	}
	if len(tail) >= 2 {
		row.UnbindToSystemCleanPage = new(int(tail[1]))
	}
	return nil
}

var errShortTail = newError(errCodeDeviceInfoMalformed, health.TypeProbe, 0, "auth_info tail is truncated")

// channelFeatureBit reads bit 0 of group 1's first byte from every usable
// feature_blob entry. No entry, an omitted group 1, or disagreement leaves the
// bit unestablished.
func channelFeatureBit(entries []probeEntry) featureState {
	state := featureUnknown
	for _, entry := range entries {
		if entry.Kind != "feature_blob" {
			continue
		}
		bit, ok := featureBit(entry.Bytes)
		if !ok {
			continue
		}
		next := featureClear
		if bit {
			next = featureSet
		}
		if state != featureUnknown && state != next {
			return featureUnknown
		}
		state = next
	}
	return state
}

// featureBit parses a full 0x0028 reply (02) or push (03): marker, version,
// group mask, then a length byte and bytes for each present group 1-5.
func featureBit(raw []byte) (bool, bool) {
	if len(raw) < 4 || (raw[0] != 0x02 && raw[0] != 0x03) {
		return false, false
	}
	mask := raw[2]
	rest := raw[3:]
	for group := 1; group <= 5; group++ {
		if mask&(1<<uint(group-1)) == 0 {
			continue
		}
		if len(rest) < 1 {
			return false, false
		}
		length := int(rest[0])
		rest = rest[1:]
		if len(rest) < length {
			return false, false
		}
		if group == 1 {
			if length == 0 {
				return false, false
			}
			return rest[0]&1 != 0, true
		}
		rest = rest[length:]
	}
	return false, false
}
