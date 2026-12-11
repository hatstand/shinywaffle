package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/protocol/legacy"
	"github.com/hatstand/shinywaffle/radio"
	"github.com/jonboulle/clockwork"
)

// fakeTx logs Configure and Send calls with the fake time they happened.
type fakeTx struct {
	clock *clockwork.FakeClock
	start time.Time
	mu    sync.Mutex
	log   []string
}

func (f *fakeTx) add(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fmt.Sprintf("%v %s", f.clock.Since(f.start), s))
}

func (f *fakeTx) Configure(regs []radio.Reg) error {
	var parts []string
	for _, r := range regs {
		parts = append(parts, fmt.Sprintf("%02x=%02x", r.Addr, r.Val))
	}
	f.add("configure " + strings.Join(parts, " "))
	return nil
}

func (f *fakeTx) Send(p []byte) error {
	f.add(fmt.Sprintf("send %x", p))
	return nil
}

func (f *fakeTx) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.log
	f.log = nil
	return out
}

// otherProtocol is a stand-in for a second radiator family with its own
// register profile, two frames per command and a 4 minute refresh.
type otherProtocol struct{}

func (otherProtocol) Name() string { return "other" }
func (otherProtocol) RadioProfile() []radio.Reg {
	return []radio.Reg{{Addr: 0x10, Val: 0x8b}, {Addr: 0x11, Val: 0x83}}
}
func (otherProtocol) Encode(addr []byte, c protocol.Command) ([]protocol.Frame, error) {
	return []protocol.Frame{
		{Payload: append([]byte{0xaa}, addr...), After: 500 * time.Millisecond},
		{Payload: append([]byte{0xbb}, addr...)},
	}, nil
}
func (otherProtocol) PairingFrames([]byte) ([]protocol.Frame, error) { return nil, nil }
func (otherProtocol) Capabilities() protocol.Caps {
	return protocol.Caps{Repeats: 1, Refresh: 4 * time.Minute}
}

var base = []radio.Reg{{Addr: 0x10, Val: 0xf5}, {Addr: 0x11, Val: 0x83}, {Addr: 0x12, Val: 0x03}}

var sentCh chan string

func start(t *testing.T) (*Scheduler, *fakeTx, *clockwork.FakeClock) {
	t.Helper()
	clock := clockwork.NewFakeClock()
	tx := &fakeTx{clock: clock, start: clock.Now()}
	s := New(tx, clock, base)
	sentCh = make(chan string, 100)
	s.OnSent(func(zone string, _ protocol.Command) { sentCh <- zone })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return s, tx, clock
}

// sent waits until the scheduler reports a zone's command as sent.
func sent(t *testing.T, zone string) {
	t.Helper()
	select {
	case z := <-sentCh:
		if z != zone {
			t.Fatalf("sent %q, want %q", z, zone)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%q was never sent", zone)
	}
}

// idle waits until the scheduler is blocked on exactly one timer or sleep.
func idle(t *testing.T, clock *clockwork.FakeClock) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := clock.BlockUntilContext(ctx, 1); err != nil {
		t.Fatalf("scheduler never went idle: %v", err)
	}
}

func check(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

var living = Zone{Name: "Living Room", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2b, 0xdb}, {0x2b, 0xdc}}}

func TestSetSendsRepeatsToEveryRadiator(t *testing.T) {
	s, tx, _ := start(t)
	if err := s.Set(living, protocol.Command{Mode: protocol.Comfort, Comfort: 21, Eco: 17, Frost: 10}); err != nil {
		t.Fatal(err)
	}
	sent(t, "Living Room")
	check(t, tx.take(),
		"0s send 57160a2bdb052a2214",
		"0s send 57160a2bdb052a2214",
		"0s send 57160a2bdb052a2214",
		"0s send 57160a2bdc052a2214",
		"0s send 57160a2bdc052a2214",
		"0s send 57160a2bdc052a2214",
	)
}

func TestRefreshResendsLastCommand(t *testing.T) {
	s, tx, clock := start(t)
	study := Zone{Name: "Study", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2e, 0x04}}}
	s.Set(study, protocol.Command{Mode: protocol.Frost, Comfort: 30, Eco: 30, Frost: 10})
	sent(t, "Study")
	tx.take()

	idle(t, clock)
	clock.Advance(59 * time.Second)
	idle(t, clock)
	check(t, tx.take())

	idle(t, clock)
	clock.Advance(time.Second)
	sent(t, "Study")
	check(t, tx.take(),
		"1m0s send 57160a2e04093c3c14",
		"1m0s send 57160a2e04093c3c14",
		"1m0s send 57160a2e04093c3c14",
	)
}

func TestLatestCommandWins(t *testing.T) {
	s, tx, clock := start(t)
	study := Zone{Name: "Study", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2e, 0x04}}}
	s.Set(study, protocol.Command{Mode: protocol.Frost, Comfort: 30, Eco: 30, Frost: 10})
	sent(t, "Study")
	tx.take()
	s.Set(study, protocol.Command{Mode: protocol.Comfort, Comfort: 30, Eco: 30, Frost: 10})
	sent(t, "Study")
	tx.take()
	idle(t, clock)
	clock.Advance(time.Minute)
	sent(t, "Study")
	got := tx.take()
	if len(got) != 3 || !strings.HasSuffix(got[0], "57160a2e04053c3c14") {
		t.Errorf("refresh sent %v, want the comfort command 3 times", got)
	}
}

func TestResend(t *testing.T) {
	s, tx, _ := start(t)
	study := Zone{Name: "Study", Protocol: legacy.Protocol{}, Addresses: [][]byte{{0x2e, 0x04}}}
	if err := s.Resend("Study"); err == nil {
		t.Error("Resend of an unknown zone succeeded")
	}
	s.Set(study, protocol.Command{Mode: protocol.Frost, Comfort: 30, Eco: 30, Frost: 10})
	sent(t, "Study")
	tx.take()
	s.Resend("Study")
	sent(t, "Study")
	if got := tx.take(); len(got) != 3 {
		t.Errorf("Resend sent %d frames, want 3", len(got))
	}
}

func TestProfilesSwitchAndRestore(t *testing.T) {
	s, tx, clock := start(t)
	other := Zone{Name: "Bedroom", Protocol: otherProtocol{}, Addresses: [][]byte{{1, 2, 3}}}
	s.Set(other, protocol.Command{Mode: protocol.Comfort, Comfort: 19})
	// The 500ms gap between frames is a fake-clock sleep.
	idle(t, clock)
	idle(t, clock)
	clock.Advance(500 * time.Millisecond)
	sent(t, "Bedroom")
	check(t, tx.take(),
		"0s configure 10=8b 11=83",
		"0s send aa010203",
		"500ms send bb010203",
	)

	s.Set(living, protocol.Command{Mode: protocol.Frost, Comfort: 30, Eco: 30, Frost: 10})
	sent(t, "Living Room")
	got := tx.take()
	check(t, got[:2],
		"500ms configure 10=f5 11=83",
		"500ms send 57160a2bdb093c3c14",
	)
}

func TestSetRejectsBadAddress(t *testing.T) {
	s, _, _ := start(t)
	bad := Zone{Name: "Bad", Protocol: legacy.Protocol{}, Addresses: [][]byte{{1, 2, 3}}}
	if err := s.Set(bad, protocol.Command{}); err == nil {
		t.Error("3-byte legacy address accepted")
	}
}
