package learn

import (
	"math"
	"math/rand/v2"
)

// Moment is one choice and what came of it.
type Moment struct {
	Seen   Input
	Choice int
	Cost   float64 // until the next choice
	Next   Input   // seen at the next choice
	Later  float64 // how much the cost after that still counts, 0 to 1
}

const (
	batch     = 64
	guidePace = 0.005 // how fast the guide follows the network
)

// Pace is how far one lesson moves the weights at first.
const Pace = 5e-4

// Learner improves a network with Q-learning: a choice costs what happened
// until the next one, plus what the best next choice is expected to cost.
type Learner struct {
	Net  *Network
	Pace float64 // lower it towards the end, so the network settles

	// guide is a slow copy that judges the next choice. If the network judged
	// itself, every lesson would move its own target.
	guide Network

	memory []Moment // the oldest is overwritten first
	next   int
	random *rand.Rand

	// Adam: a running average of the slope and of its square, per weight.
	mean, square Network
	lessons      int
}

// NewLearner starts with this network and remembers up to size moments.
func NewLearner(net *Network, size int, seed uint64) *Learner {
	return &Learner{Net: net, Pace: Pace, guide: *net, memory: make([]Moment, 0, size), random: rand.New(rand.NewPCG(seed, 1))}
}

func (l *Learner) Remember(m Moment) {
	if len(l.memory) < cap(l.memory) {
		l.memory = append(l.memory, m)
		return
	}
	l.memory[l.next] = m
	l.next = (l.next + 1) % len(l.memory)
}

// Learn takes one lesson from a random mix of remembered moments, and returns
// the average error before it.
func (l *Learner) Learn() float64 {
	if len(l.memory) == 0 {
		return 0
	}
	var slope Network
	total := 0.0
	for range batch {
		m := &l.memory[l.random.IntN(len(l.memory))]
		after := l.guide.Costs(&m.Next)
		target := m.Cost + m.Later*min(after[0], after[1])
		total += l.Net.addSlope(&m.Seen, m.Choice, target, &slope)
	}

	const keepMean, keepSquare = 0.9, 0.999
	l.lessons++
	fixMean := 1 - math.Pow(keepMean, float64(l.lessons))
	fixSquare := 1 - math.Pow(keepSquare, float64(l.lessons))
	for i := range slope {
		g := slope[i] / batch
		l.mean[i] = keepMean*l.mean[i] + (1-keepMean)*g
		l.square[i] = keepSquare*l.square[i] + (1-keepSquare)*g*g
		l.Net[i] -= l.Pace * (l.mean[i] / fixMean) / (math.Sqrt(l.square[i]/fixSquare) + 1e-8)
		l.guide[i] += guidePace * (l.Net[i] - l.guide[i])
	}
	return total / batch
}
