// Package route finds the fastest way through the road network.
package route

import (
	"container/heap"
	"slices"

	"backend/internal/city"
)

// Planner runs A* over links. It reuses its scratch space between searches, so
// one planner must not be used from two goroutines at once.
type Planner struct {
	links    []city.Link
	nodes    []city.Node
	topSpeed float64

	search   int
	stamp    []int // search in which cost and from were last written
	cost     []float64
	from     []int
	finished []int // search in which the link was settled
}

func NewPlanner(n *city.Network) *Planner {
	p := &Planner{
		links:    n.Links,
		nodes:    n.Nodes,
		stamp:    make([]int, len(n.Links)),
		cost:     make([]float64, len(n.Links)),
		from:     make([]int, len(n.Links)),
		finished: make([]int, len(n.Links)),
	}
	for _, l := range n.Links {
		p.topSpeed = max(p.topSpeed, l.Speed)
	}
	return p
}

// Find returns the links from start to goal, both included. seconds[i] is the
// expected time to drive link i, and must not be less than it takes at the
// fastest speed limit in the city, or routes may not be optimal.
func (p *Planner) Find(start, goal int, seconds []float64) ([]int, bool) {
	p.search++
	target := p.nodes[p.links[goal].From].Pos
	estimate := func(link int) float64 {
		if link == goal {
			return 0
		}
		return p.nodes[p.links[link].To].Pos.Dist(target)/p.topSpeed*0.9 + seconds[goal]
	}

	p.stamp[start], p.cost[start], p.from[start] = p.search, 0, -1
	open := &queue{{start, estimate(start)}}
	for open.Len() > 0 {
		cur := heap.Pop(open).(item).link
		if p.finished[cur] == p.search {
			continue
		}
		p.finished[cur] = p.search
		if cur == goal {
			var path []int
			for l := goal; l >= 0; l = p.from[l] {
				path = append(path, l)
			}
			slices.Reverse(path)
			return path, true
		}
		for _, next := range p.links[cur].Next {
			cost := p.cost[cur] + seconds[next]
			if p.stamp[next] == p.search && cost >= p.cost[next] {
				continue
			}
			p.stamp[next], p.cost[next], p.from[next] = p.search, cost, cur
			heap.Push(open, item{next, cost + estimate(next)})
		}
	}
	return nil, false
}

type item struct {
	link  int
	total float64
}

type queue []item

func (q queue) Len() int           { return len(q) }
func (q queue) Less(i, j int) bool { return q[i].total < q[j].total }
func (q queue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)        { *q = append(*q, x.(item)) }
func (q *queue) Pop() any {
	old := *q
	last := old[len(old)-1]
	*q = old[:len(old)-1]
	return last
}
