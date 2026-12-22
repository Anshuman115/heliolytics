package parse

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type paiSpec struct {
	version byte
	epoch   int64
	tz      uint32
	daily   float32
	total   float32
	resting uint16
	maxHR   uint16
}

func (s paiSpec) bytes() []byte {
	b := make([]byte, paiSizes[s.version])
	b[0] = s.version
	put32 := func(at int, v float32) { binary.LittleEndian.PutUint32(b[at:], math.Float32bits(v)) }
	binary.LittleEndian.PutUint32(b[paiEpochAt:], uint32(s.epoch))
	binary.LittleEndian.PutUint32(b[paiTimezoneAt:], s.tz)
	for i := range 7 {
		put32(paiActivityAt+4*i, float32(i+1))
	}
	for i := range 3 {
		put32(paiZonePAIAt+4*i, float32(10*(i+1)))
		binary.LittleEndian.PutUint16(b[paiZoneMinAt+2*i:], uint16(i+1))
	}
	put32(paiDailyAt, s.daily)
	put32(paiTotalAt, s.total)
	binary.LittleEndian.PutUint16(b[paiRestingAt:], s.resting)
	binary.LittleEndian.PutUint16(b[paiMaxHRAt:], s.maxHR)
	b[paiIndexAt], b[paiKindAt] = 7, 8
	if s.version >= 2 {
		for i := range 7 {
			put32(paiNextDayAt+4*i, float32(100+i))
		}
	}
	if s.version >= 4 {
		b[paiGenderAt], b[paiAgeAt] = 1, 40
	}
	if s.version >= 5 {
		copy(b[paiLimitsAt:], []byte{5, 6, 7})
	}
	return b
}

var paiBase = time.Date(2026, 7, 25, 18, 30, 0, 0, time.UTC) // 2026-07-26 00:00 IST

func paiAt(offset time.Duration) int64 { return paiBase.Add(offset).Unix() }

func paiV5(epoch int64, total float32) paiSpec {
	return paiSpec{version: 5, epoch: epoch, daily: 12.5, total: total, resting: 48, maxHR: 172}
}

func paiWindow() Window { return Window{Now: paiBase.Add(24 * time.Hour)} }

func channelReply(status, count byte, records ...[]byte) []byte {
	out := []byte{0x0D, status, count}
	for _, r := range records {
		out = append(out, r...)
	}
	return out
}

func mustParsePAI(t *testing.T, raw []byte) ([]health.PAIRecord, TypeResult) {
	t.Helper()
	records, result, err := parsePAI(raw, paiWindow())
	if err != nil {
		t.Fatalf("parsePAI: %v", err)
	}
	return records, result
}

func requireFraming(t *testing.T, err error, offset int) {
	t.Helper()
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeInvalidFraming || parseErr.ByteOffset != offset {
		t.Fatalf("err = %v, want invalid_framing at offset %d", err, offset)
	}
}

func TestPAIRealFixtureRoundsFloatTotals(t *testing.T) {
	records, result, err := parsePAI(fixtureBytes(t, health.TypePAI), loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse 0x0D: %v", err)
	}
	scores := paiScores(records)
	if len(scores) != 2 || result.Dropped != 0 || result.Flagged != 0 {
		t.Fatalf("scores=%v result=%+v, want two PAI days", scores, result)
	}
	if !scores[0].DayKey.Equal(health.Day(2026, time.June, 21)) || scores[0].Score != 81 {
		t.Errorf("first PAI = %+v, want 81 on 2026-06-21", scores[0])
	}
	if !scores[1].DayKey.Equal(health.Day(2026, time.June, 22)) || scores[1].Score != 82 {
		t.Errorf("second PAI = %+v, want 82 on 2026-06-22", scores[1])
	}
}

func TestPAIDecodesEveryVersion(t *testing.T) {
	cases := []struct {
		version             byte
		size                int
		nextDay, demo, lims bool
	}{
		{1, 69, false, false, false},
		{2, 97, true, false, false},
		{3, 97, true, false, false},
		{4, 99, true, true, false},
		{5, 102, true, true, true},
	}
	for _, c := range cases {
		raw := paiSpec{version: c.version, epoch: paiAt(time.Hour), tz: 22, daily: 12.5, total: 48.25, resting: 48, maxHR: 172}.bytes()
		if len(raw) != c.size {
			t.Fatalf("v%d builder length = %d, want %d", c.version, len(raw), c.size)
		}
		records, result := mustParsePAI(t, raw)
		if len(records) != 1 || result.Status != statusAccepted || result.Rows != 1 {
			t.Fatalf("v%d records=%v result=%+v", c.version, records, result)
		}
		r := records[0]
		if r.Version != int(c.version) || r.Timezone != 22 || r.DailyPAI != 12.5 || r.TotalPAI != 48.25 ||
			r.RestingHR != 48 || r.MaxHR != 172 || r.Index != 7 || r.Kind != 8 {
			t.Errorf("v%d common fields = %+v", c.version, r)
		}
		if !slices.Equal(r.Activity, []float32{1, 2, 3, 4, 5, 6, 7}) ||
			!slices.Equal(r.ZonePAI, []float32{10, 20, 30}) || !slices.Equal(r.ZoneMinutes, []uint16{1, 2, 3}) {
			t.Errorf("v%d zone fields = %+v", c.version, r)
		}
		if (r.NextDay != nil) != c.nextDay || (r.Gender != nil) != c.demo || (r.Age != nil) != c.demo ||
			(r.ZoneLimits != nil) != c.lims {
			t.Errorf("v%d null pattern wrong: %+v", c.version, r)
		}
		if c.nextDay && !slices.Equal(r.NextDay, []float32{100, 101, 102, 103, 104, 105, 106}) {
			t.Errorf("v%d next day = %v", c.version, r.NextDay)
		}
		if c.demo && (*r.Gender != 1 || *r.Age != 40) {
			t.Errorf("v%d gender/age = %d/%d", c.version, *r.Gender, *r.Age)
		}
		if c.lims && !slices.Equal(r.ZoneLimits, []uint8{5, 6, 7}) {
			t.Errorf("v%d limits = %v", c.version, r.ZoneLimits)
		}
	}
}

func TestPAIWalksMixedVersions(t *testing.T) {
	raw := slices.Concat(
		paiSpec{version: 1, epoch: paiAt(time.Hour), total: 10}.bytes(),
		paiSpec{version: 5, epoch: paiAt(2 * time.Hour), total: 20}.bytes(),
		paiSpec{version: 4, epoch: paiAt(3 * time.Hour), total: 30}.bytes(),
	)
	records, _ := mustParsePAI(t, raw)
	if len(records) != 3 || records[0].Version != 1 || records[1].Version != 5 || records[2].Version != 4 {
		t.Fatalf("records = %+v", records)
	}
}

func TestPAIServesRoundedTotalAndKeepsRawFields(t *testing.T) {
	raw := paiV5(paiAt(time.Hour), 48.25).bytes()
	records, _ := mustParsePAI(t, raw)
	scores := paiScores(records)
	if len(scores) != 1 || scores[0].Score != 48 || !scores[0].DayKey.Equal(health.Day(2026, time.July, 26)) {
		t.Fatalf("scores = %+v", scores)
	}
	if records[0].DailyPAI != 12.5 || records[0].RestingHR != 48 || records[0].MaxHR != 172 {
		t.Fatalf("record = %+v", records[0])
	}
}

func TestPAITimezoneIsStoredAsSent(t *testing.T) {
	for _, tz := range []uint32{0, 22, 0xFFFFFFEC, math.MaxUint32} {
		spec := paiV5(paiAt(time.Hour), 50)
		spec.tz = tz
		records, result := mustParsePAI(t, spec.bytes())
		if len(records) != 1 || records[0].Timezone != tz || result.Rows != 1 ||
			!records[0].SampledAt.Equal(paiBase.Add(time.Hour)) {
			t.Fatalf("tz %d records=%+v result=%+v", tz, records, result)
		}
	}
}

func TestPAITotalEligibility(t *testing.T) {
	cases := []struct {
		total   float32
		flagged bool
	}{
		{float32(math.NaN()), true}, {float32(math.Inf(1)), true}, {float32(math.Inf(-1)), true},
		{1001, true}, {-1, true}, {0, false}, {1000, false},
	}
	for _, c := range cases {
		records, result := mustParsePAI(t, paiV5(paiAt(time.Hour), c.total).bytes())
		if len(records) != 1 || records[0].OutOfRange != c.flagged {
			t.Fatalf("total %v records=%+v, want flagged=%v", c.total, records, c.flagged)
		}
		wantRows, wantFlagged := 1, 0
		if c.flagged {
			wantRows, wantFlagged = 0, 1
		}
		if result.Rows != wantRows || result.Flagged != wantFlagged || (c.flagged && result.ProcessedThrough != nil) {
			t.Fatalf("total %v result=%+v", c.total, result)
		}
		if scores := paiScores(records); len(scores) == wantFlagged {
			t.Fatalf("total %v scores=%v", c.total, scores)
		}
	}
}

func TestPAIOutOfWindowTimeIsFlagged(t *testing.T) {
	for _, epoch := range []int64{0, paiAt(48 * time.Hour)} {
		records, result := mustParsePAI(t, paiV5(epoch, 50).bytes())
		if len(records) != 1 || !records[0].OutOfRange || result.Rows != 0 || result.Flagged != 1 {
			t.Fatalf("epoch %d records=%+v result=%+v", epoch, records, result)
		}
		if len(paiScores(records)) != 0 {
			t.Fatalf("epoch %d flagged record served a score", epoch)
		}
	}
}

func TestPAIImplausibleHeartRatesDoNotHideTheTotal(t *testing.T) {
	spec := paiV5(paiAt(time.Hour), 60)
	spec.resting, spec.maxHR = 0, math.MaxUint16
	records, result := mustParsePAI(t, spec.bytes())
	scores := paiScores(records)
	if records[0].OutOfRange || result.Rows != 1 || len(scores) != 1 || scores[0].Score != 60 {
		t.Fatalf("records=%+v scores=%+v result=%+v", records, scores, result)
	}
	if records[0].RestingHR != 0 || records[0].MaxHR != math.MaxUint16 {
		t.Fatalf("heart rates not stored as sent: %+v", records[0])
	}
}

func TestPAILatestRecordWinsWithinADay(t *testing.T) {
	raw := slices.Concat(paiV5(paiAt(2*time.Hour), 60).bytes(), paiV5(paiAt(time.Hour), 50).bytes())
	records, _ := mustParsePAI(t, raw)
	scores := paiScores(mergePAIRecords(records))
	if len(scores) != 1 || scores[0].Score != 60 || !scores[0].SampledAt.Equal(paiBase.Add(2*time.Hour)) {
		t.Fatalf("scores = %+v, want the later record", scores)
	}
}

func TestPAIFlaggedCopyNeverDisplacesAValidScore(t *testing.T) {
	raw := slices.Concat(paiV5(paiAt(time.Hour), 50).bytes(), paiV5(paiAt(2*time.Hour), float32(math.NaN())).bytes(),
		paiV5(paiAt(time.Hour), 1001).bytes())
	records, result := mustParsePAI(t, raw)
	merged := mergePAIRecords(records)
	scores := paiScores(merged)
	if len(scores) != 1 || scores[0].Score != 50 || !scores[0].SampledAt.Equal(paiBase.Add(time.Hour)) {
		t.Fatalf("scores = %+v", scores)
	}
	if len(merged) != 3 || result.Rows != 1 || result.Flagged != 2 {
		t.Fatalf("merged=%d result=%+v, want the flagged copies retained", len(merged), result)
	}
}

func TestPAIUnknownVersionSuffixKeepsThePrefix(t *testing.T) {
	first := paiV5(paiAt(time.Hour), 48.25).bytes()
	suffixes := map[string][]byte{
		"unknown byte":   {9},
		"unknown record": slices.Concat([]byte{9}, paiV5(paiAt(2*time.Hour), 70).bytes()),
		"version zero":   {0, 1, 2},
		"truncated":      {9, 1},
	}
	for name, suffix := range suffixes {
		t.Run(name, func(t *testing.T) {
			cases := []struct {
				code   string
				raw    []byte
				offset int
				parse  func([]byte, Window) ([]health.PAIRecord, TypeResult, error)
			}{
				{health.TypePAI, slices.Concat(first, suffix), len(first), parsePAI},
				{health.TypePAIChannel, channelReply(0, 1, first, suffix), 3 + len(first), parsePAIChannel},
			}
			for _, c := range cases {
				records, result, err := c.parse(c.raw, paiWindow())
				if err != nil {
					t.Fatalf("%s: %v", c.code, err)
				}
				if len(records) != 1 || records[0].TotalPAI != 48.25 {
					t.Fatalf("%s records = %+v, want the prefix only", c.code, records)
				}
				if result.Status != StatusPartial || result.ProcessedThrough != nil || result.Rows != 1 ||
					len(result.Warnings) != 1 || result.Warnings[0].Code != "unknown_pai_version" ||
					result.Warnings[0].ByteOffset != c.offset {
					t.Fatalf("%s result = %+v, want partial warning at %d", c.code, result, c.offset)
				}
			}
		})
	}
}

func TestPAIWhollyUnknownLayoutIsRawOnly(t *testing.T) {
	body := slices.Concat([]byte{9}, paiV5(paiAt(time.Hour), 70).bytes())
	cases := []struct {
		name   string
		raw    []byte
		offset int
		parse  func([]byte, Window) ([]health.PAIRecord, TypeResult, error)
	}{
		{"0x0D", body, 0, parsePAI},
		{"channel", channelReply(0, 1, body), paiChannelHeader, parsePAIChannel},
	}
	for _, c := range cases {
		records, result, err := c.parse(c.raw, paiWindow())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(records) != 0 || result.Status != StatusRawOnly || result.Rows != 0 ||
			len(result.Warnings) != 1 || result.Warnings[0].ByteOffset != c.offset {
			t.Fatalf("%s: records=%v result=%+v; a record inside the suffix must not be found", c.name, records, result)
		}
	}
}

func TestPAITruncatedKnownRecordRejectsThePart(t *testing.T) {
	first := paiV5(paiAt(time.Hour), 48.25).bytes()
	for _, tail := range [][]byte{
		paiSpec{version: 5, epoch: paiAt(2 * time.Hour)}.bytes()[:50],
		paiSpec{version: 1, epoch: paiAt(2 * time.Hour)}.bytes()[:68],
		{5},
	} {
		_, _, err := parsePAI(slices.Concat(first, tail), paiWindow())
		requireFraming(t, err, len(first))
		_, _, err = parsePAIChannel(channelReply(0, 2, first, tail), paiWindow())
		requireFraming(t, err, paiChannelHeader+len(first))
	}
}

func TestPAIChannelReplyHeader(t *testing.T) {
	rec := paiV5(paiAt(time.Hour), 48.25).bytes()
	t.Run("status zero decodes whatever the count says", func(t *testing.T) {
		for _, count := range []byte{0, 1, 200} {
			records, result, err := parsePAIChannel(channelReply(0, count, rec), paiWindow())
			if err != nil || len(records) != 1 || result.Rows != 1 || result.Status != statusAccepted {
				t.Fatalf("count %d: records=%v result=%+v err=%v", count, records, result, err)
			}
			if !slices.Equal(records[0].Sources, []string{health.TypePAIChannel}) {
				t.Fatalf("sources = %v", records[0].Sources)
			}
		}
	})
	t.Run("status zero without records is empty", func(t *testing.T) {
		records, result, err := parsePAIChannel(channelReply(0, 0), paiWindow())
		if err != nil || len(records) != 0 || result.Status != statusAccepted || result.Rows != 0 {
			t.Fatalf("records=%v result=%+v err=%v", records, result, err)
		}
	})
	t.Run("other status yields no rows", func(t *testing.T) {
		for _, status := range []byte{1, 2, 0xFF} {
			records, result, err := parsePAIChannel(channelReply(status, 1, rec), paiWindow())
			if err != nil || len(records) != 0 || result.Rows != 0 || result.Status != statusAccepted {
				t.Fatalf("status %d: records=%v result=%+v err=%v", status, records, result, err)
			}
		}
		// A body that would otherwise be malformed is not read.
		if _, _, err := parsePAIChannel(channelReply(2, 0, []byte{5, 1}), paiWindow()); err != nil {
			t.Fatalf("non-zero status read the body: %v", err)
		}
	})
	t.Run("malformed header rejects", func(t *testing.T) {
		for _, raw := range [][]byte{nil, {0x0D}, {0x0D, 0}, slices.Concat([]byte{0x0C, 0, 1}, rec), slices.Concat([]byte{0, 0, 0}, rec)} {
			_, _, err := parsePAIChannel(raw, paiWindow())
			requireFraming(t, err, 0)
		}
	})
	t.Run("window flags apply", func(t *testing.T) {
		records, result, err := parsePAIChannel(channelReply(0, 1, paiV5(0, 50).bytes()), paiWindow())
		if err != nil || len(records) != 1 || !records[0].OutOfRange || result.Flagged != 1 || result.Rows != 0 {
			t.Fatalf("records=%v result=%+v err=%v", records, result, err)
		}
	})
}

func paiBatch(t *testing.T, blobs map[string][]byte) ParsedBatch {
	t.Helper()
	batch, err := ParseBlobs(Catalog{}, blobs, paiWindow())
	if err != nil {
		t.Fatalf("ParseBlobs: %v", err)
	}
	return batch
}

func TestPAIBatchMergesSourcesAndPrefersDevicePart(t *testing.T) {
	at := paiAt(time.Hour)
	batch := paiBatch(t, map[string][]byte{
		health.TypePAI:        paiV5(at, 40).bytes(),
		health.TypePAIChannel: channelReply(0, 1, paiV5(at, 55).bytes()),
	})
	records := batch.Observations.PAIRecords
	if len(records) != 1 || records[0].TotalPAI != 40 ||
		!slices.Equal(records[0].Sources, []string{"0x0D", "ch0022_0c"}) {
		t.Fatalf("records = %+v, want one record from 0x0D carrying both sources", records)
	}
	scores := batch.Observations.PAI
	if len(scores) != 1 || scores[0].Score != 40 || !slices.Equal(scores[0].Sources, []string{"0x0D", "ch0022_0c"}) {
		t.Fatalf("scores = %+v", scores)
	}
}

func TestPAIBatchChannelOnlyWinnerIsNotSuppliedByDevicePart(t *testing.T) {
	batch := paiBatch(t, map[string][]byte{
		health.TypePAI:        paiV5(paiAt(time.Hour), 40).bytes(),
		health.TypePAIChannel: channelReply(0, 1, paiV5(paiAt(2*time.Hour), 45).bytes()),
	})
	scores := batch.Observations.PAI
	if len(scores) != 1 || scores[0].Score != 45 || !slices.Equal(scores[0].Sources, []string{health.TypePAIChannel}) {
		t.Fatalf("scores = %+v, want the channel-only record to win", scores)
	}
	if len(batch.Observations.PAIRecords) != 2 {
		t.Fatalf("records = %+v", batch.Observations.PAIRecords)
	}
}

func TestPAIBatchFlaggedDeviceCopyDoesNotSupplyTheWinner(t *testing.T) {
	at := paiAt(time.Hour)
	batch := paiBatch(t, map[string][]byte{
		health.TypePAI:        paiV5(at, 1001).bytes(),
		health.TypePAIChannel: channelReply(0, 1, paiV5(at, 55).bytes()),
	})
	scores := batch.Observations.PAI
	if len(scores) != 1 || scores[0].Score != 55 || !slices.Equal(scores[0].Sources, []string{health.TypePAIChannel}) {
		t.Fatalf("scores = %+v", scores)
	}
	if len(batch.Observations.PAIRecords) != 2 {
		t.Fatalf("records = %+v, want the flagged copy retained beside the valid one", batch.Observations.PAIRecords)
	}
}

func TestPAIBatchTruncatedPartRejectsOnlyItself(t *testing.T) {
	first := paiV5(paiAt(time.Hour), 48.25).bytes()
	truncated := slices.Concat(first, paiSpec{version: 5, epoch: paiAt(2 * time.Hour)}.bytes()[:40])
	batch := paiBatch(t, map[string][]byte{
		health.TypePAI:        truncated,
		health.TypePAIChannel: channelReply(0, 1, paiV5(paiAt(3*time.Hour), 70).bytes()),
	})
	if r := batch.Types[health.TypePAI]; r.Status != StatusRejected || r.Rows != 0 {
		t.Fatalf("0x0D result = %+v, want rejected", r)
	}
	if r := batch.Types[health.TypePAIChannel]; r.Status != statusAccepted || r.Rows != 1 {
		t.Fatalf("channel result = %+v", r)
	}
	records := batch.Observations.PAIRecords
	if len(records) != 1 || records[0].TotalPAI != 70 || !slices.Equal(records[0].Sources, []string{health.TypePAIChannel}) {
		t.Fatalf("records = %+v, want only the channel record", records)
	}
	if len(batch.Observations.PAI) != 1 || batch.Observations.PAI[0].Score != 70 {
		t.Fatalf("scores = %+v", batch.Observations.PAI)
	}
}

func TestPAIBatchStatusTwoYieldsNoRecord(t *testing.T) {
	batch := paiBatch(t, map[string][]byte{
		health.TypePAIChannel: channelReply(2, 0, paiV5(paiAt(time.Hour), 70).bytes()),
	})
	if len(batch.Observations.PAIRecords) != 0 || len(batch.Observations.PAI) != 0 {
		t.Fatalf("observations = %+v", batch.Observations)
	}
	if r := batch.Types[health.TypePAIChannel]; r.Status != statusAccepted || r.Rows != 0 {
		t.Fatalf("result = %+v", r)
	}
}

func TestPAIBatchUnknownSuffixIsPartialAndKeepsPrefixRows(t *testing.T) {
	first := paiV5(paiAt(time.Hour), 48.25).bytes()
	batch := paiBatch(t, map[string][]byte{health.TypePAI: slices.Concat(first, []byte{9})})
	r := batch.Types[health.TypePAI]
	if r.Status != StatusPartial || r.ProcessedThrough != nil || len(r.Warnings) != 1 || r.Warnings[0].ByteOffset != paiSizes[5] {
		t.Fatalf("result = %+v", r)
	}
	if len(batch.Observations.PAI) != 1 || batch.Observations.PAI[0].Score != 48 {
		t.Fatalf("scores = %+v", batch.Observations.PAI)
	}
}
