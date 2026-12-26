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

	// x is measured from the first point: small numbers keep float precision.
	x := func(i int) float64 { return float64(points[i].Time - points[0].Time) }
	y := func(i int) float64 { return float64(points[i].Value) }

	// The points between the two ends are split into equal buckets, and one
	// point is picked from each. start(i) is where bucket i begins.
	buckets := threshold - 2
	start := func(i int) int { return 1 + i*(n-2)/buckets }

	out := make([]Point, 0, threshold)
	out = append(out, points[0])
	kept := 0 // index of the point picked last

	for i := range buckets {
		// The third corner of the triangle is the average of the next bucket.
		// After the last bucket, that is just the last point.
		nextFrom, nextTo := start(i+1), min(start(i+2), n)
		var avgX, avgY float64
		for j := nextFrom; j < nextTo; j++ {
			avgX += x(j)
			avgY += y(j)
		}
		avgX /= float64(nextTo - nextFrom)
		avgY /= float64(nextTo - nextFrom)

		// Pick the point that makes the largest triangle with the last picked
		// point and that average. A big triangle means a visible change.
		ax, ay := x(kept), y(kept)
		best, bestArea := start(i), -1.0
		for j := start(i); j < start(i+1); j++ {
			// Twice the triangle's area, which is enough for comparing.
			area := math.Abs((x(j)-ax)*(avgY-ay) - (avgX-ax)*(y(j)-ay))
			if area > bestArea {
				best, bestArea = j, area
			}
		}
		out = append(out, points[best])
		kept = best
	}
	return append(out, points[n-1])
}
