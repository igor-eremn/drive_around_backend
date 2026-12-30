// Command train teaches a network to control the traffic lights, and saves the
// best one it finds. It keeps the processor busy, so plug the laptop in first.
// Stopping it early keeps the best network so far.
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"runtime"
	"sync"
	"time"

	"backend/internal/city"
	"backend/internal/learn"
	"backend/internal/sim"
)

const (
	practice    = 60      // seconds of traffic per city and round
	lifetime    = 25 * 60 // seconds before a city is replaced by a new one
	lessons     = 500     // per round
	memory      = 200_000 // moments
	firstSeed   = 1_000   // practice cities count up from here, far from the test seeds
	mostRandom  = 1.0     // share of random choices at first...
	leastRandom = 0.02    // ...and from halfway on
)

// Which network is best is decided on training seeds. The test seeds
// in cmd/bench, now and before, must not appear here.
var (
	checkSeeds = []uint64{1, 2}
	checkCars  = []int{300, 1000, 1500, 2000}
)

// place is one practice city.
type place struct {
	sim     *sim.Sim
	student *sim.Student
	left    int // seconds
	moments []learn.Moment
}

func main() {
	rounds := flag.Int("rounds", 250, "rounds of practice and lessons; 0 only checks and saves the starting network")
	cities := flag.Int("cities", max(1, runtime.NumCPU()-2), "cities practising at the same time, one per processor core")
	seed := flag.Uint64("seed", 1, "for the starting weights and all random choices")
	every := flag.Int("check", 25, "rounds between checks")
	from := flag.String("from", "", "go on from this network instead of a random one")
	out := flag.String("out", "lights.json", "where to save the best network")
	flag.Parse()
	if *rounds < 0 || *cities < 1 || *every < 1 {
		log.Fatal("-rounds can't be negative, and -cities and -check must be at least 1")
	}

	net := learn.New(*seed)
	if *from != "" {
		var err error
		if net, err = learn.Load(*from); err != nil {
			log.Fatal(err)
		}
	}
	world := city.Build()
	started := time.Now()

	best := check(world, net, *cities)
	save(net, *out)
	fmt.Printf("start: average wait %.0f s, saved to %s\n", best, *out)

	learner := learn.NewLearner(net, memory, *seed)
	random := rand.New(rand.NewPCG(*seed, 2))
	places := make([]*place, *cities)
	born := uint64(firstSeed)
	for round := 1; round <= *rounds; round++ {
		// Explore less and less over the first half.
		explore := max(leastRandom, mostRandom*(1-2*float64(round-1)/float64(*rounds)))
		var wg sync.WaitGroup
		for i, p := range places {
			if p == nil || p.left <= 0 {
				p = newPlace(world, net, born, 300+random.IntN(1701))
				if places[i] == nil {
					p.left = lifetime * (i + 1) / *cities // so they don't all start over together
				}
				places[i] = p
				born++
			}
			p.student.Explore = explore
			wg.Go(func() { p.sim.Practice(p.student, practice) })
		}
		wg.Wait() // the network must not change while cities use it

		for _, p := range places {
			for _, m := range p.moments {
				learner.Remember(m)
			}
			p.moments = p.moments[:0]
			p.left -= practice
		}
		// Big steps first, small ones at the end, so the network settles.
		learner.Pace = learn.Pace * (1 - 0.95*float64(round)/float64(*rounds))
		off := 0.0
		for range lessons {
			off += learner.Learn() / lessons
		}

		if round%*every == 0 || round == *rounds {
			wait, note := check(world, net, *cities), ""
			if wait < best {
				best, note = wait, ", saved"
				save(net, *out)
			}
			fmt.Printf("round %d of %d, %s: average wait %.0f s, error %.4f, random %.0f%%%s\n",
				round, *rounds, time.Since(started).Round(time.Second), wait, off, 100*explore, note)
		}
	}
}

func newPlace(world *city.City, net *learn.Network, seed uint64, cars int) *place {
	p := &place{sim: sim.New(world, cars, seed), left: lifetime}
	p.student = sim.NewStudent(net, seed, func(m learn.Moment) { p.moments = append(p.moments, m) })
	return p
}

// check measures the network the way the benchmark does, on training seeds.
func check(world *city.City, net *learn.Network, workers int) float64 {
	limit := make(chan struct{}, workers)
	waits := make([]float64, len(checkSeeds)*len(checkCars))
	var wg sync.WaitGroup
	for i := range waits {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			s := sim.New(world, checkCars[i%len(checkCars)], checkSeeds[i/len(checkCars)])
			s.SetController(sim.Learned{Net: net})
			waits[i] = s.Measure(5, 20).AvgWait
		})
	}
	wg.Wait()
	total := 0.0
	for _, w := range waits {
		total += w
	}
	return total / float64(len(waits))
}

func save(net *learn.Network, path string) {
	if err := net.Save(path); err != nil {
		log.Fatal(err)
	}
}
