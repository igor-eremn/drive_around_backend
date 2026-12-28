package sim

// source is a small random source that can be copied (SplitMix64). The
// standard ones can't.
type source struct{ state uint64 }

func (r *source) Seed(seed int64) { r.state = uint64(seed) }

func (r *source) Uint64() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *source) Int63() int64 { return int64(r.Uint64() >> 1) }

func (r *source) float() float64 { return float64(r.Uint64()>>11) / (1 << 53) }

func (r *source) pick(from []int) int { return from[r.Uint64()%uint64(len(from))] }

// tripSource gives every trip of every car its own random numbers. Whatever
// happens on the way, a car's tenth trip wants the same things in every run
// with the same seed, so runs can be compared.
func tripSource(seed uint64, car, trip int) source {
	base := source{seed}
	return source{base.Uint64() ^ uint64(car)<<32 ^ uint64(trip)}
}
