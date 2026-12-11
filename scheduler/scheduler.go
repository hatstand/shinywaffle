// Package scheduler owns the radio for the Home Assistant bridge. It sends
// each zone's command through the zone's protocol plug-in, switches radio
// register profiles between protocols, repeats commands, and resends every
// zone's last command on the protocol's refresh interval, since one-way
// radiators never confirm anything.
package scheduler

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/radio"
	"github.com/jonboulle/clockwork"
)

// Zone is a group of radiators that always receive the same command.
type Zone struct {
	Name      string
	Protocol  protocol.Protocol
	Addresses [][]byte
}

type zoneState struct {
	zone Zone
	cmd  protocol.Command
	due  time.Time
}

// Scheduler serialises all radio use. Create it with New and run it with
// Run; Set and Resend may be called from any goroutine.
type Scheduler struct {
	tx    radio.Transmitter
	clock clockwork.Clock
	base  map[byte]byte

	mu      sync.Mutex
	zones   map[string]*zoneState
	order   []string
	wake    chan struct{}
	current []radio.Reg // registers changed from base by the current profile
	sent    func(zone string, cmd protocol.Command)
}

// New returns a scheduler that sends through tx. base is the radio's base
// configuration, used to undo a protocol's register profile when switching
// to another protocol.
func New(tx radio.Transmitter, clock clockwork.Clock, base []radio.Reg) *Scheduler {
	b := make(map[byte]byte, len(base))
	for _, r := range base {
		b[r.Addr] = r.Val
	}
	return &Scheduler{
		tx:    tx,
		clock: clock,
		base:  b,
		zones: map[string]*zoneState{},
		wake:  make(chan struct{}, 1),
	}
}

// OnSent registers a function called after each zone's command has been
// sent, for metrics and state reporting. Call it before Run.
func (s *Scheduler) OnSent(f func(zone string, cmd protocol.Command)) {
	s.sent = f
}

// Set records a zone's command and sends it as soon as the radio is free.
func (s *Scheduler) Set(z Zone, cmd protocol.Command) error {
	if len(z.Addresses) == 0 {
		return fmt.Errorf("zone %q has no radiators", z.Name)
	}
	for _, a := range z.Addresses {
		if _, err := z.Protocol.Encode(a, cmd); err != nil {
			return fmt.Errorf("zone %q: %w", z.Name, err)
		}
	}
	s.mu.Lock()
	st, ok := s.zones[z.Name]
	if !ok {
		st = &zoneState{}
		s.zones[z.Name] = st
		s.order = append(s.order, z.Name)
	}
	st.zone = z
	st.cmd = cmd
	st.due = s.clock.Now()
	s.mu.Unlock()
	s.poke()
	return nil
}

// Resend sends a zone's last command again as soon as the radio is free.
func (s *Scheduler) Resend(name string) error {
	s.mu.Lock()
	st, ok := s.zones[name]
	if ok {
		st.due = s.clock.Now()
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("zone %q has no command yet", name)
	}
	s.poke()
	return nil
}

func (s *Scheduler) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run sends due commands until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) {
	for {
		for _, st := range s.takeDue() {
			s.send(st)
		}
		wait, ok := s.untilNext()
		var timer clockwork.Timer
		var fire <-chan time.Time
		if ok {
			timer = s.clock.NewTimer(wait)
			fire = timer.Chan()
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-s.wake:
		case <-fire:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// takeDue returns copies of the zones that are due, in the order they were
// first set, and schedules their next refresh.
func (s *Scheduler) takeDue() []zoneState {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	var due []zoneState
	for _, name := range s.order {
		st := s.zones[name]
		if st.due.After(now) {
			continue
		}
		due = append(due, *st)
		st.due = now.Add(refresh(st.zone.Protocol))
	}
	return due
}

func (s *Scheduler) untilNext() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.zones) == 0 {
		return 0, false
	}
	now := s.clock.Now()
	var next time.Time
	for _, st := range s.zones {
		if next.IsZero() || st.due.Before(next) {
			next = st.due
		}
	}
	if d := next.Sub(now); d > 0 {
		return d, true
	}
	return 0, true
}

func refresh(p protocol.Protocol) time.Duration {
	if r := p.Capabilities().Refresh; r > 0 {
		return r
	}
	return time.Minute
}

func (s *Scheduler) send(st zoneState) {
	p := st.zone.Protocol
	if err := s.useProfile(p.RadioProfile()); err != nil {
		log.Printf("zone %s: switching radio profile for %s: %v", st.zone.Name, p.Name(), err)
		return
	}
	repeats := p.Capabilities().Repeats
	if repeats < 1 {
		repeats = 1
	}
	for _, addr := range st.zone.Addresses {
		frames, err := p.Encode(addr, st.cmd)
		if err != nil {
			log.Printf("zone %s: encoding for %x: %v", st.zone.Name, addr, err)
			continue
		}
		for i := 0; i < repeats; i++ {
			for _, f := range frames {
				if err := s.tx.Send(f.Payload); err != nil {
					log.Printf("zone %s: sending to %x: %v", st.zone.Name, addr, err)
				}
				if f.After > 0 {
					s.clock.Sleep(f.After)
				}
			}
		}
	}
	if s.sent != nil {
		s.sent(st.zone.Name, st.cmd)
	}
}

// useProfile writes the registers needed to go from the current profile to
// want: registers the old profile changed but want doesn't mention go back
// to base, then want's registers are written. Nothing is written when the
// profile is unchanged.
func (s *Scheduler) useProfile(want []radio.Reg) error {
	if sameRegs(s.current, want) {
		return nil
	}
	inWant := map[byte]bool{}
	for _, r := range want {
		inWant[r.Addr] = true
	}
	var writes []radio.Reg
	for _, r := range s.current {
		if inWant[r.Addr] {
			continue
		}
		v, ok := s.base[r.Addr]
		if !ok {
			return fmt.Errorf("no base value to restore register 0x%02x", r.Addr)
		}
		writes = append(writes, radio.Reg{Addr: r.Addr, Val: v})
	}
	writes = append(writes, want...)
	if err := s.tx.Configure(writes); err != nil {
		return err
	}
	s.current = append([]radio.Reg(nil), want...)
	return nil
}

func sameRegs(a, b []radio.Reg) bool {
	if len(a) != len(b) {
		return false
	}
	ab := make([]byte, 0, 2*len(a))
	bb := make([]byte, 0, 2*len(b))
	for i := range a {
		ab = append(ab, a[i].Addr, a[i].Val)
		bb = append(bb, b[i].Addr, b[i].Val)
	}
	return bytes.Equal(ab, bb)
}
