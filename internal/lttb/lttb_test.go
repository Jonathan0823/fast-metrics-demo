package lttb

import (
	"slices"
	"testing"
)

// series makes n points, 5 seconds apart, with a zigzag value.
func series(n int) []Point {
	points := make([]Point, n)
	for i := range points {
		points[i] = Point{Time: 1_800_000_000 + int64(i)*5, Value: float32(i % 7)}
	}
	return points
}

func TestSmallInputsUnchanged(t *testing.T) {
	for _, tc := range []struct{ n, threshold int }{
		{0, 10}, {1, 10}, {2, 10}, {10, 10}, // at or below the threshold
		{10, 2}, {10, 0}, {10, -1}, // threshold too small to downsample
	} {
		in := series(tc.n)
		if out := Downsample(in, tc.threshold); !slices.Equal(out, in) {
			t.Errorf("n=%d threshold=%d: got %d points, want the input", tc.n, tc.threshold, len(out))
		}
	}
}

func TestOutput(t *testing.T) {
	for _, tc := range []struct{ n, threshold int }{{4, 3}, {11, 10}, {100, 3}, {1001, 1000}, {5000, 1000}} {
		in := series(tc.n)
		before := slices.Clone(in)
		out := Downsample(in, tc.threshold)

		if len(out) != tc.threshold {
			t.Fatalf("n=%d threshold=%d: got %d points", tc.n, tc.threshold, len(out))
		}
		if out[0] != in[0] || out[len(out)-1] != in[len(in)-1] {
			t.Errorf("n=%d: first or last point not kept", tc.n)
		}
		rest := in
		for _, p := range out {
			i := slices.Index(rest, p)
			if i < 0 {
				t.Fatalf("n=%d: %v is not from the input, or out of order", tc.n, p)
			}
			rest = rest[i+1:]
		}
		if !slices.Equal(in, before) {
			t.Errorf("n=%d: input was modified", tc.n)
		}
	}
}

func TestSpikeSurvives(t *testing.T) {
	in := series(10_000)
	in[4321].Value = 100
	if !slices.Contains(Downsample(in, 100), in[4321]) {
		t.Fatal("the spike was dropped")
	}
}

// Worked by hand. Buckets are points 1-2 and 3-4.
//
// Bucket 1: last picked (0,0), next average (3.5,1.5). Twice the area is 2 for
// (1,1) and 14.5 for (2,5), so (2,5) wins.
// Bucket 2: last picked (2,5), next is the last point (5,0). Twice the area is 4
// for (3,2) and 2 for (4,1), so (3,2) wins.
func TestByHand(t *testing.T) {
	in := []Point{{0, 0}, {1, 1}, {2, 5}, {3, 2}, {4, 1}, {5, 0}}
	want := []Point{{0, 0}, {2, 5}, {3, 2}, {5, 0}}
	if got := Downsample(in, 4); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
