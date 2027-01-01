package server

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"backend/internal/city"
	"backend/internal/geom"
	"backend/internal/sim"
)

func clientFrame(payload []byte) []byte {
	mask := []byte{1, 2, 3, 4}
	out := append([]byte{0x81, 0x80 | byte(len(payload))}, mask...)
	for i, b := range payload {
		out = append(out, b^mask[i%4])
	}
	return out
}

func TestReadMessage(t *testing.T) {
	m, err := readMessage(bufio.NewReader(bytes.NewReader(clientFrame([]byte(`{"type":"speed","value":4}`)))))
	if err != nil || string(m.payload) != `{"type":"speed","value":4}` {
		t.Fatalf("got %q, %v", m.payload, err)
	}
	huge := []byte{0x81, 0xFF, 0, 0, 0, 0, 0x7F, 0, 0, 0}
	if _, err := readMessage(bufio.NewReader(bytes.NewReader(huge))); err == nil {
		t.Fatal("accepted an oversized frame")
	}
	if _, err := readMessage(bufio.NewReader(bytes.NewReader([]byte{0x81, 0x01, 'x'}))); err == nil {
		t.Fatal("accepted an unmasked frame")
	}
}

func TestEncodeFrame(t *testing.T) {
	f := sim.Frame{Step: 9, Lights: []sim.LightView{{Phase: 1, Light: sim.Green}},
		Cars: []sim.CarView{{Pos: geom.Vec{X: -812.4, Y: 600, Z: 8}, Heading: -math.Pi / 2, Flags: sim.FlagBraking}}}
	b := encodeFrame(1, f).payload
	if len(b) != 9+1+13 || b[8] != 1 || b[9] != 1<<2|2 {
		t.Fatalf("unexpected layout %v", b)
	}
	car := b[10:]
	if x := math.Float32frombits(binary.LittleEndian.Uint32(car)); x != -812.4 {
		t.Errorf("x = %v", x)
	}
	if h := binary.LittleEndian.Uint16(car[10:]); h != 49152 {
		t.Errorf("heading = %d", h)
	}
}

// Commands come from the network, so bad ones must change nothing.
func TestCommands(t *testing.T) {
	world := city.Build()
	srv := New(world, sim.New(world, 50, 1))
	c := newClient(nil)
	for _, raw := range []string{`{`, `{"type":"speed","value":3}`, `{"type":"nope"}`, `{"type":"watch","value":99999}`, `{"type":"watchLight","value":99999}`, `{"type":"watchLight","value":-7}`} {
		srv.handle(c, []byte(raw))
	}
	if srv.speed.Load() != 1 || srv.sim.CarCount() != 50 {
		t.Fatal("an invalid command changed the simulation")
	}
	srv.handle(c, []byte(`{"type":"cars","value":999999}`))
	if n := srv.sim.CarCount(); n != sim.MaxCars {
		t.Fatalf("car count = %d", n)
	}
	srv.sim.Advance(600)
	for id := range 50 {
		if _, ok := srv.sim.Detail(id); !ok {
			t.Fatalf("no detail for car %d", id)
		}
	}
}

func TestFutures(t *testing.T) {
	world := city.Build()
	srv := New(world, sim.New(world, 50, 1))
	c := newClient(nil)
	do := func(raw string) { srv.handle(c, []byte(raw)) }

	do(`{"type":"splitClose","value":-4}`)
	if srv.other != nil {
		t.Fatal("split over a street that doesn't exist")
	}
	do(`{"type":"rain","value":1}`)
	do(`{"type":"splitClose","value":40}`)
	if srv.other == nil || srv.change.Kind != "close" {
		t.Fatal("closing a street didn't split the future")
	}
	if !srv.other.Rain() {
		t.Fatal("the copy is dry")
	}
	do(`{"type":"rain","value":0}`)
	do(`{"type":"rush","value":1}`)
	if srv.other == nil || !srv.sim.Rush() || !srv.other.Rush() {
		t.Fatal("the rush hour must start in both futures")
	}
	do(`{"type":"rush","value":0}`)
	if srv.other == nil || srv.sim.Rain() || srv.other.Rain() {
		t.Fatal("the two futures must share the weather, and it must not end the comparison")
	}
	if srv.sim.Crashes() != 0 || srv.other.Crashes() != 0 {
		t.Fatal("random crashes would decide the comparison")
	}
	do(`{"type":"keep","value":0}`)
	if srv.other != nil || srv.sim.Navigation() != sim.DefaultNavigation {
		t.Fatal("couldn't go back to one future")
	}
	if srv.sim.Crashes() != defaultCrashes {
		t.Fatal("no crashes after the comparison")
	}
}

func TestLearnedLights(t *testing.T) {
	world := city.Build()
	srv := New(world, sim.New(world, 50, 1))
	c := newClient(nil)
	do := func(raw string) { srv.handle(c, []byte(raw)) }

	do(`{"type":"splitLights","value":7}`)
	if srv.other != nil {
		t.Fatal("split over lights that don't exist")
	}
	do(`{"type":"splitLights","value":1}`)
	if srv.other == nil || !srv.other.LearnedLights() || srv.sim.LearnedLights() {
		t.Fatal("only the second future should have learned lights")
	}
	for _, s := range srv.futures() {
		s.Advance(6000)
		if got := s.Stats(); got.Trips <= srv.change.Trips || got.Waited <= srv.change.Waited {
			t.Fatalf("nothing counted since the split: %+v", got)
		}
	}
	do(`{"type":"keep","value":1}`)
	do(`{"type":"restart"}`)
	if !srv.sim.LearnedLights() {
		t.Fatal("the learned lights weren't kept")
	}
	do(`{"type":"splitLights","value":0}`)
	if srv.other == nil || srv.other.LearnedLights() {
		t.Fatal("couldn't compare with the timer again")
	}

	do(`{"type":"lights","value":7}`)
	if srv.other == nil || !srv.sim.LearnedLights() {
		t.Fatal("lights that don't exist changed something")
	}
	do(`{"type":"lights","value":0}`)
	if srv.other != nil || srv.sim.LearnedLights() {
		t.Fatal("couldn't switch to the timer")
	}
	do(`{"type":"lights","value":1}`)
	if srv.other != nil || !srv.sim.LearnedLights() {
		t.Fatal("couldn't switch the learned lights on")
	}
}

func TestWatchLight(t *testing.T) {
	world := city.Build()
	srv := New(world, sim.New(world, 50, 1))
	c := newClient(nil)
	for id, node := range world.Nodes {
		srv.handle(c, []byte(fmt.Sprintf(`{"type":"watchLight","value":%d}`, id)))
		if got := len(c.send) == 1; got != node.Signal {
			t.Fatalf("junction %d: sent %v, has a light %v", id, got, node.Signal)
		}
		if len(c.send) > 0 {
			if m := <-c.send; !bytes.Contains(m.payload, []byte(`"type":"junction"`)) {
				t.Fatalf("got %s", m.payload)
			}
		}
	}
}

func TestSearch(t *testing.T) {
	world := city.Build()
	srv := New(world, sim.New(world, 50, 1))
	c := newClient(nil)
	for raw, want := range map[string]string{
		`{"type":"search","value":3,"goal":200}`:   `"method":"dfs"`,
		`{"type":"search","value":3,"goal":3}`:     `"notice"`,
		`{"type":"search","value":-1,"goal":9999}`: `"notice"`,
	} {
		srv.handle(c, []byte(raw))
		if m := <-c.send; !bytes.Contains(m.payload, []byte(want)) {
			t.Errorf("%s: got %.200s", raw, m.payload)
		}
	}
}

func TestCloseAndReopen(t *testing.T) {
	world := city.Build()
	srv := New(world, sim.New(world, 50, 1))
	c := newClient(nil)
	srv.handle(c, []byte(`{"type":"close","value":99999}`))
	srv.handle(c, []byte(`{"type":"close","value":40,"after":-5,"lasting":600}`))
	got := srv.sim.Stats().Closures
	if len(got) != 1 || got[0].State == sim.Planned || got[0].Ends != 600 {
		t.Fatalf("closures: %+v", got)
	}
	srv.handle(c, []byte(fmt.Sprintf(`{"type":"reopen","value":%d}`, got[0].ID)))
	if left := srv.sim.Stats().Closures; len(left) != 0 {
		t.Fatalf("still closed: %+v", left)
	}
}

func TestTrainingIsCompared(t *testing.T) {
	c := city.Build()
	srv := New(c, sim.New(c, 50, 1))
	cl := newClient(nil)
	srv.handle(cl, []byte(`{"type":"splitTraining"}`))
	if srv.other == nil || srv.change.Kind != "training" || !srv.sim.LearnedLights() || !srv.other.LearnedLights() {
		t.Fatal("both sides should run on the network, before and after its training")
	}
}
