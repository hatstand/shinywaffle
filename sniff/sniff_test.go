package sniff

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle"
)

// fakeRadio delivers one queued packet the first time MARCSTATE is polled,
// then stays in RX.
type fakeRadio struct {
	mu      sync.Mutex
	regs    map[byte]byte
	fifo    []byte
	strobes []byte
}

func (f *fakeRadio) Strobe(a byte) (byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.strobes = append(f.strobes, a)
	return 0, nil
}

func (f *fakeRadio) ReadSingleByte(a byte) (byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch a {
	case shinywaffle.MARCSTATE_STATUS:
		if len(f.fifo) > 0 {
			return shinywaffle.MARCSTATE_IDLE, nil
		}
		return shinywaffle.MARCSTATE_RX, nil
	case shinywaffle.RXBYTES_STATUS:
		return byte(len(f.fifo)), nil
	case shinywaffle.RSSI_STATUS:
		return 0x80, nil // very weak
	}
	return f.regs[a], nil
}

func (f *fakeRadio) WriteSingleByte(a, v byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.regs[a] = v
	return nil
}

func (f *fakeRadio) ReadFIFO(n int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.fifo[:n]
	f.fifo = f.fifo[n:]
	return out, nil
}

func runFake(t *testing.T, p Profile, fifo []byte) string {
	t.Helper()
	f := &fakeRadio{regs: map[byte]byte{}, fifo: fifo}
	var mu sync.Mutex
	var lines []string
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := Run(ctx, f, Config{
		Profile:       p,
		RSSIThreshold: -80,
		PollInterval:  time.Millisecond,
		Logf: func(format string, args ...interface{}) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, fmt.Sprintf(format, args...))
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.regs[shinywaffle.MDMCFG2] != regValue(p, shinywaffle.MDMCFG2) {
		t.Errorf("MDMCFG2 not applied")
	}
	return strings.Join(lines, "\n")
}

func regValue(p Profile, addr byte) byte {
	var v byte
	for _, r := range p.Regs {
		if r.Addr == addr {
			v = r.Val
		}
	}
	return v
}

func TestRunDecodesPacket(t *testing.T) {
	payload := []byte{0x57, 0x16, 0x0a, 0x2e, 0x04, 0x05, 61, 38, 14}
	fifo := append([]byte{9}, payload...)
	fifo = append(fifo, 0x40, 0x80|12) // RSSI, CRC_OK|LQI
	out := runFake(t, Profiles["basic"], fifo)
	if !strings.Contains(out, "packet len=9 crc=OK") || !strings.Contains(out, "addr=2e04 mode=day") {
		t.Fatalf("unexpected output:\n%s", out)
	}
}

func TestRunRawCapture(t *testing.T) {
	payload := []byte{0x57, 0x16, 0x0a, 0x2e, 0x04, 0x05, 61, 38, 14}
	capture := onAir(payload, false, 5)
	capture = append(capture, make([]byte, rawLen-len(capture))...)
	fifo := append(capture, 0x40, 0x00)
	out := runFake(t, Profiles["raw"], fifo)
	if !strings.Contains(out, "sync d391 found") || !strings.Contains(out, "crc=OK") {
		t.Fatalf("unexpected output:\n%s", out)
	}
}

func TestParseRegs(t *testing.T) {
	got, err := ParseRegs("mdmcfg4=0x85, 0x15=0x40")
	if err != nil {
		t.Fatal(err)
	}
	want := []Reg{{shinywaffle.MDMCFG4, 0x85}, {shinywaffle.DEVIATN, 0x40}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ParseRegs = %v, want %v", got, want)
	}
	if _, err := ParseRegs("BOGUS=1"); err == nil {
		t.Fatal("expected error for unknown register")
	}
}
