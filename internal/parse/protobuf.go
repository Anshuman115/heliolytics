package parse

import "fmt"

const (
	protoWireVarint  = 0
	protoWireFixed64 = 1
	protoWireBytes   = 2
	protoWireFixed32 = 5
	protoMaxNodes    = 4096
	protoMaxVarint   = 10
)

func readUvarint(buf []byte, off int) (uint64, int, error) {
	if off < 0 || off >= len(buf) {
		return 0, off, fmt.Errorf("varint offset %d is outside the %d-byte buffer", off, len(buf))
	}
	var value uint64
	for i := range protoMaxVarint {
		if off+i >= len(buf) {
			return 0, off, fmt.Errorf("varint at offset %d is truncated", off)
		}
		current := buf[off+i]
		if i == protoMaxVarint-1 && current > 1 {
			return 0, off, fmt.Errorf("varint at offset %d overflows 64 bits", off)
		}
		value |= uint64(current&0x7f) << (7 * i)
		if current&0x80 == 0 {
			return value, off + i + 1, nil
		}
	}
	return 0, off, fmt.Errorf("varint at offset %d is longer than ten bytes", off)
}

func readLengthDelimited(buf []byte, off int) ([]byte, int, error) {
	length, next, err := readUvarint(buf, off)
	if err != nil {
		return nil, off, err
	}
	if length > uint64(len(buf)-next) {
		return nil, off, fmt.Errorf("declared length %d exceeds %d remaining bytes", length, len(buf)-next)
	}
	end := next + int(length)
	return buf[next:end], end, nil
}

type protoField struct {
	number int
	wire   int
	varint uint64
	fixed  []byte
	bytes  []byte
}

// readFields returns every field of one message in order. A final lone 0x00
// byte is the captured summary terminator; other zero tags are errors.
func readFields(buf []byte) ([]protoField, error) {
	fields := make([]protoField, 0, 8)
	for offset := 0; offset < len(buf); {
		start := offset
		tag, next, err := readUvarint(buf, offset)
		if err != nil {
			return nil, err
		}
		number := int(tag >> 3)
		wire := int(tag & 7)
		if number == 0 {
			if tag == 0 && offset+1 == len(buf) {
				break
			}
			return nil, fmt.Errorf("field number 0 at offset %d", start)
		}
		if len(fields) >= protoMaxNodes {
			return nil, fmt.Errorf("message holds more than %d values", protoMaxNodes)
		}
		field := protoField{number: number, wire: wire}
		offset = next
		switch wire {
		case protoWireVarint:
			value, after, err := readUvarint(buf, offset)
			if err != nil {
				return nil, err
			}
			field.varint = value
			offset = after
		case protoWireBytes:
			payload, after, err := readLengthDelimited(buf, offset)
			if err != nil {
				return nil, err
			}
			field.bytes = payload
			offset = after
		case protoWireFixed32:
			if len(buf)-offset < 4 {
				return nil, fmt.Errorf("fixed32 field %d at offset %d is truncated", number, offset)
			}
			field.fixed = buf[offset : offset+4]
			offset += 4
		case protoWireFixed64:
			if len(buf)-offset < 8 {
				return nil, fmt.Errorf("fixed64 field %d at offset %d is truncated", number, offset)
			}
			field.fixed = buf[offset : offset+8]
			offset += 8
		default:
			return nil, fmt.Errorf("unsupported wire type %d for field %d", wire, number)
		}
		fields = append(fields, field)
	}
	return fields, nil
}
