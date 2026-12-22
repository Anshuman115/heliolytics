package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type detailPage struct {
	off     int
	raw     []byte
	trackID *int64
}

type detailSample struct {
	at  time.Time
	bpm int
}

// detailPages splits a 0x06 payload at its catalog page offsets. A type
// without segments is one page with no link id.
func detailPages(raw []byte, entry *catalogEntry) []detailPage {
	if entry == nil || len(entry.RoundSegments) == 0 {
		return []detailPage{{raw: raw}}
	}
	out := make([]detailPage, len(entry.RoundSegments))
	for i, segment := range entry.RoundSegments {
		end := len(raw)
		if i+1 < len(entry.RoundSegments) {
			end = entry.RoundSegments[i+1].ByteOffset
		}
		var trackID *int64
		if segment.WorkoutTrackID != nil {
			value := int64(*segment.WorkoutTrackID)
			trackID = &value
		}
		out[i] = detailPage{off: segment.ByteOffset, raw: raw[segment.ByteOffset:end], trackID: trackID}
	}
	return out
}

// readDetailPage reads one TLV page. Tag 1 anchors a millisecond base and tag
// 8 carries a millisecond offset and bpm. The base resets on every page.
func readDetailPage(page detailPage) ([]detailSample, int, error) {
	minimum := [32]byte{1: 12, 4: 4, 5: 8, 8: 3, 9: 3}
	var out []detailSample
	var baseMillis uint64
	haveBase := false
	ignored := 0
	for pos := 0; pos < len(page.raw); {
		start := pos + page.off
		tag := page.raw[pos] & 31
		pos++
		if tag == 31 {
			for pos < len(page.raw) && page.raw[pos]&128 != 0 {
				pos++
			}
			pos++
		}
		if pos >= len(page.raw) {
			return nil, 0, newError(ErrCodeInvalidFraming, health.TypeWorkoutDetail, start, "missing detail length")
		}
		size := int(page.raw[pos])
		pos++
		if size >= 128 {
			n := size & 127
			if n == 0 || n > 3 || n > len(page.raw)-pos {
				return nil, 0, newError(ErrCodeInvalidFraming, health.TypeWorkoutDetail, start, "invalid detail length")
			}
			size = 0
			for range n {
				size = size<<8 | int(page.raw[pos])
				pos++
			}
		}
		if size < int(minimum[tag]) || size > len(page.raw)-pos {
			return nil, 0, newError(ErrCodeInvalidFraming, health.TypeWorkoutDetail, start, "invalid detail node size")
		}
		value := page.raw[pos : pos+size]
		switch tag {
		case 1:
			baseMillis = binary.LittleEndian.Uint64(value[4:])
			haveBase = true
		case 8:
			if !haveBase {
				ignored++
				break
			}
			offset := uint64(binary.LittleEndian.Uint16(value[0:2]))
			total := baseMillis + offset
			if total < baseMillis {
				ignored++
				break
			}
			out = append(out, detailSample{
				at:  time.Unix(int64(total/1000), 0).UTC(),
				bpm: int(value[2]),
			})
		}
		pos += size
	}
	return out, ignored, nil
}
