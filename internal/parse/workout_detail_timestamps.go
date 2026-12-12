package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type detailBlock struct {
	off int
	at  time.Time
}

func workoutDetailPages(raw []byte, entry *catalogEntry) ([]detailBlock, error) {
	parts, err := pages(health.TypeWorkoutDetail, raw, entry)
	if err != nil {
		return nil, err
	}
	var blocks []detailBlock
	offset := 0
	for _, part := range parts {
		blocks, err = readDetailPage(part, offset, blocks)
		if err != nil {
			return nil, err
		}
		offset += len(part)
	}
	return blocks, nil
}

func readDetailPage(raw []byte, offset int, out []detailBlock) ([]detailBlock, error) {
	minimum := [32]byte{1: 12, 4: 4, 5: 8, 8: 3, 9: 3}
	for pos := 0; pos < len(raw); {
		start := pos + offset
		tag := raw[pos] & 31
		pos++
		if tag == 31 {
			for pos < len(raw) && raw[pos]&128 != 0 {
				pos++
			}
			pos++
		}
		if pos >= len(raw) {
			return nil, newError(ErrCodeInvalidFraming, health.TypeWorkoutDetail, start, "missing detail length")
		}
		size := int(raw[pos])
		pos++
		if size >= 128 {
			n := size & 127
			if n == 0 || n > 3 || n > len(raw)-pos {
				return nil, newError(ErrCodeInvalidFraming, health.TypeWorkoutDetail, start, "invalid detail length")
			}
			size = 0
			for range n {
				size = size<<8 | int(raw[pos])
				pos++
			}
		}
		if size < int(minimum[tag]) || size > len(raw)-pos {
			return nil, newError(ErrCodeInvalidFraming, health.TypeWorkoutDetail, start, "invalid detail node size")
		}
		if tag == 1 {
			millis := binary.LittleEndian.Uint64(raw[pos+4:])
			if millis <= uint64(maxAnchorSec)*1000 {
				out = append(out, detailBlock{off: start, at: time.UnixMilli(int64(millis)).UTC()})
			}
		}
		pos += size
	}
	return out, nil
}
