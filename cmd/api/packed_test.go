package main

import (
	"slices"
	"testing"
)

func TestDecodePacked(t *testing.T) {
	decode := func(data []byte, first, end int) (length int, at []int, values []float32, err error) {
		err = decodePacked(100)(data,
			func(n int) (int, int) { length = n; return min(first, n), min(end, n) },
			func(i int, v float32) { at, values = append(at, i), append(values, v) })
		return length, at, values, err
	}
	// 41.23, missing, -2, the largest and the smallest value.
	data := []byte{0x10, 0x1b, 0x80, 0x00, 0xff, 0x38, 0x7f, 0xff, 0x80, 0x01}

	length, at, values, err := decode(data, 0, 5)
	if err != nil || length != 5 || !slices.Equal(at, []int{0, 2, 3, 4}) ||
		!slices.Equal(values, []float32{41.23, -2, 327.67, -327.67}) {
		t.Fatalf("got %d %v %v %v", length, at, values, err)
	}
	if _, at, _, err := decode(data, 1, 3); err != nil || !slices.Equal(at, []int{2}) {
		t.Errorf("trimmed: %v %v", at, err)
	}
	if length, at, _, err := decode(nil, 0, 5); err != nil || length != 0 || at != nil {
		t.Errorf("empty: %d %v %v", length, at, err)
	}
	if _, at, _, err := decode(data[:3], 0, 5); err == nil || at != nil {
		t.Errorf("odd length: %v %v", at, err)
	}
}
