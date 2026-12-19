package parse

import (
	"fmt"
	"math"
)

// workoutSport reads the legacy field-3 varint and the nested 3.1 sport id
// with 3.2 subtype. Later valid occurrences win; wrong wires are ignored.
func workoutSport(fields []protoField) (int, *int, error) {
	sport := 0
	var subtype *int
	for _, field := range fields {
		if field.number != 3 {
			continue
		}
		switch field.wire {
		case protoWireVarint:
			id, err := checkedSport(field.varint)
			if err != nil {
				return 0, nil, err
			}
			sport = id
		case protoWireBytes:
			sub, err := readFields(field.bytes)
			if err != nil {
				return 0, nil, err
			}
			for _, nested := range sub {
				if nested.wire != protoWireVarint {
					continue
				}
				switch nested.number {
				case 1:
					id, err := checkedSport(nested.varint)
					if err != nil {
						return 0, nil, err
					}
					sport = id
				case 2:
					id, err := checkedSport(nested.varint)
					if err != nil {
						return 0, nil, err
					}
					subtype = new(id)
				}
			}
		}
	}
	return sport, subtype, nil
}

func checkedSport(value uint64) (int, error) {
	if value > math.MaxInt16 {
		return 0, fmt.Errorf("sport id %d cannot be stored in int16", value)
	}
	return int(value), nil
}
