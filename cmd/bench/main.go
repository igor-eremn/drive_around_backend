// Command bench compares ways to control the traffic lights. It runs the same
// traffic under each of them, without graphics, over several random seeds.
package main

import (
	"flag"
	"fmt"
	"log"
	"math"
	"runtime"
	"sync"

	"backend/internal/city"
	"backend/internal/learn"
	"backend/internal/sim"
)

// Settings are chosen on the training seeds only. The test seeds are for
// results, and nothing may be tuned on them.
var (
	trainingSeeds = []uint64{1, 2, 3, 4, 5, 6}
	testSeeds     = []uint64{501, 502, 503, 504, 505, 506, 507, 508, 509, 510} // 101 to 110, 201 to 210, 301 to 310 and 401 to 410 tested earlier networks and traffic

	// Every controller gets its best setting for each amount of traffic, as
	// found with -tune on 31 December 2026.
	loads = []load{
		{cars: 300, timer: sim.Timer{Green: 10}, pressure: sim.MaxPressure{Margin: 0}},
		{cars: 1000, timer: sim.Timer{Green: 15}, pressure: sim.MaxPressure{Margin: 0}},
		{cars: 1500, timer: sim.Timer{Green: 10}, pressure: sim.MaxPressure{Margin: 0}},
		{cars: 2000, timer: sim.Timer{Green: 15}, pressure: sim.MaxPressure{Margin: 0}},
	}
)

type load struct {
	cars     int
	timer    sim.Timer
	pressure sim.MaxPressure
}

type contender struct {
	name    string
	control sim.Controller
}

// contenders lists who competes. The others are compared with the first.
func (l load) contenders() []contender {
	return []contender{{"Tuned timer", l.timer}, {"Max-pressure", l.pressure}}
}

func candidates() []contender {
	var out []contender
	for _, green := range []float64{10, 12, 15, 18, 20, 25, 30, 40} {
		out = append(out, contender{fmt.Sprintf("Timer, %.0f s", green), sim.Timer{Green: green}})
	}
	for _, margin := range []float64{0, 1, 2, 4} {
		out = append(out, contender{fmt.Sprintf("Max-pressure, margin %.0f", margin), sim.MaxPressure{Margin: margin}})
	}
	return out
}

func main() {
	tune := flag.Bool("tune", false, "compare settings on the training seeds")
	settle := flag.Int("settle", 5, "minutes before measuring")
	minutes := flag.Int("minutes", 20, "minutes to measure")
	lights := flag.String("lights", "", "also test the network in this file, made by cmd/train")
	rain := flag.Bool("rain", false, "rain the whole time")
	rush := flag.Bool("rush", false, "measure how long the commuters need to work and home")
	workers := flag.Int("workers", max(1, runtime.NumCPU()-2), "runs at the same time")
	flag.Parse()

	seeds, who := testSeeds, load.contenders
	if *tune {
		seeds, who = trainingSeeds, func(load) []contender { return candidates() }
	}
	if *lights != "" {
		net, err := learn.Load(*lights)
		if err != nil {
			log.Fatal(err)
		}
		others := who
		who = func(l load) []contender { return append(others(l), contender{"Learned", sim.Learned{Net: net}}) }
	}
	world := city.Build()
	if *rush {
		benchRush(world, seeds, who, *settle, *workers, *rain)
		return
	}
	results := make([][][]sim.Result, len(loads)) // by car count, contender, seed
	limit := make(chan struct{}, *workers)
	var wg sync.WaitGroup
	for i, l := range loads {
		results[i] = make([][]sim.Result, len(who(l)))
		for j, c := range who(l) {
			results[i][j] = make([]sim.Result, len(seeds))
			for k, seed := range seeds {
				wg.Go(func() {
					limit <- struct{}{}
					defer func() { <-limit }()
					s := sim.New(world, l.cars, seed)
					s.SetController(c.control)
					s.SetRain(*rain)
					results[i][j][k] = s.Measure(*settle, *minutes)
				})
			}
		}
	}
	wg.Wait()

	fmt.Printf("%d seeds, %d minutes each after %d to settle. Mean ± standard deviation.\n", len(seeds), *minutes, *settle)
	for i, l := range loads {
		fmt.Printf("\n### %d cars\n\n", l.cars)
		fmt.Println("| Lights | Average wait per trip (s) | Shorter wait than the first | Worst wait (s) | Trips finished | Cars stuck |")
		fmt.Println("|---|---|---|---|---|---|")
		for j, c := range who(l) {
			runs := results[i][j]
			better := 0
			for k := range runs {
				if runs[k].AvgWait < results[i][0][k].AvgWait {
					better++
				}
			}
			versus := fmt.Sprintf("%d of %d seeds", better, len(seeds))
			if j == 0 {
				versus = ""
			}
			fmt.Printf("| %s | %s | %s | %s | %s | %s |\n", c.name,
				spread(runs, func(r sim.Result) float64 { return r.AvgWait }, 0), versus,
				spread(runs, func(r sim.Result) float64 { return r.MaxWait }, 0),
				spread(runs, func(r sim.Result) float64 { return float64(r.Trips) }, 0),
				spread(runs, func(r sim.Result) float64 { return float64(r.Stuck) }, 0))
		}
	}
}

// benchRush measures the rush hour instead of ordinary traffic.
func benchRush(world *city.City, seeds []uint64, who func(load) []contender, settle, workers int, rain bool) {
	fmt.Printf("Minutes until 95%% of the commuters have arrived, %d seeds. Mean ± standard deviation.\n\n", len(seeds))
	fmt.Println("| Cars | Lights | To work | Home |\n|---|---|---|---|")
	limit := make(chan struct{}, workers)
	for _, l := range loads {
		for _, c := range who(l) {
			ways := make([][2]float64, len(seeds))
			var wg sync.WaitGroup
			for k, seed := range seeds {
				wg.Go(func() {
					limit <- struct{}{}
					defer func() { <-limit }()
					s := sim.New(world, l.cars, seed)
					s.SetController(c.control)
					s.SetRain(rain)
					ways[k][0], ways[k][1] = s.MeasureRush(settle)
				})
			}
			wg.Wait()
			fmt.Printf("| %d | %s | %s | %s |\n", l.cars, c.name,
				spread(ways, func(w [2]float64) float64 { return w[0] / 60 }, 1), spread(ways, func(w [2]float64) float64 { return w[1] / 60 }, 1))
		}
	}
}

// spread writes the mean and the sample standard deviation over the seeds.
func spread[T any](runs []T, of func(T) float64, digits int) string {
	mean, variance := 0.0, 0.0
	for _, r := range runs {
		mean += of(r) / float64(len(runs))
	}
	for _, r := range runs {
		variance += (of(r) - mean) * (of(r) - mean) / float64(max(1, len(runs)-1))
	}
	return fmt.Sprintf("%.*f ± %.*f", digits, mean, digits, math.Sqrt(variance))
}
