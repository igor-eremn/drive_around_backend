// Package learn holds a small neural network and the way it learns. It knows
// nothing about traffic: numbers go in, and the expected cost of two choices
// comes out.
package learn

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
)

const (
	Inputs  = 25
	Hidden  = 32
	Choices = 2

	perCell   = Inputs + 1 // weights of a hidden cell, then its bias
	perChoice = Hidden + 1
	Size      = Hidden*perCell + Choices*perChoice // 898
)

type Input [Inputs]float64

// Network is every number that is learned: first the hidden cells, then the
// two outputs.
type Network [Size]float64

// New returns an untrained network with small random weights.
func New(seed uint64) *Network {
	r := rand.New(rand.NewPCG(seed, 0))
	n := &Network{}
	for i := range n {
		cell, inputs := i%perCell, Inputs
		if i >= Hidden*perCell {
			cell, inputs = (i-Hidden*perCell)%perChoice, Hidden
		}
		if cell < inputs { // biases start at zero
			n[i] = r.NormFloat64() * math.Sqrt(1/float64(inputs))
		}
	}
	return n
}

// Costs is what the network expects each choice to cost.
func (n *Network) Costs(in *Input) [Choices]float64 {
	_, costs := n.run(in)
	return costs
}

func (n *Network) run(in *Input) (cells [Hidden]float64, costs [Choices]float64) {
	for j := range cells {
		w := n[j*perCell : (j+1)*perCell]
		sum := w[Inputs]
		for i, v := range in {
			sum += w[i] * v
		}
		cells[j] = max(0, sum)
	}
	for k := range costs {
		w := n[Hidden*perCell+k*perChoice:][:perChoice]
		sum := w[Hidden]
		for j, v := range cells {
			sum += w[j] * v
		}
		costs[k] = sum
	}
	return cells, costs
}

// addSlope adds to slope how the error would change with every weight, if this
// choice really cost target. It returns the error: half the squared
// difference, but only linear beyond 1, so a rare huge cost doesn't throw the
// network off.
func (n *Network) addSlope(in *Input, choice int, target float64, slope *Network) float64 {
	cells, costs := n.run(in)
	off := costs[choice] - target
	d := max(-1, min(1, off))

	at := Hidden*perCell + choice*perChoice
	for j, v := range cells {
		slope[at+j] += d * v
		if v <= 0 {
			continue // the cell was silent, so its weights made no difference
		}
		back := d * n[at+j]
		for i, x := range in {
			slope[j*perCell+i] += back * x
		}
		slope[j*perCell+Inputs] += back
	}
	slope[at+Hidden] += d
	return d*off - d*d/2
}

type file struct {
	Inputs  int       `json:"inputs"`
	Hidden  int       `json:"hidden"`
	Weights []float64 `json:"weights"`
}

func (n *Network) Save(path string) error {
	data, err := json.Marshal(file{Inputs, Hidden, n[:]})
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func Load(path string) (*Network, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	n, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return n, nil
}

// trainedFrom is the seed the network in the app started its training with.
const trainedFrom = 2

// Untrained is that network before its first lesson: its weights are random.
func Untrained() *Network { return New(trainedFrom) }

//go:embed trained.json
var trained []byte

// Trained is the network that passed the final test. It is part of the program.
func Trained() *Network {
	n, err := parse(trained)
	if err != nil {
		panic(err) // the file was damaged before building
	}
	return n
}

func parse(data []byte) (*Network, error) {
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	if f.Inputs != Inputs || f.Hidden != Hidden || len(f.Weights) != Size {
		return nil, fmt.Errorf("a network of %d inputs, %d cells and %d weights doesn't fit", f.Inputs, f.Hidden, len(f.Weights))
	}
	return (*Network)(f.Weights), nil
}
