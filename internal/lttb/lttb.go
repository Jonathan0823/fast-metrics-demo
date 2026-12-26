// Package lttb downsamples a time series with Largest-Triangle-Three-Buckets
// (Sveinn Steinarsson, 2013). It keeps the points that matter most to the shape
// of the line, so spikes stay visible.
package lttb

import "math"

// Point is one reading.
type Point struct {
	Time  int64 // unix seconds
	Value float32
}

// Downsample returns at most threshold points picked from points, which must be
// in time order. It always keeps the first and last point. points is not
// changed. If there is nothing to remove (len(points) <= threshold), or
// threshold is below 3 (no room for both ends and a bucket between them), points
// itself is returned.
func Downsample(points []Point, threshold int) []Point {
	n := len(points)
	if threshold < 3 || n <= threshold {
		return points
	}

	// The points between the two ends are split into equal buckets, and one
	// point is picked from each. start(i) is where bucket i begins.
	buckets := threshold - 2
	start := func(i int) int { return 1 + i*(n-2)/buckets }

	out := make([]Point, 0, threshold)
	out = append(out, points[0])
	kept := 0 // index of the point picked last
	origin := points[0].Time

	for i := range buckets {
		// The third corner of the triangle is the average of the next bucket.
		// After the last bucket, that is just the last point.
		avgX, avgY := average(points[start(i+1):min(start(i+2), n)], origin)
		best := start(i) + largest(points[start(i):start(i+1)], points[kept], origin, avgX, avgY)
		out = append(out, points[best])
		kept = best
	}
	return append(out, points[n-1])
}

// average is the middle of points, with x measured from origin.
func average(points []Point, origin int64) (x, y float64) {
	for _, p := range points {
		x += float64(p.Time - origin)
		y += float64(p.Value)
	}
	return x / float64(len(points)), y / float64(len(points))
}

// largest is the index of the point that makes the largest triangle with a and
// (avgX, avgY). A big triangle means a visible change. x is measured from
// origin: small numbers keep float precision.
func largest(points []Point, a Point, origin int64, avgX, avgY float64) int {
	ax, ay := float64(a.Time-origin), float64(a.Value)
	best, bestArea := 0, -1.0
	for i, p := range points {
		// Twice the triangle's area, which is enough for comparing.
		area := math.Abs((float64(p.Time-origin)-ax)*(avgY-ay) - (avgX-ax)*(float64(p.Value)-ay))
		if area > bestArea {
			best, bestArea = i, area
		}
	}
	return best
}
