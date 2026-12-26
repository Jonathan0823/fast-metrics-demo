package lttb

import "time"

// Stream is LTTB over points that arrive one at a time, in time order. The
// buckets split the time range into equal parts, not the points into equal
// counts, so the number of points need not be known beforehand. It holds only
// the points picked so far and two buckets.
//
// A bucket is picked from once the next non-empty one is complete, because the
// average of that one is the third corner of the triangle.
type Stream struct {
	from, width float64 // unix seconds
	buckets     int

	out                   []Point // the first point, then one for each bucket done
	current, next         []Point // empty means no bucket yet
	currentBucket, nextIn int     // their bucket numbers
}

// NewStream makes a Stream for points in [from, to) that returns at most
// threshold points. from must be before to, and threshold at least 3.
func NewStream(from, to time.Time, threshold int) *Stream {
	buckets := threshold - 2
	start := float64(from.UnixNano()) / 1e9
	end := float64(to.UnixNano()) / 1e9
	return &Stream{
		from:    start,
		width:   (end - start) / float64(buckets),
		buckets: buckets,
		out:     make([]Point, 0, threshold),
	}
}

// Add takes the next point, which must be later than the one before.
func (s *Stream) Add(p Point) {
	if len(s.out) == 0 {
		s.out = append(s.out, p) // the first point is always kept
		return
	}
	bucket := min(max(int((float64(p.Time)-s.from)/s.width), 0), s.buckets-1)
	switch {
	case len(s.current) == 0 || bucket == s.currentBucket:
		s.current, s.currentBucket = append(s.current, p), bucket
	case len(s.next) == 0 || bucket == s.nextIn:
		s.next, s.nextIn = append(s.next, p), bucket
	default: // the next bucket is complete
		s.pick(s.current, s.next)
		// Swap the two, so their memory is used again.
		s.current, s.next = s.next, append(s.current[:0], p)
		s.currentBucket, s.nextIn = s.nextIn, bucket
	}
}

// pick keeps the point of bucket that makes the largest triangle with the last
// kept point and the average of after.
func (s *Stream) pick(bucket, after []Point) {
	origin := s.out[0].Time
	avgX, avgY := average(after, origin)
	s.out = append(s.out, bucket[largest(bucket, s.out[len(s.out)-1], origin, avgX, avgY)])
}

// Finish returns the picked points, which always include the first and last one
// added. The Stream must not be used afterwards.
func (s *Stream) Finish() []Point {
	// The newest point is the last one. Take it out of its bucket, so that it
	// is not picked twice.
	newest := &s.next
	if len(s.next) == 0 {
		newest = &s.current
	}
	n := len(*newest)
	if n == 0 {
		return s.out // no points, or only one
	}
	last := []Point{(*newest)[n-1]}
	*newest = (*newest)[:n-1]

	if len(s.current) > 0 {
		if len(s.next) > 0 {
			s.pick(s.current, s.next)
			s.pick(s.next, last)
		} else {
			s.pick(s.current, last)
		}
	}
	return append(s.out, last[0])
}
