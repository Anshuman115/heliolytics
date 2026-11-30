package parse

import "time"

const headeredRoundVersion = 0x02

type roundAnchor struct {
	off int
	at  time.Time
}

type minuteRecord struct {
	at  time.Time
	off int
}

type headeredRecord struct {
	off       int
	nextRound *time.Time
}

type framing struct {
	interior string
	empty    string
}

var (
	minuteFraming   = framing{"interior segment ends with %d trailing bytes", "payload holds no complete %d-byte record"}
	headeredFraming = framing{"interior round ends with %d trailing bytes", "round holds no complete %d-byte record"}
)

// frameSegment counts the complete records in one segment and its trailing
// remainder. Only the last segment may end in a partial record.
func frameSegment(code string, f framing, start, end, size, stride int, interior, haveRecords bool) (complete, trailing int, err error) {
	complete = size / stride
	remainder := size % stride
	if remainder == 0 {
		return complete, 0, nil
	}
	if interior {
		return 0, 0, newError(ErrCodeInvalidFraming, code, end-remainder, f.interior, remainder)
	}
	if !haveRecords {
		return 0, 0, newError(ErrCodeInvalidFraming, code, start, f.empty, stride)
	}
	return complete, remainder, nil
}

func minuteRecords(code string, raw []byte, entry *catalogEntry, stride int) ([]minuteRecord, int, error) {
	anchors, err := minuteAnchors(code, raw, entry, stride)
	if err != nil {
		return nil, 0, err
	}
	var out []minuteRecord
	trailing := 0
	for i, anchor := range anchors {
		end := len(raw)
		if i+1 < len(anchors) {
			end = anchors[i+1].off
		}
		complete, remainder, err := frameSegment(code, minuteFraming, anchor.off, end, end-anchor.off, stride,
			i+1 < len(anchors), len(out) > 0)
		if err != nil {
			return nil, 0, err
		}
		if remainder != 0 {
			trailing = remainder
		}
		for j := range complete {
			out = append(out, minuteRecord{
				at:  anchor.at.Add(time.Duration(j) * time.Minute),
				off: anchor.off + j*stride,
			})
		}
	}
	return out, trailing, nil
}

func minuteAnchors(code string, raw []byte, entry *catalogEntry, stride int) ([]roundAnchor, error) {
	if entry == nil {
		return nil, newError(ErrCodeMissingAnchor, code, 0, "no catalog entry provides a round anchor")
	}
	segments := entry.RoundSegments
	if len(segments) == 0 {
		if entry.RoundStart == "" {
			return nil, newError(ErrCodeMissingAnchor, code, 0, "catalog entry has no round anchor")
		}
		segments = []roundSegment{{RoundStart: entry.RoundStart}}
	}
	out := make([]roundAnchor, 0, len(segments))
	previous := -1
	for i, segment := range segments {
		anchor, err := validateMinuteAnchor(code, segment.ByteOffset, segment.RoundStart, len(raw), stride)
		if err != nil {
			return nil, err
		}
		if err := checkSegmentOrder(code, i, segment.ByteOffset, previous); err != nil {
			return nil, err
		}
		out = append(out, anchor)
		previous = segment.ByteOffset
	}
	return out, nil
}

func validateMinuteAnchor(code string, offset int, roundStart string, size, stride int) (roundAnchor, error) {
	if err := checkSegmentOffset(code, offset, size); err != nil {
		return roundAnchor{}, err
	}
	if offset%stride != 0 {
		return roundAnchor{}, newError(ErrCodeInvalidFraming, code, offset,
			"round offset is not aligned to stride %d", stride)
	}
	sec, fraction, ok := parseRoundStart(roundStart)
	if !ok {
		return roundAnchor{}, newError(ErrCodeInvalidCatalog, code, offset,
			"round start is not an offsetless IST wall clock")
	}
	if !anchorPlausible(sec) || sec%60 != 0 || fraction {
		return roundAnchor{}, newError(ErrCodeInvalidCatalog, code, offset,
			"minute anchor must be a whole minute in the accepted range")
	}
	return roundAnchor{off: offset, at: epochUTC(sec)}, nil
}

// checkSegmentOffset rejects an offset the payload cannot satisfy. That is a
// framing conflict, not a catalog syntax error.
func checkSegmentOffset(code string, offset, size int) error {
	if offset < 0 {
		return newError(ErrCodeInvalidCatalog, code, offset, "round offset is negative")
	}
	if offset >= size {
		return newError(ErrCodeInvalidFraming, code, offset,
			"round offset is outside the %d-byte payload", size)
	}
	return nil
}

func checkSegmentOrder(code string, index, offset, previous int) error {
	if index == 0 && offset != 0 {
		return newError(ErrCodeInvalidCatalog, code, offset, "first round offset must be 0")
	}
	if index > 0 && offset <= previous {
		return newError(ErrCodeInvalidCatalog, code, offset,
			"round offset is not strictly after %d", previous)
	}
	return nil
}

func payloadSegments(code string, raw []byte, entry *catalogEntry) ([]int, error) {
	if entry == nil || len(entry.RoundSegments) == 0 {
		return []int{0}, nil
	}
	out := make([]int, 0, len(entry.RoundSegments))
	previous := -1
	for i, segment := range entry.RoundSegments {
		if err := checkSegmentOffset(code, segment.ByteOffset, len(raw)); err != nil {
			return nil, err
		}
		if err := checkSegmentOrder(code, i, segment.ByteOffset, previous); err != nil {
			return nil, err
		}
		out = append(out, segment.ByteOffset)
		previous = segment.ByteOffset
	}
	return out, nil
}

func headeredRecords(code string, raw []byte, entry *catalogEntry, stride int) ([]headeredRecord, int, error) {
	starts, err := payloadSegments(code, raw, entry)
	if err != nil {
		return nil, 0, err
	}
	var out []headeredRecord
	trailing := 0
	for i, start := range starts {
		end := len(raw)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if raw[start] != headeredRoundVersion {
			return nil, 0, newError(ErrCodeUnsupportedVersion, code, start,
				"round version is not 2")
		}
		complete, remainder, err := frameSegment(code, headeredFraming, start, end, end-start-1, stride,
			i+1 < len(starts), len(out) > 0)
		if err != nil {
			return nil, 0, err
		}
		if remainder != 0 {
			trailing = remainder
		}
		var limit *time.Time
		if entry != nil && i+1 < len(starts) && i+1 < len(entry.RoundSegments) {
			if sec, _, ok := parseRoundStart(entry.RoundSegments[i+1].RoundStart); ok && anchorPlausible(sec) {
				bound := epochUTC(sec)
				limit = &bound
			}
		}
		for j := range complete {
			out = append(out, headeredRecord{off: start + 1 + j*stride, nextRound: limit})
		}
	}
	return out, trailing, nil
}

func fixedRecords(code string, raw []byte, stride int) ([]int, int, error) {
	complete := len(raw) / stride
	remainder := len(raw) % stride
	if remainder != 0 && complete == 0 {
		return nil, 0, newError(ErrCodeInvalidFraming, code, 0,
			"payload holds no complete %d-byte record", stride)
	}
	out := make([]int, complete)
	for i := range out {
		out[i] = i * stride
	}
	return out, remainder, nil
}

func timezoneError(code string, offset int, value byte) error {
	return newError(ErrCodeUnsupportedTimezone, code, offset,
		"timezone byte %d is not the IST value 22", value)
}
