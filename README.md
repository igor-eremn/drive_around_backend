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

Add `-tune` to compare settings on the training seeds instead.

## Packages

Each package only uses the ones above it.

| Package | Job |
|---|---|
| `internal/geom` | Points, headings, and paths sampled by distance |
| `internal/city` | Builds the static world: roads, lanes, junctions, parking, bus stops, buildings |
| `internal/route` | A\* over the road network |
| `internal/sim` | Moves the cars: following, lane changes, junctions, signals, trips, bus lines. `jam.go` finds where a queue starts, `signal.go` holds the light controllers, `measure.go` sums up a run, `closure.go` closes and reopens streets, `future.go` copies the city |
| `internal/server` | Clock, message encoding, WebSocket |

To change the city, edit the tables at the top of [internal/city/plan.go](internal/city/plan.go):
streets, missing blocks, ramps, and the curve that bends the grid.

## Tests

```bash
go vet ./... && go test ./...
```

They check that every lane leads somewhere and every street can be reached, that A\* finds the
fastest route, that no two cars overlap or cross paths in a junction during 20 simulated minutes,
that every kind of vehicle finishes trips, that a copied city goes on
identically, that scheduled closures empty the street, keep it empty and never cut the city apart, that jams lead to a real cause, that no light controller can break the safety rules, that
stopped cars never block a junction, that sidewalks stay clear, and that malformed network input is rejected.

`extractions/` holds notes from the first, tile-based version. They are history, not documentation.
