# DriveAround backend

Simulates the traffic of a small city and streams it to browsers. Go standard library only.
Part of [DriveAround](https://github.com/igor-eremn/drive_around).

```bash
go run .
```

It listens on port 8080: `/ws` is the WebSocket and `/health` answers `ok`. Set `CARS` (1 to 2000)
to change the starting number of cars from 2000, and `SEED` for different traffic:

```bash
CARS=500 SEED=7 go run .
```

To compare ways to control the traffic lights, without a browser (about a minute on a 10-core Mac):

```bash
go run ./cmd/bench
```

Add `-rain` for wet roads, `-rush` to measure the rush hour, or `-tune` to compare settings on the training seeds instead.

## Learning traffic lights

> **Status, 31 December 2026: in the fifth final test it waits less than both opponents, from 300 to
> 2,000 cars.** In the app: the *Smart lights* button, and *Compare*. Videos: [the first run](https://github.com/igor-eremn/drive_around/blob/main/docs/first-training.mp4),
> [what went wrong with longer runs](https://github.com/igor-eremn/drive_around/blob/main/docs/training-progress.mp4), [the road sensor test](https://github.com/igor-eremn/drive_around/blob/main/docs/road-sensors.mp4).
> There is a [three-minute video](https://github.com/igor-eremn/drive_around/blob/main/docs/learning-lights.mp4)
> about this section, made just before the network was built.

**The problem.** With 2,000 cars, about half of the drivers are standing still. A timer gives both streets
the same green, even when one is empty and the other has a long queue.

![A junction with waiting cars, the 25 numbers the light sees, the network, and the cheaper of two choices](https://raw.githubusercontent.com/igor-eremn/drive_around/main/docs/images/drawing-light.svg)

**The idea.** Once a second, every traffic light answers one question: *keep this green, or switch?* A small
neural network learns to answer it from experience. Nobody writes the rule by hand.

```mermaid
flowchart LR
  A["What the light sees<br/>25 numbers"] --> B["Network<br/>32 cells in the middle"]
  B --> C["Expected cost of keeping"]
  B --> D["Expected cost of switching"]
  C --> E{"Which is<br/>cheaper?"}
  D --> E
  E --> F["Safety rules<br/>5 to 60 s green, yellow, all red"]
  F --> G["The light"]
```

### 1. What goes in

A light sees only its own junction. For each of up to four streets it gets six numbers:

| Number | Why it matters |
|---|---|
| Is there a street? | Some junctions have only three |
| Cars within 80 m, per lane | How much is coming |
| Cars standing still | How much is waiting now |
| How long the longest one has waited | So nobody is forgotten |
| How full the road ahead is | Green is wasted if nobody can leave |
| How many lanes it has | A full wide street holds more cars than a full narrow one |

4 × 6 = 24, plus how long this green has lasted: **25 numbers**.

### 2. What the network does

It is arithmetic, nothing more. Each of the 32 cells in the middle multiplies all 25 inputs by its own
*weights*, adds them up, and passes the sum on if it is above zero. The two outputs do the same with the
32 cells. A large weight means "this matters".

25 × 32 + 32 for the middle, and 32 × 2 + 2 for the outputs, make **898 numbers to learn**. That is the
whole network. An answer takes about 860 multiplications.

### 3. What comes out

Two guesses: what keeping will cost, and what switching will cost. *Cost* counts, every second, how much
slower than usual each car near the junction drives, up to a full point when it stands, plus extra for a very long wait. The light picks the cheaper choice.

One case is not left to the network: if only one street has cars nearby, a plain rule gives it green. If nobody is near,
the street where a car arrives within 10 seconds gets it, so that car needn't brake. Networks alone sometimes got
this wrong, which cost the most on quiet streets.

### 4. How it learns

The weights start random, so the first choices are bad. Then, over and over:

1. **Guess** what a choice will cost.
2. **Watch** what it really costs in the simulation.
3. **Compare** the two.
4. **Adjust** every weight a little, so that the next guess is closer.

This method is called *Q-learning*. Three details make it work:

- **Trying things.** Sometimes it picks at random during training, or it would never discover anything better.
- **Memory.** It learns from a random mix of past moments, not only from the last one.
- **Looking ahead.** A choice also changes what comes later, so its cost includes the network's own guess
  for the next moment. A slowly changing copy makes that guess, to keep the target steady.

All 133 lights share one network, so each learns from all the others.

### 5. Where it lives

Everything stays in this repository, in plain Go, without a machine learning library.

```mermaid
flowchart LR
  T["cmd/train<br/>many cities, no graphics"] -- "writes" --> W["one JSON file<br/>898 numbers"]
  W -- "loaded by" --> S["the server"]
  W -- "tested by" --> B["cmd/bench"]
```

| Part | Where | State |
|---|---|---|
| Interface every controller answers to | `internal/sim/signal.go`, `Controller` | Exists |
| Timer and max-pressure, the opponents | `internal/sim/signal.go` | Exist |
| Benchmark | `cmd/bench` | Exists |
| Network, learning step and memory | `internal/learn` | Exists |
| What a light sees, and what a choice cost | `internal/sim/learned.go` | Exists |
| Training program | `cmd/train` | Exists |
| The trained network, part of the program | `internal/learn/trained.json` | Exists |
| Learned lights in the app | `internal/server`, `lights` and `splitLights` | Exists |

You start training by hand, with the laptop plugged in. The server never trains.

```bash
go run ./cmd/train                      # saves the best network in lights.json
go run ./cmd/bench -lights lights.json  # compares it with the timer and max-pressure
```

Every round, one city on almost every processor core runs for a minute, and then the network takes 500 lessons. Every 25
rounds it is checked on training seeds and saved if it is the best so far, so stopping early loses little.
`-rounds 0` only checks and saves the random starting network, which waits far longer than
the timer, as it should.

### 6. What it can't do

Yellow, the pause with all lights red, and the shortest and longest green are enforced by the simulation, for
every controller. A badly trained network makes traffic slow, but never unsafe.

### 7. Does it work?

Average wait per trip, on 10 random seeds that are never used for training:

| Cars | Tuned timer | Max-pressure | Learned |
|---|---|---|---|
| 300 | 39 s | 15 s | **15 s** |
| 1,000 | 127 s | 99 s | **86 s** |
| 1,500 | 188 s | 153 s | **140 s** |
| 2,000 | 237 s | 200 s | **185 s** |

It beats the timer everywhere, and max-pressure clearly from 1,000 cars on. With 2,000 cars
the worst wait is slightly higher than with the timer, 1,246 s against 1,167. Telling each light what its neighbours are about to send
was tried in six trainings and did not help.

In rain, which it never practised on, it stays ahead: 197 s against 243 s for the timer with 2,000 cars, and 19% more trips. In a rush hour, also new to it, everyone is at work after 20 minutes instead of 25.
The [full plan](https://github.com/igor-eremn/drive_around/blob/main/docs/learning-lights.md) has the training
setup, the checks and the limits.

## Packages

Each package only uses the ones above it.

```mermaid
flowchart LR
  geom --> city --> route --> sim
  learn --> sim --> server
```

One simulation step, ten times per simulated second:

```mermaid
flowchart LR
  A["Lights<br/>keep or switch"] --> B["Crashes<br/>send help"] --> C["Lanes<br/>change, let others in"] --> D["Junctions<br/>claim a way across"] --> E["Speed<br/>of every car"] --> F["Move<br/>everyone at once"]
```

| Package | Job |
|---|---|
| `internal/geom` | Points, headings, and paths sampled by distance |
| `internal/city` | Builds the static world: roads, lanes, junctions, parking, bus stops, buildings |
| `internal/route` | A\* over the road network. Also Dijkstra, BFS and DFS, to compare them step by step |
| `internal/learn` | The neural network and its learning step. Knows nothing about traffic |
| `internal/sim` | Moves the cars: following, lane changes, junctions, signals, trips, bus lines. `jam.go` finds where a queue starts, `aside.go` lets drivers make room for sirens, `signal.go` holds the light controllers, `learned.go` connects them to the network, `junction.go` explains what a light decides, `measure.go` sums up a run, `closure.go` closes and reopens streets, `weather.go` makes the roads wet, `rush.go` sends everyone to work and home, `crash.go` causes crashes and sends help, `future.go` copies the city |
| `internal/server` | Clock, message encoding, WebSocket |

To change the city, edit the tables at the top of [internal/city/plan.go](internal/city/plan.go):
streets, missing blocks, ramps, and the curve that bends the grid.

## Tests

```bash
go vet ./... && go test ./...
```

They check that every lane leads somewhere and every street can be reached, that A\* finds the
fastest route, that Dijkstra agrees with it and BFS uses the fewest links, that no two cars overlap, not even while they change lanes, or cross paths in a junction,
that every kind of vehicle finishes trips, that a copied city goes on
identically, that scheduled closures empty the street, keep it empty and never cut the city apart, that jams lead to a real cause, that hardly any driver circles around a block, that help reaches crashes, that sirens get past others without touching them, that cars keep their distance when it suddenly rains in full traffic, that everyone gets to work and home in the rush hour, that no light controller can break the safety rules, that
stopped cars never block a junction, that nobody waits forever for a gap, that sidewalks stay clear, that malformed network input is rejected, and that
the learning step is right: it matches a numerical check of every weight, and solves a small made-up problem
with a known answer.

`extractions/` holds notes from the first, tile-based version. They are history, not documentation.
