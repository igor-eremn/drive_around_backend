package sim

// Kind is a vehicle body type. The client draws one model per kind.
type Kind uint8

type kindSpec struct {
	length float64
	accel  float64 // m/s²
	pace   float64 // share of the speed limit this driver aims for
	share  int     // out of 10
}

var kinds = []kindSpec{
	{length: 4.4, accel: 2.4, pace: 1.00, share: 4}, // sedan
	{length: 4.7, accel: 2.1, pace: 0.97, share: 3}, // SUV
	{length: 5.2, accel: 1.9, pace: 0.95, share: 2}, // van
	{length: 6.8, accel: 1.4, pace: 0.86, share: 1}, // truck
}

type State uint8

const (
	Parked State = iota
	Driving
)

// car is one vehicle. s is the position of its front bumper along its lane.
type car struct {
	id   int
	kind Kind
	pace float64

	state State
	lane  int
	s     float64
	v     float64
	acc   float64

	// Sideways distance from the lane center, positive to the right, and how
	// fast it is changing.
	side, sideSpeed float64
	laneCooldown    float64

	route     []int // links still to drive, starting with the current one
	connector int   // junction path this car may enter, or none
	leaving   int   // junction path its tail may still be on, or none
	spot      int   // parking place it is in or heading for

	dwell, dwellTotal float64
	waited            float64 // standing still on this trip
	held              float64 // standing still without a break
	braking           bool
	signalling        int8 // -1 left, 1 right
}

const none = -1

func (c *car) length() float64 { return kinds[c.kind].length }
func (c *car) tail() float64   { return c.s - c.length() }
