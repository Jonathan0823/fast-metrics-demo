// Package generator makes fake server-monitoring readings. It does no I/O, and
// the same Config always gives the same readings.
package generator

import (
	"math"
	"math/rand/v2"
	"time"
)

const (
	driftSpan   = 30 * time.Minute // how long the slow drift "remembers" its past
	spikeEvery  = 6 * time.Hour    // average time between CPU spikes
	gapShortest = 2 * time.Minute
	gapLongest  = 10 * time.Minute
	gapShare    = 0.005          // share of readings that are missing
	restartMean = 60 * time.Hour // average time between restarts
	day         = 24 * time.Hour
)

type Config struct {
	Start    time.Time // UTC midnight
	Days     int
	Interval time.Duration // must divide 24h
	Servers  int
	Seed     int64
}

// End is the first moment after the data.
func (c Config) End() time.Time { return c.Start.Add(time.Duration(c.Days) * day) }

// Slots is the number of timestamps per server, including missing ones.
func (c Config) Slots() int { return c.Days * int(day/c.Interval) }

type Reading struct {
	Time       time.Time
	ServerID   int32
	CPU        float32
	Memory     float32
	ResponseMS float32
}

type server struct {
	rng *rand.Rand

	cpuBase, cpuDaily, memBase, respBase float64
	leakPerHour, peakHour                float64

	drift, leak        float64
	spikeLeft, gapLeft int // readings remaining
	spikeHeight        float64
}

type Generator struct {
	cfg        Config
	servers    []server
	slot, next int // current timestamp and server
}

func New(cfg Config) *Generator {
	g := &Generator{cfg: cfg, servers: make([]server, cfg.Servers)}
	for i := range g.servers {
		// One random stream per server, so servers don't affect each other.
		rng := rand.New(rand.NewPCG(uint64(cfg.Seed), uint64(i+1)))
		between := func(lo, hi float64) float64 { return lo + rng.Float64()*(hi-lo) }
		g.servers[i] = server{
			rng:         rng,
			cpuBase:     between(20, 45),
			cpuDaily:    between(8, 18),
			memBase:     between(30, 55),
			respBase:    between(40, 150),
			leakPerHour: between(0.2, 0.9),
			peakHour:    between(12, 16),
		}
		g.servers[i].leak = between(0, 15) // not all freshly restarted
	}
	return g
}

// Next returns readings in arrival order: every server for one timestamp, then
// the next timestamp. Missing readings are skipped. ok is false at the end.
func (g *Generator) Next() (r Reading, ok bool) {
	for g.slot < g.cfg.Slots() {
		t := g.cfg.Start.Add(time.Duration(g.slot) * g.cfg.Interval)
		id := g.next
		r, present := g.servers[id].step(t, g.cfg.Interval)

		g.next++
		if g.next == len(g.servers) {
			g.next = 0
			g.slot++
		}
		if present {
			r.ServerID = int32(id + 1)
			return r, true
		}
	}
	return Reading{}, false
}

// step advances one server by one interval.
func (s *server) step(t time.Time, interval time.Duration) (Reading, bool) {
	// chance reports whether an event with this average spacing happens now.
	chance := func(every time.Duration) bool {
		return s.rng.Float64() < interval.Seconds()/every.Seconds()
	}

	// Each value keeps most of the previous one, so nearby readings are alike.
	keep := math.Exp(-interval.Seconds() / driftSpan.Seconds())
	s.drift = keep*s.drift + math.Sqrt(1-keep*keep)*5*s.rng.NormFloat64()

	hour := t.Sub(t.Truncate(day)).Hours()
	daily := math.Cos(2 * math.Pi * (hour - s.peakHour) / 24) // 1 at peak, -1 at night

	s.leak += s.leakPerHour * interval.Hours()
	if chance(restartMean) || s.memBase+s.leak > 92 {
		s.leak = 0
	}

	if s.spikeLeft == 0 && chance(spikeEvery) {
		length := time.Duration(10+s.rng.IntN(51)) * time.Second
		s.spikeLeft = int(math.Ceil(float64(length) / float64(interval)))
		s.spikeHeight = 30 + 30*s.rng.Float64()
	}
	spike := 0.0
	if s.spikeLeft > 0 {
		spike = s.spikeHeight
		s.spikeLeft--
	}

	cpu := clamp(s.cpuBase+s.cpuDaily*daily+s.drift+1.5*s.rng.NormFloat64()+spike, 0, 100)
	memory := clamp(s.memBase+s.leak+2*daily+0.3*s.rng.NormFloat64(), 0, 100)
	response := s.respBase*(1+cpu/200)*math.Exp(0.08*s.rng.NormFloat64()) + 4*spike

	if s.gapLeft == 0 {
		// Spacing between gaps that leaves gapShare of the readings missing.
		average := (gapShortest + gapLongest) / 2
		if chance(time.Duration(float64(average) * (1 - gapShare) / gapShare)) {
			length := gapShortest + time.Duration(s.rng.Int64N(int64(gapLongest-gapShortest)))
			s.gapLeft = int(math.Ceil(float64(length) / float64(interval)))
		}
	}
	if s.gapLeft > 0 {
		s.gapLeft--
		return Reading{}, false
	}

	return Reading{Time: t, CPU: float32(cpu), Memory: float32(memory), ResponseMS: float32(response)}, true
}

func clamp(v, lo, hi float64) float64 { return max(lo, min(v, hi)) }
