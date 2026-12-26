package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5/pgtype"
)

var errArray = errors.New("malformed real[] value")

// decoder reads one day's column from PostgreSQL's bytes. See decodeReals.
type decoder func(data []byte, slots func(length int) (first, end int), add func(i int, value float32)) error

// decodeReals reads a real[] in PostgreSQL's binary format without allocating.
// slots gets the array's length and returns the wanted positions [first, end);
// add is then called for each of those that is not NULL.
//
// The format is big-endian int32s: the number of dimensions, a NULL flag and
// the element type, then the length and lower bound of each dimension, then each
// element as its size (-1 for NULL) followed by its bytes.
func decodeReals(data []byte, slots func(length int) (first, end int), add func(i int, value float32)) error {
	next := func() (int32, bool) {
		if len(data) < 4 {
			return 0, false
		}
		n := int32(binary.BigEndian.Uint32(data))
		data = data[4:]
		return n, true
	}

	dimensions, ok1 := next()
	_, ok2 := next() // the NULL flag; each NULL is marked anyway
	element, ok3 := next()
	if !ok1 || !ok2 || !ok3 {
		return errArray
	}
	if element != pgtype.Float4OID {
		return fmt.Errorf("array of type %d, not real", element)
	}
	if dimensions == 0 { // an empty array
		if len(data) != 0 {
			return errArray
		}
		return nil
	}
	length, ok1 := next()
	_, ok2 = next() // the lower bound
	if dimensions != 1 || !ok1 || !ok2 || length < 0 {
		return errArray
	}

	first, end := slots(int(length))
	for i := range int(length) {
		size, ok := next()
		switch {
		case !ok:
			return errArray
		case size == -1:
			continue
		case size != 4:
			return errArray
		}
		bits, ok := next()
		if !ok {
			return errArray
		}
		if i >= first && i < end {
			add(i, math.Float32frombits(uint32(bits)))
		}
	}
	if len(data) != 0 {
		return errArray
	}
	return nil
}
