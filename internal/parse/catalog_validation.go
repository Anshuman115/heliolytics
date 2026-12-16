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

// frameSegment counts the complete records in one segment. A remainder that
// does not fill a record is a truncated record, which fails the whole type.
// No known type documents a padding byte, so none is exempt.
func frameSegment(code, unit string, end, size, stride int) (int, error) {
	if remainder := size % stride; remainder != 0 {
		return 0, newError(ErrCodeInvalidFraming, code, end-remainder,
			"%s ends with %d bytes that do not fill a %d-byte record", unit, remainder, stride)
	}
	return size / stride, nil
}

func minuteRecords(code string, raw []byte, entry *catalogEntry, stride int) ([]minuteRecord, error) {
	anchors, err := minuteAnchors(code, raw, entry, stride)
	if err != nil {
		return nil, err
	}
	out := make([]minuteRecord, 0, len(raw)/stride)
	for i, anchor := range anchors {
		end := len(raw)
		if i+1 < len(anchors) {
			end = anchors[i+1].off
		}
		complete, err := frameSegment(code, "segment", end, end-anchor.off, stride)
		if err != nil {
			return nil, err
		}
		for j := range complete {
			out = append(out, minuteRecord{
				at:  anchor.at.Add(time.Duration(j) * time.Minute),
				off: anchor.off + j*stride,
			})
		}
	}
	return out, nil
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
	for _, segment := range segments {
		anchor, err := validateMinuteAnchor(code, segment, stride)
		if err != nil {
			return nil, err
		}
		out = append(out, anchor)
	}
	return out, nil
}

func validateMinuteAnchor(code string, segment roundSegment, stride int) (roundAnchor, error) {
	offset := segment.ByteOffset
	if offset%stride != 0 {
		return roundAnchor{}, newError(ErrCodeInvalidFraming, code, offset,
			"round offset is not aligned to stride %d", stride)
	}
	at, err := minuteAnchorTime(code, segment, offset)
	if err != nil {
		return roundAnchor{}, err
	}
	return roundAnchor{off: offset, at: at}, nil
}

func minuteAnchorTime(code string, segment roundSegment, offset int) (time.Time, error) {
	if segment.HeaderTime == "" && segment.RoundStart != "" {
		sec, fraction, _ := parseRoundStart(segment.RoundStart) // validatePages accepted it
		if !anchorPlausible(sec) || sec%60 != 0 || fraction {
			return time.Time{}, newError(ErrCodeInvalidCatalog, code, offset,
				"minute anchor must be a whole minute in the accepted range")
		}
		return epochUTC(sec), nil
	}
	if segment.HeaderTime != "" {
		parsed, err := time.Parse(time.RFC3339, segment.HeaderTime)
		if err != nil {
			return time.Time{}, newError(ErrCodeInvalidCatalog, code, offset,
				"header time is not RFC3339")
		}
		at := parsed.UTC()
		if !anchorPlausible(at.Unix()) || at.Second() != 0 || at.Nanosecond() != 0 {
			return time.Time{}, newError(ErrCodeInvalidCatalog, code, offset,
				"minute anchor must be a whole minute in the accepted range")
		}
		return at, nil
	}
	return time.Time{}, newError(ErrCodeMissingAnchor, code, offset,
		"page has neither a round start nor a header time")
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

// pages returns the submitted payload split at the catalog byte offsets, which
// validatePages has checked. A type without page anchors is one page. Each
// version-prefixed page is decoded on its own, never as one concatenated blob.
func pages(raw []byte, entry *catalogEntry) [][]byte {
	if entry == nil || len(entry.RoundSegments) == 0 {
		return [][]byte{raw}
	}
	out := make([][]byte, len(entry.RoundSegments))
	for i, segment := range entry.RoundSegments {
		end := len(raw)
		if i+1 < len(entry.RoundSegments) {
			end = entry.RoundSegments[i+1].ByteOffset
		}
		out[i] = raw[segment.ByteOffset:end]
	}
	return out
}

func headeredRecords(code string, pageSlices [][]byte, entry *catalogEntry, stride int) ([]headeredRecord, error) {
	var out []headeredRecord
	start := 0
	for i, page := range pageSlices {
		end := start + len(page)
		if page[0] != headeredRoundVersion {
			return nil, newError(ErrCodeUnsupportedVersion, code, start, "round version is not 2")
		}
		complete, err := frameSegment(code, "round", end, len(page)-1, stride)
		if err != nil {
			return nil, err
		}
		var limit *time.Time
		if entry != nil && i+1 < len(pageSlices) && i+1 < len(entry.RoundSegments) {
			if sec, _, ok := parseRoundStart(entry.RoundSegments[i+1].RoundStart); ok && anchorPlausible(sec) {
				bound := epochUTC(sec)
				limit = &bound
			}
		}
		for j := range complete {
			out = append(out, headeredRecord{off: start + 1 + j*stride, nextRound: limit})
		}
		start = end
	}
	return out, nil
}

func fixedRecords(code string, raw []byte, stride int) ([]int, error) {
	complete, err := frameSegment(code, "payload", len(raw), len(raw), stride)
	if err != nil {
		return nil, err
	}
	out := make([]int, complete)
	for i := range out {
		out[i] = i * stride
	}
	return out, nil
}
