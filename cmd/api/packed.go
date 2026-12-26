package main

import (
	"encoding/binary"
	"errors"
	"math"
)

var errPacked = errors.New("malformed packed value: odd number of bytes")

// decodePacked returns a decoder like decodeReals for the bytea columns of
// readings_packed: element i is a big-endian int16 at byte 2*i, holding the
// reading times scale. -32768 marks a missing reading. It does not allocate per
// element.
func decodePacked(scale float32) decoder {
	return func(data []byte, slots func(length int) (first, end int), add func(i int, value float32)) error {
		if len(data)%2 != 0 {
			return errPacked
		}
		first, end := slots(len(data) / 2)
		for i := first; i < end; i++ {
			if n := int16(binary.BigEndian.Uint16(data[2*i:])); n != math.MinInt16 {
				add(i, float32(n)/scale)
			}
		}
		return nil
	}
}
