package parse

import (
	"fmt"
	"math"
)

// workoutSport reads the field-3 varint and the nested 3.1 sport id. Later valid
// occurrences win; wrong wires are ignored.
func workoutSport(fields []protoField) (int, error) {
	sport := 0
	for _, field := range fields {
		if field.number != 3 {
			continue
		}
		switch field.wire {
		case protoWireVarint:
			id, err := checkedSport(field.varint)
			if err != nil {
				return 0, err
			}
			sport = id
		case protoWireBytes:
			sub, err := readFields(field.bytes)
			if err != nil {
				return 0, err
			}
			for _, nested := range sub {
				if nested.number != 1 || nested.wire != protoWireVarint {
					continue
				}
				id, err := checkedSport(nested.varint)
				if err != nil {
					return 0, err
				}
				sport = id
			}
		}
	}
	return sport, nil
}

func checkedSport(value uint64) (int, error) {
	if value > math.MaxInt16 {
		return 0, fmt.Errorf("sport id %d cannot be stored in int16", value)
	}
	return int(value), nil
}
