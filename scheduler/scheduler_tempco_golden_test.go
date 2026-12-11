package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/protocol/legacy"
	"github.com/hatstand/shinywaffle/protocol/tempco"
	"github.com/hatstand/shinywaffle/radiotest"
)

// TestGoldenSchedulerTempco records a Tempco zone and a legacy zone sharing
// the radio: the Tempco register profile going on, a Tempco command, the
// profile coming off again for a legacy command, and back.
func TestGoldenSchedulerTempco(t *testing.T) {
	rec := radiotest.Install(t)
	c := shinywaffle.NewCC1101(nil)
	s := New(&c, rec.Clock(), shinywaffle.BaseRegisters())
	done := make(chan string, 10)
	s.OnSent(func(zone string, _ protocol.Command) { done <- zone })
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { s.Run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()

	wait := func() {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("command never sent")
		}
	}

	tc := tempco.Protocol{
		Remote: [4]byte{0xd0, 0x30, 0x53, 0x2d},
		Now:    func() time.Time { return time.Date(2026, 12, 11, 18, 30, 5, 0, time.UTC) },
	}
	bedroom := Zone{Name: "Bedroom", Protocol: tc, Addresses: [][]byte{{0xd0, 0xe4, 0xb0, 0x09}}}
	room := float32(18.5)

	rec.Mark("Bedroom (tempco) comfort 20, room 18.5")
	s.Set(bedroom, protocol.Command{Mode: protocol.Comfort, Comfort: 20, Eco: 17, Frost: 10, RoomTemp: &room})
	wait()
	rec.Mark("Study (legacy) on")
	s.Set(Zone{Name: "Study", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2e, 0x04}}},
		protocol.Command{Mode: protocol.Comfort, Comfort: 30, Eco: 30, Frost: 10})
	wait()
	rec.Mark("Bedroom (tempco) frost, radiator's own sensor")
	s.Set(bedroom, protocol.Command{Mode: protocol.Frost, Comfort: 20, Eco: 17, Frost: 10})
	wait()
	radiotest.Golden(t, "scheduler_tempco", rec.Transcript())
}
