package main

import (
	"math"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// encode is the array as pgx writes it, which is PostgreSQL's binary format.
func encode(t *testing.T, values any, oid uint32) []byte {
	t.Helper()
	data, err := pgtype.NewMap().Encode(oid, pgtype.BinaryFormatCode, values, nil)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// decode returns the positions and values in [first, end).
func decode(data []byte, first, end int) (length int, at []int, values []float32, err error) {
	err = decodeReals(data,
		func(n int) (int, int) { length = n; return first, end },
		func(i int, v float32) { at, values = append(at, i), append(values, v) })
	return length, at, values, err
}

func TestDecodeReals(t *testing.T) {
	value := func(v float32) pgtype.Float4 { return pgtype.Float4{Float32: v, Valid: true} }
	data := encode(t, []pgtype.Float4{value(1.5), {}, value(-2), value(float32(math.Inf(1))), {}}, pgtype.Float4ArrayOID)

	length, at, values, err := decode(data, 0, 5)
	if err != nil || length != 5 || !slices.Equal(at, []int{0, 2, 3}) ||
		!slices.Equal(values, []float32{1.5, -2, float32(math.Inf(1))}) {
		t.Fatalf("got %d %v %v %v", length, at, values, err)
	}
	if _, at, _, err := decode(data, 1, 3); err != nil || !slices.Equal(at, []int{2}) {
		t.Errorf("trimmed: %v %v", at, err)
	}
	if _, at, _, err := decode(encode(t, []float32{}, pgtype.Float4ArrayOID), 0, 5); err != nil || at != nil {
		t.Errorf("empty array: %v %v", at, err)
	}

	// changed returns a copy of data with one byte replaced.
	changed := func(i int, b byte) []byte {
		copied := slices.Clone(data)
		copied[i] = b
		return copied
	}
	for name, bad := range map[string][]byte{
		"nothing":          nil,
		"short header":     data[:11],
		"no dimension":     data[:16],
		"missing element":  data[:len(data)-4],
		"cut value":        data[:26],
		"trailing bytes":   append(slices.Clone(data), 0),
		"two dimensions":   changed(3, 2),
		"too long":         changed(15, 6),
		"negative length":  changed(12, 0xff),
		"element size":     changed(23, 8),
		"other type":       encode(t, []float64{1}, pgtype.Float8ArrayOID),
		"empty with extra": append(encode(t, []float32{}, pgtype.Float4ArrayOID), 0),
	} {
		if _, _, _, err := decode(bad, 0, 5); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
