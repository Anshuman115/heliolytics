package integration

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"
)

var (
	blockStart = time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	blockEnd   = blockStart.Add(10 * time.Minute)
)

// recoveryBlock is one 0x46 block for blockStart. Byte i is the second
// 2+i after the last workout sample, so byte 58 is a minute after the end.
func recoveryBlock(set map[int]byte) []byte {
	out := binary.LittleEndian.AppendUint32(nil, uint32(blockStart.Unix()))
	out = binary.LittleEndian.AppendUint32(out, 180)
	bpm := make([]byte, 180)
	for i := range bpm {
		bpm[i] = 200
	}
	for i, value := range set {
		bpm[i] = value
	}
	return append(out, bpm...)
}

// uploadBlockWorkout stores the ten minute strap workout and its samples, each
// at seconds after the start.
func uploadBlockWorkout(t *testing.T, s *stack, session string, samples map[int]byte, extra map[string][]byte) {
	t.Helper()
	track := uint32(blockStart.Unix())
	var detail []byte
	for sec, bpm := range samples {
		detail = append(detail, detailPayload(blockStart.Add(time.Duration(sec)*time.Second), [2]int{0, int(bpm)})...)
	}
	blobs := map[string][]byte{"0x05": workoutRecord(t, blockStart, 600, 92), "0x06": detail}
	for code, payload := range extra {
		blobs[code] = payload
	}
	s.uploadOK(t, sessionPart(t, session, blockStart.Add(-time.Minute), blockStart.Add(time.Hour)),
		mapCatalog(t, workoutCatalogEntry(blockStart), detailCatalogEntry(&track)), blobs)
}

func uploadBlock(t *testing.T, s *stack, session string, block []byte) {
	t.Helper()
	s.uploadOK(t, sessionPart(t, session, blockStart.Add(-time.Minute), blockStart.Add(2*time.Hour)),
		catalogPart(t), map[string][]byte{"0x46": block})
}

func trimBlockWorkout(t *testing.T, s *stack, id string, end time.Time) {
	t.Helper()
	body := fmt.Sprintf(`{"start":%q,"end":%q}`, formatUTC(blockStart), formatUTC(end))
	if rec := patchActivity(t, s, appClient, id, body); rec.Code != http.StatusNoContent {
		t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHRDropFromTheRecoveryBlock(t *testing.T) {
	id := "w" + strconv.FormatInt(blockStart.Unix(), 10)
	// 150 bpm a minute before the end, the last sample at the end.
	samples := map[int]byte{540: 150, 600: 140}
	block := map[int]byte{58: 110}
	allDay := func(t *testing.T, s *stack, offset time.Duration, bpm int) {
		t.Helper()
		seedRecoveryAllDaySample(t, s, blockEnd.Add(offset), "0x55", bpm)
	}
	for name, tc := range map[string]struct {
		samples, block map[int]byte
		seed           func(t *testing.T, s *stack)
		trim           time.Time
		want           *int
	}{
		"block and workout samples":             {samples: samples, block: block, want: new(40)},
		"per-second readings win":               {samples: samples, block: block, want: new(30), seed: func(t *testing.T, s *stack) { allDay(t, s, -time.Minute, 155); allDay(t, s, time.Minute, 125) }},
		"per-second before, block after":        {samples: samples, block: block, want: new(45), seed: func(t *testing.T, s *stack) { allDay(t, s, -time.Minute, 155) }},
		"all-zero block":                        {samples: samples, block: allBytes(0)},
		"0 and 255 are skipped":                 {samples: samples, block: map[int]byte{57: 255, 58: 0, 59: 112}, want: new(38)},
		"only 0 and 255 near the wanted second": {samples: samples, block: map[int]byte{56: 0, 57: 255, 58: 0, 59: 255, 60: 0}},
		"late strap start": {samples: samples, block: block, seed: func(t *testing.T, s *stack) {
			seedRecoveryEffect(t, s, blockEnd.Add(26*time.Second), new(600), false)
			allDay(t, s, -time.Minute, 155)
		}},
		"samples stop before the end": {samples: map[int]byte{540: 150, 590: 140}, block: block},
		"trimmed end inside the block": {
			samples: map[int]byte{510: 158, 600: 140}, block: map[int]byte{28: 118},
			trim: blockEnd.Add(-30 * time.Second), want: new(40),
		},
		"trimmed end before the block": {
			samples: map[int]byte{240: 160, 360: 130, 600: 140}, block: block,
			trim: blockStart.Add(5 * time.Minute), want: new(30),
		},
		"trimmed end before the block, no sample there": {
			samples: map[int]byte{240: 160, 600: 140}, block: block,
			trim: blockStart.Add(5 * time.Minute),
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			seedRecoverySession(t, s)
			uploadBlockWorkout(t, s, "workout", tc.samples, map[string][]byte{"0x46": recoveryBlock(tc.block)})
			if tc.seed != nil {
				tc.seed(t, s)
			}
			if !tc.trim.IsZero() {
				trimBlockWorkout(t, s, id, tc.trim)
			}
			wantHRDrop(t, s, id, tc.want)
		})
	}
}

func allBytes(value byte) map[int]byte {
	out := make(map[int]byte, 180)
	for i := range 180 {
		out[i] = value
	}
	return out
}

func TestRecoveryBlockBeforeAndAfterItsWorkout(t *testing.T) {
	id := "w" + strconv.FormatInt(blockStart.Unix(), 10)
	samples := map[int]byte{540: 150, 600: 140}
	block := recoveryBlock(map[int]byte{58: 110})

	t.Run("block first", func(t *testing.T) {
		s := newStack(t)
		uploadBlock(t, s, "block", block)
		if got := s.count(t, "activities") + s.count(t, "workout_hr_samples") + s.count(t, "heart_rate_samples"); got != 0 {
			t.Fatalf("a block without a workout created %d rows", got)
		}
		uploadBlockWorkout(t, s, "workout", samples, nil)
		wantHRDrop(t, s, id, new(40))
	})
	t.Run("block after, sent again", func(t *testing.T) {
		s := newStack(t)
		uploadBlockWorkout(t, s, "workout", samples, nil)
		wantHRDrop(t, s, id, nil)
		uploadBlock(t, s, "block", block)
		wantHRDrop(t, s, id, new(40))
		_, want := recoveryDetail(t, s, id)
		uploadBlock(t, s, "block", block)
		uploadBlock(t, s, "block-again", block)
		if _, got := recoveryDetail(t, s, id); got != want || s.count(t, "activities") != 1 {
			t.Fatalf("a repeated block changed the workout:\n%s\n%s", want, got)
		}
		wantHRDrop(t, replayIntoFreshDB(t, s), id, new(40))
	})
}

func TestHRDropFromTheRecoveryBlockOfAJoinedWorkout(t *testing.T) {
	s := newStack(t)
	uploadBlockWorkout(t, s, "workout", map[int]byte{540: 150, 600: 140},
		map[string][]byte{"0x46": recoveryBlock(map[int]byte{58: 110})})
	id := putDropPhoneWorkout(t, s, blockStart, blockEnd)
	wantHRDrop(t, s, id, new(40))
}
