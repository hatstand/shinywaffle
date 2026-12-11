// Package radiotest records every interaction between shinywaffle and the
// radio hardware (SPI transfers, GPIO pin use and deliberate delays) as a
// text transcript, and compares transcripts with golden files. It lets
// refactors prove that the radio is configured, and packets are sent,
// byte-for-byte the same as before.
//
// After an intended change, rewrite the golden files with:
//
//	go test . ./control ./pair -update
//
// The -update flag only exists in packages that import radiotest, so
// `go test ./... -update` fails in the others.
package radiotest

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle"
	"github.com/jonboulle/clockwork"
	"github.com/kidoman/embd"
)

var update = flag.Bool("update", false, "rewrite radiotest golden files with the current transcript")

// Recorder is a fake SPI bus, GPIO and clock that logs everything it is asked
// to do.
type Recorder struct {
	mu     sync.Mutex
	events []string
	clock  *recordingClock
}

// Install replaces shinywaffle's hardware with a new Recorder for the rest of
// the test.
func Install(t *testing.T) *Recorder {
	t.Helper()
	r := &Recorder{}
	restore := shinywaffle.SetHardwareForTest(r.hardware())
	t.Cleanup(restore)
	return r
}

func (r *Recorder) log(format string, args ...interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, fmt.Sprintf(format, args...))
}

// Mark adds a label to the transcript, to show which step of a test the
// following events belong to.
func (r *Recorder) Mark(label string) {
	r.log("--- %s", label)
}

// Transcript returns the events so far, one per line.
func (r *Recorder) Transcript() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.events, "\n") + "\n"
}

func (r *Recorder) hardware() shinywaffle.Hardware {
	return shinywaffle.Hardware{
		InitSPI:   func() error { r.log("spi init"); return nil },
		InitGPIO:  func() error { r.log("gpio init"); return nil },
		CloseSPI:  func() error { r.log("spi close"); return nil },
		CloseGPIO: func() error { r.log("gpio close"); return nil },
		NewSPIBus: func(mode, channel byte, speed, bpw, delay int) embd.SPIBus {
			r.log("spi open mode=%d channel=%d speed=%dHz bits=%d delay=%d", mode, channel, speed, bpw, delay)
			return &bus{r: r}
		},
		NewPin: func(key interface{}) (embd.DigitalPin, error) {
			r.log("pin %v open", key)
			return &pin{r: r, key: key}, nil
		},
		Clock: r.Clock(),
	}
}

// Golden compares got with testdata/<name>.golden in the calling test's
// package, or rewrites that file when the test runs with -update.
func Golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden file (run with -update to create it): %v", err)
	}
	if string(want) == got {
		return
	}
	wl := strings.Split(string(want), "\n")
	gl := strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			t.Fatalf("%s differs from the recorded hardware transcript at line %d\n want: %s\n  got: %s\n(run with -update only if the change is intended)", path, i+1, w, g)
		}
	}
}

// bus is a fake SPI bus. Replies are all zero except the chip identity
// registers, which report a CC1101 so the self test passes.
type bus struct {
	r *Recorder
}

func (b *bus) TransferAndReceiveData(data []byte) error {
	b.r.log("spi %s  # %s", hexBytes(data), Describe(data))
	header := data[0]
	for i := range data {
		data[i] = 0
	}
	if len(data) == 2 {
		switch header {
		case 0xf1: // VERSION
			data[1] = 0x14
		case 0xf0: // PARTNUM
			data[1] = 0x00
		}
	}
	return nil
}

func (b *bus) TransferAndReceiveByte(d byte) (byte, error) {
	b.r.log("spi byte %02x", d)
	return 0, nil
}

func (b *bus) ReceiveData(n int) ([]byte, error) {
	b.r.log("spi receive %d", n)
	return make([]byte, n), nil
}

func (b *bus) ReceiveByte() (byte, error) {
	b.r.log("spi receive byte")
	return 0, nil
}

func (b *bus) Write(data []byte) (int, error) {
	b.r.log("spi write %s", hexBytes(data))
	return len(data), nil
}

func (b *bus) Close() error {
	b.r.log("spi bus close")
	return nil
}

// pin is a fake GPIO pin. A falling-edge watch fires at once, which is what
// the CC1101 does on GDO2 when a packet has been sent; other watches never
// fire.
type pin struct {
	r   *Recorder
	key interface{}
}

func (p *pin) N() int { return 0 }

func (p *pin) Write(v int) error { p.r.log("pin %v write %d", p.key, v); return nil }

func (p *pin) Read() (int, error) { p.r.log("pin %v read", p.key); return 0, nil }

func (p *pin) TimePulse(state int) (time.Duration, error) {
	p.r.log("pin %v time pulse %d", p.key, state)
	return 0, nil
}

func (p *pin) SetDirection(dir embd.Direction) error {
	d := "in"
	if dir == embd.Out {
		d = "out"
	}
	p.r.log("pin %v direction %s", p.key, d)
	return nil
}

func (p *pin) ActiveLow(b bool) error { p.r.log("pin %v active low %v", p.key, b); return nil }
func (p *pin) PullUp() error          { p.r.log("pin %v pull up", p.key); return nil }
func (p *pin) PullDown() error        { p.r.log("pin %v pull down", p.key); return nil }
func (p *pin) Close() error           { p.r.log("pin %v close", p.key); return nil }

func (p *pin) Watch(edge embd.Edge, handler func(embd.DigitalPin)) error {
	p.r.log("pin %v watch %s", p.key, edge)
	if edge == embd.EdgeFalling {
		go handler(p)
	}
	return nil
}

func (p *pin) StopWatching() error {
	p.r.log("pin %v stop watching", p.key)
	return nil
}

func hexBytes(data []byte) string {
	parts := make([]string, len(data))
	for i, b := range data {
		parts[i] = fmt.Sprintf("%02x", b)
	}
	return strings.Join(parts, " ")
}

// Clock returns a fake clock whose Sleep records the delay in the transcript
// and advances fake time instead of waiting. Everything else is a
// clockwork.FakeClock. Use it to replace clocks outside the shinywaffle
// package, such as in commands.
func (r *Recorder) Clock() clockwork.Clock {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clock == nil {
		r.clock = &recordingClock{FakeClock: clockwork.NewFakeClock(), r: r}
	}
	return r.clock
}

type recordingClock struct {
	*clockwork.FakeClock
	r *Recorder
}

func (c *recordingClock) Sleep(d time.Duration) {
	c.r.log("sleep %v", d)
	c.Advance(d)
}

// FakeClock returns the clockwork.FakeClock behind Clock, for tests that
// need to advance time or wait for timers.
func (r *Recorder) FakeClock() *clockwork.FakeClock {
	r.Clock()
	return r.clock.FakeClock
}
