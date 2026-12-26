package lttb

import (
	"slices"
	"testing"
	"time"
)

// stream runs points through a Stream over [from, to), in unix seconds.
func stream(points []Point, from, to int64, threshold int) []Point {
	s := NewStream(time.Unix(from, 0), time.Unix(to, 0), threshold)
	for _, p := range points {
		s.Add(p)
	}
	return s.Finish()
}

// checkStream checks what must hold for any input.
func checkStream(t *testing.T, in, out []Point, threshold int) {
	t.Helper()
	if len(out) > threshold {
		t.Fatalf("got %d points, more than %d", len(out), threshold)
	}
	if len(in) == 0 {
		if len(out) != 0 {
			t.Fatalf("got %v from nothing", out)
		}
		return
	}
	if len(out) == 0 || out[0] != in[0] || out[len(out)-1] != in[len(in)-1] {
		t.Fatalf("first or last point not kept: %v", out)
	}
	rest := in
	for _, p := range out {
		i := slices.Index(rest, p)
		if i < 0 {
			t.Fatalf("%v is not from the input, repeated or out of order", p)
		}
		rest = rest[i+1:]
	}
}

func TestStreamOutput(t *testing.T) {
	const start = 1_800_000_000
	for _, n := range []int{0, 1, 2, 3, 4, 11, 100, 1001, 5000} {
		for _, threshold := range []int{3, 4, 10, 1000} {
			in := series(n)
			end := int64(start + max(n, 1)*5)
			checkStream(t, in, stream(in, start, end, threshold), threshold)
			// The points may fill only a part of the range.
			checkStream(t, in, stream(in, start-3600, end+3600, threshold), threshold)
		}
	}
	// Evenly spread points fill every bucket.
	if out := stream(series(5000), start, start+25_000, 1000); len(out) != 1000 {
		t.Errorf("got %d points, want 1000", len(out))
	}
}

func TestStreamGaps(t *testing.T) {
	in := series(10_000)
	// Two stretches with nothing in them, much longer than a bucket.
	in = slices.Concat(in[:100], in[4000:4003], in[9000:])
	out := stream(in, in[0].Time, in[len(in)-1].Time+5, 100)
	checkStream(t, in, out, 100)
	if !slices.ContainsFunc(out, func(p Point) bool { return p.Time >= in[100].Time && p.Time <= in[102].Time }) {
		t.Errorf("nothing kept from the middle: %v", out)
	}
}

// Worked by hand. The range [0, 80) makes buckets of 20 seconds: points 10 and
// 15, nothing, points 45 and 50, and nothing.
//
// Bucket 0: last picked (0,0), third corner the average of the next non-empty
// bucket, (47.5,0). Twice the area is 47.5 for (10,1) and 237.5 for (15,5).
// Bucket 2: last picked (15,5), third corner the last point (70,0). Twice the
// area is 125 for (45,0) and 215 for (50,-2).
func TestStreamByHand(t *testing.T) {
	in := []Point{{0, 0}, {10, 1}, {15, 5}, {45, 0}, {50, -2}, {70, 0}}
	want := []Point{{0, 0}, {15, 5}, {50, -2}, {70, 0}}
	if got := stream(in, 0, 80, 6); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStreamSpikeSurvives(t *testing.T) {
	in := series(10_000)
	in[4321].Value = 100
	if !slices.Contains(stream(in, in[0].Time, in[len(in)-1].Time+5, 100), in[4321]) {
		t.Fatal("the spike was dropped")
	}
}

// A long input must not make the buffers grow past one bucket each.
func TestStreamBounded(t *testing.T) {
	const n, threshold = 2_000_000, 1000
	s := NewStream(time.Unix(0, 0), time.Unix(n, 0), threshold)
	for i := range n {
		s.Add(Point{Time: int64(i), Value: float32(i % 7)})
	}
	perBucket := n/(threshold-2) + 1
	// append may leave room to spare.
	if cap(s.current) > 2*perBucket || cap(s.next) > 2*perBucket || cap(s.out) != threshold {
		t.Errorf("buffers: %d, %d and %d, with %d points per bucket", cap(s.current), cap(s.next), cap(s.out), perBucket)
	}
	if got := len(s.Finish()); got != threshold {
		t.Errorf("got %d points, want %d", got, threshold)
	}
}
