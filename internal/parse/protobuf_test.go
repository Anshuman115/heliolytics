package parse

import (
	"bytes"
	"math"
	"testing"
)

func TestReadUvarint(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		want    uint64
		wantErr bool
	}{
		{name: "zero", input: []byte{0x00}, want: 0},
		{name: "single byte maximum", input: []byte{0x7f}, want: 127},
		{name: "two bytes", input: []byte{0x80, 0x01}, want: 128},
		{name: "maximum uint64", input: []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}, want: math.MaxUint64},
		{name: "tenth byte overflow", input: []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x02}, wantErr: true},
		{name: "tenth byte continues", input: []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80}, wantErr: true},
		{name: "truncated continuation", input: []byte{0x80}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, next, err := readUvarint(test.input, 0)
			if test.wantErr {
				if err == nil {
					t.Fatalf("value=%d next=%d, want an error", got, next)
				}
				return
			}
			if err != nil {
				t.Fatalf("value=%d: %v", got, err)
			}
			if got != test.want || next != len(test.input) {
				t.Fatalf("value=%d next=%d, want %d and %d", got, next, test.want, len(test.input))
			}
		})
	}
}

func TestReadLengthDelimitedChecksRemainingBytes(t *testing.T) {
	if _, next, err := readLengthDelimited([]byte{0x03, 0x61, 0x62, 0x63}, 0); err != nil || next != 4 {
		t.Fatalf("next=%d error=%v, want the three byte payload", next, err)
	}
	if _, _, err := readLengthDelimited([]byte{0x05, 0x61}, 0); err == nil {
		t.Fatal("a length beyond the buffer must fail")
	}
	if _, _, err := readLengthDelimited([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}, 0); err == nil {
		t.Fatal("an oversized length must fail")
	}
}

func TestReadMessageBoundsNesting(t *testing.T) {
	payload := protoVarintField(nil, 1, 1)
	for range 12 {
		payload = protoBytesField(nil, 2, payload)
	}
	budget := &protoBudget{}
	message, err := readMessage(payload, 0, budget)
	if err != nil {
		t.Fatalf("top message: %v", err)
	}
	for depth := 0; depth < 20; depth++ {
		nested, subErr := subMessage(message, 2, depth, budget)
		if subErr != nil {
			return
		}
		if nested == nil {
			t.Fatal("nesting must be rejected before the payload ends")
		}
		message = nested
	}
	t.Fatal("nesting was not bounded")
}

func TestReadMessageBoundsNodeCount(t *testing.T) {
	payload := make([]byte, 0, (protoMaxNodes+1)*2)
	for range protoMaxNodes + 1 {
		payload = append(payload, 0x08, 0x01)
	}
	if _, err := readMessage(payload, 0, &protoBudget{}); err == nil {
		t.Fatal("an oversized message must fail")
	}
}

func TestReadMessageRejectsZeroTagWithoutPadding(t *testing.T) {
	if _, err := readMessage([]byte{0x08, 0x01, 0x00, 0x01}, 0, &protoBudget{}); err == nil {
		t.Fatal("a zero tag followed by real bytes must fail")
	}
	if _, err := readMessage([]byte{0x08, 0x01, 0x00}, 0, &protoBudget{}); err != nil {
		t.Fatalf("captured summary terminator: %v", err)
	}
}

func TestReadFieldsReturnsEveryFieldInOrder(t *testing.T) {
	payload := protoVarintField(nil, 1, 150)
	payload = protoFixed64Field(payload, 2, 0x0102030405060708)
	payload = protoBytesField(payload, 3, []byte("abc"))
	payload = protoFixed32Field(payload, 4, 0x11223344)
	payload = append(payload, 0x00)
	fields, err := readFields(payload)
	if err != nil {
		t.Fatalf("readFields: %v", err)
	}
	if len(fields) != 4 {
		t.Fatalf("fields = %d, want 4", len(fields))
	}
	if fields[0].number != 1 || fields[0].wire != protoWireVarint || fields[0].varint != 150 {
		t.Fatalf("field 0 = %+v", fields[0])
	}
	if fields[1].number != 2 || fields[1].wire != protoWireFixed64 ||
		!bytes.Equal(fields[1].fixed, []byte{8, 7, 6, 5, 4, 3, 2, 1}) {
		t.Fatalf("field 1 = %+v", fields[1])
	}
	if fields[2].number != 3 || fields[2].wire != protoWireBytes ||
		!bytes.Equal(fields[2].bytes, []byte("abc")) {
		t.Fatalf("field 2 = %+v", fields[2])
	}
	if fields[3].number != 4 || fields[3].wire != protoWireFixed32 ||
		!bytes.Equal(fields[3].fixed, []byte{0x44, 0x33, 0x22, 0x11}) {
		t.Fatalf("field 3 = %+v", fields[3])
	}
	empty, err := readFields([]byte{0x00})
	if err != nil || len(empty) != 0 {
		t.Fatalf("terminator-only payload = %v, %v", empty, err)
	}
}

func TestReadFieldsRejectsInvalidEncoding(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "truncated tag", input: []byte{0x80}},
		{name: "truncated varint value", input: []byte{0x08}},
		{name: "truncated varint continuation", input: []byte{0x08, 0x80}},
		{name: "length past end", input: []byte{0x1a, 0x05, 0x61, 0x62}},
		{name: "oversized length", input: []byte{0x1a, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}},
		{name: "truncated fixed32", input: []byte{0x25, 0x01, 0x02}},
		{name: "truncated fixed64", input: []byte{0x11, 0x01}},
		{name: "unsupported wire", input: []byte{0x1b}},
		{name: "zero tag before more fields", input: []byte{0x00, 0x08}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if fields, err := readFields(test.input); err == nil {
				t.Fatalf("fields = %+v, want an error", fields)
			}
		})
	}
}

func TestWorkoutDecoderRejectsCraftedLengths(t *testing.T) {
	inputs := [][]byte{
		{0x00, 0x80, 0x0a, 0x03, 0x32, 0x2e, 0x31, 0x12, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01, 0x00},
		{0x12, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f, 0x00},
	}
	for i, input := range inputs {
		if _, _, err := parseWorkoutSummaries(input, catalogWindow(), nil); err == nil {
			t.Fatalf("input %d decoded without an error", i)
		}
	}
}
