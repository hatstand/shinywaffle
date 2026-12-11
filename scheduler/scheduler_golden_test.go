package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/protocol/legacy"
	"github.com/hatstand/shinywaffle/radiotest"
)

// TestGoldenScheduler records the scheduler driving a real CC1101 driver:
// start-up, the first command for two zones, then one refresh.
func TestGoldenScheduler(t *testing.T) {
	rec := radiotest.Install(t)
	clock := rec.FakeClock()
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

	rec.Mark("Study on")
	s.Set(Zone{Name: "Study", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2e, 0x04}}},
		protocol.Command{Mode: protocol.Comfort, Comfort: 30, Eco: 30, Frost: 10})
	wait()
	rec.Mark("Hall frost")
	s.Set(Zone{Name: "Hall", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2c, 0x2c}}},
		protocol.Command{Mode: protocol.Frost, Comfort: 30, Eco: 30, Frost: 10})
	wait()

	ctxIdle, cancelIdle := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelIdle()
	if err := clock.BlockUntilContext(ctxIdle, 1); err != nil {
		t.Fatal(err)
	}
	rec.Mark("refresh after 1 minute")
	clock.Advance(time.Minute)
	wait()
	wait()
	radiotest.Golden(t, "scheduler", rec.Transcript())
}
