package sim

import "backend/internal/city"

// Kind is a vehicle body type. The client draws one model per kind.
type Kind uint8

type kindSpec struct {
	length float64
	accel  float64 // m/s²
	pace   float64 // share of the speed limit this driver aims for
	share  int     // out of 100
	// Seconds parked: at least dwell, plus up to spread.
	dwell, spread float64
}

const (
	Sedan Kind = iota
	SUV
	Van
	Truck
	Hatchback
	Pickup
	Sports
	Taxi
	Motorbike
	Bus
	Ambulance
	Police
)

// The client draws these in the same order, with the same lengths.
var kinds = []kindSpec{
	Sedan:     {length: 4.4, accel: 2.4, pace: 1.00, share: 22, dwell: 8, spread: 25},
	SUV:       {length: 4.7, accel: 2.1, pace: 0.97, share: 18, dwell: 8, spread: 25},
	Van:       {length: 5.2, accel: 1.9, pace: 0.95, share: 10, dwell: 8, spread: 25},
	Truck:     {length: 6.8, accel: 1.4, pace: 0.86, share: 7, dwell: 15, spread: 30},
	Hatchback: {length: 3.9, accel: 2.3, pace: 0.98, share: 16, dwell: 8, spread: 25},
	Pickup:    {length: 5.4, accel: 2.0, pace: 0.96, share: 9, dwell: 8, spread: 25},
	Sports:    {length: 4.3, accel: 3.4, pace: 1.10, share: 5, dwell: 8, spread: 25},
	Taxi:      {length: 4.5, accel: 2.4, pace: 1.04, share: 7, dwell: 4, spread: 6},
	Motorbike: {length: 2.2, accel: 3.2, pace: 1.05, share: 4, dwell: 8, spread: 25},
	Bus:       {length: city.BusLength, accel: 1.2, pace: 0.85, share: 2, dwell: 8, spread: 6},
	// Always driving about, a few in every thousand. See kindFor.
	Ambulance: {length: 5.8, accel: 2.4, pace: 1.00, dwell: 4, spread: 4},
	Police:    {length: 4.6, accel: 2.8, pace: 1.00, dwell: 4, spread: 4},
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
	luck float64 // 0 to 100: below the navigation share, it knows the traffic

	finished int    // trips
	random   source // for this trip

	state State
	lane  int
	s     float64
	v     float64
	acc   float64

	// Sideways distance from the lane center, positive to the right, and how
	// fast it is changing.
	side, sideSpeed float64
	laneCooldown    float64
	merging         int  // the lane its route needs, or none
	from            int  // the lane it is changing from and still reaches into, or none
	lets            *car // the merging car it leaves a gap for in this step

	route     []int // links still to drive, starting with the current one
	connector int   // junction path this car may enter, or none
	leaving   int   // junction path its tail may still be on, or none
	spot      int   // parking place it is in or heading for

	garage  bool // that place is in a garage, which has room for everyone
	arrived bool // in this rush hour

	line int // bus line, or none
	stop int // position on the line

	dwell      float64
	waited     float64 // standing still on this trip
	held       float64 // standing still without a break
	braking    bool
	signalling int8 // -1 left, 1 right

	why Reason // what stops it at the junction ahead, if anything
	by  *car   // the car in its way there, if any

	crashed bool
	siren   bool // on its way to a crash, or there

	// See aside.go. Both are set anew in every step.
	aside int8    // makes room for a siren: -1 to the left, 1 to the right
	gap   float64 // where a siren drives between the others, sideways from its lane, or 0
}

const none = -1

func (c *car) length() float64 { return kinds[c.kind].length }
func (c *car) tail() float64   { return c.s - c.length() }
