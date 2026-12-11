// Package sniff puts the CC1101 into a receive-only mode and logs everything
// it hears, to help reverse engineer controllers that don't match the known
// protocol.
package sniff

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hatstand/shinywaffle"
)

// Radio is the subset of *shinywaffle.CC1101 the sniffer needs.
type Radio interface {
	Strobe(addr byte) (byte, error)
	ReadSingleByte(addr byte) (byte, error)
	WriteSingleByte(addr byte, v byte) error
	ReadFIFO(n int) ([]byte, error)
}

// Reg is a single register override.
type Reg struct {
	Addr byte
	Val  byte
}

// Profile is a set of register overrides applied on top of the normal
// heating configuration.
type Profile struct {
	Name        string
	Description string
	// Raw profiles capture fixed-length chunks without a sync word, so the
	// payload has to be searched for a preamble/sync word in software.
	Raw  bool
	Regs []Reg
}

// rawLen is the fixed packet length used by raw profiles. Together with the
// two appended status bytes it must fit in the 64 byte RX FIFO.
const rawLen = 60

var common = []Reg{
	// Append RSSI/LQI/CRC_OK status, keep packets with bad CRCs, no address check.
	{shinywaffle.PKTCTRL1, 0x04},
	// Go to IDLE after receiving a packet so we can poll for it.
	{shinywaffle.MCSM1, 0x30},
}

var variable = []Reg{
	// Variable length, CRC computed (only reported, not filtered), no whitening.
	{shinywaffle.PKTCTRL0, 0x05},
	{shinywaffle.PKTLEN, 0x3d},
}

func regs(parts ...[]Reg) []Reg {
	var out []Reg
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// Profiles available via -sniff / SNIFF.
var Profiles = map[string]Profile{
	"basic": {
		Name:        "basic",
		Description: "same radio settings as heating control (32-bit sync d391d391), but packets with bad CRCs are also logged",
		Regs:        regs(common, variable, []Reg{{shinywaffle.MDMCFG2, 0x03}}),
	},
	"sync16": {
		Name:        "sync16",
		Description: "accept a single 16-bit d391 sync word (15/16 bits) instead of the repeated 32-bit one",
		Regs:        regs(common, variable, []Reg{{shinywaffle.MDMCFG2, 0x01}}),
	},
	"wide": {
		Name:        "wide",
		Description: "sync16 plus a 203kHz receive filter (instead of 58kHz) to tolerate a different deviation or frequency offset",
		Regs:        regs(common, variable, []Reg{{shinywaffle.MDMCFG2, 0x01}, {shinywaffle.MDMCFG4, 0x85}}),
	},
	"raw": {
		Name:        "raw",
		Description: "no sync word: capture 60 bytes whenever the carrier is strong, then search them for a preamble and sync word in software (wide filter)",
		Raw:         true,
		Regs: regs(common, []Reg{
			{shinywaffle.MDMCFG4, 0x85},
			// 2-FSK, no Manchester, no preamble/sync: start on carrier sense.
			{shinywaffle.MDMCFG2, 0x04},
			// Fixed length, no CRC, no whitening.
			{shinywaffle.PKTCTRL0, 0x00},
			{shinywaffle.PKTLEN, rawLen},
			// Carrier sense at 7dB above the AGC magnitude target, so we're
			// not triggered by noise all the time.
			{shinywaffle.AGCCTRL1, 0x47},
		}),
	},
}

// ProfileNames returns the available profile names, sorted.
func ProfileNames() []string {
	var names []string
	for n := range Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

var regNames = map[string]byte{
	"IOCFG2": shinywaffle.IOCFG2, "IOCFG1": shinywaffle.IOCFG1, "IOCFG0": shinywaffle.IOCFG0,
	"FIFOTHR": shinywaffle.FIFOTHR, "SYNC1": shinywaffle.SYNC1, "SYNC0": shinywaffle.SYNC0,
	"PKTLEN": shinywaffle.PKTLEN, "PKTCTRL1": shinywaffle.PKTCTRL1, "PKTCTRL0": shinywaffle.PKTCTRL0,
	"ADDR": shinywaffle.ADDR, "CHANNR": shinywaffle.CHANNR,
	"FSCTRL1": shinywaffle.FSCTRL1, "FSCTRL0": shinywaffle.FSCTRL0,
	"FREQ2": shinywaffle.FREQ2, "FREQ1": shinywaffle.FREQ1, "FREQ0": shinywaffle.FREQ0,
	"MDMCFG4": shinywaffle.MDMCFG4, "MDMCFG3": shinywaffle.MDMCFG3, "MDMCFG2": shinywaffle.MDMCFG2,
	"MDMCFG1": shinywaffle.MDMCFG1, "MDMCFG0": shinywaffle.MDMCFG0, "DEVIATN": shinywaffle.DEVIATN,
	"MCSM2": shinywaffle.MCSM2, "MCSM1": shinywaffle.MCSM1, "MCSM0": shinywaffle.MCSM0,
	"FOCCFG": shinywaffle.FOCCFG, "BSCFG": shinywaffle.BSCFG,
	"AGCCTRL2": shinywaffle.AGCCTRL2, "AGCCTRL1": shinywaffle.AGCCTRL1, "AGCCTRL0": shinywaffle.AGCCTRL0,
	"FREND1": shinywaffle.FREND1, "FREND0": shinywaffle.FREND0,
}

// ParseRegs parses overrides like "MDMCFG4=0x85,SYNC1=0x12" (names or hex
// register addresses) so settings can be tried without a rebuild.
func ParseRegs(s string) ([]Reg, error) {
	var out []Reg
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			return nil, fmt.Errorf("register override %q is not NAME=VALUE", part)
		}
		name := strings.ToUpper(strings.TrimSpace(kv[0]))
		addr, ok := regNames[name]
		if !ok {
			a, err := strconv.ParseUint(name, 0, 8)
			if err != nil || a > 0x2e {
				return nil, fmt.Errorf("unknown register %q", kv[0])
			}
			addr = byte(a)
		}
		v, err := strconv.ParseUint(strings.TrimSpace(kv[1]), 0, 8)
		if err != nil {
			return nil, fmt.Errorf("bad value for %s: %v", name, err)
		}
		out = append(out, Reg{addr, byte(v)})
	}
	return out, nil
}

// Config controls a sniffing session.
type Config struct {
	Profile Profile
	// Extra register overrides applied after the profile's.
	Extra []Reg
	// RF activity above this level (dBm) is logged even if no packet decodes.
	RSSIThreshold int
	Logf          func(format string, args ...interface{})
	// PollInterval defaults to 3ms.
	PollInterval time.Duration
}

// burst tracks RF activity seen via RSSI polling.
type burst struct {
	active    bool
	start     time.Time
	lastAbove time.Time
	peak      int
	sawPacket bool
}

func (b *burst) sample(now time.Time, rssi, threshold int, logf func(string, ...interface{})) {
	if rssi >= threshold {
		if !b.active {
			*b = burst{active: true, start: now, peak: rssi}
		}
		b.lastAbove = now
		if rssi > b.peak {
			b.peak = rssi
		}
		return
	}
	if b.active && now.Sub(b.lastAbove) > 20*time.Millisecond {
		b.finish(logf)
	}
}

func (b *burst) finish(logf func(string, ...interface{})) {
	if !b.active {
		return
	}
	d := b.lastAbove.Sub(b.start)
	if d >= 2*time.Millisecond || b.sawPacket {
		suffix := ""
		if !b.sawPacket {
			suffix = " (nothing decoded)"
		}
		logf("RF activity: ~%dms, peak %d dBm%s", d.Milliseconds(), b.peak, suffix)
	}
	b.active = false
}

func readRXBytes(r Radio) (byte, error) {
	// Errata: read the RXBYTES status register until two reads agree.
	prev, err := r.ReadSingleByte(shinywaffle.RXBYTES_STATUS)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 10; i++ {
		cur, err := r.ReadSingleByte(shinywaffle.RXBYTES_STATUS)
		if err != nil {
			return 0, err
		}
		if cur == prev {
			return cur, nil
		}
		prev = cur
	}
	return prev, nil
}

func restartRX(r Radio) error {
	if _, err := r.Strobe(shinywaffle.SIDLE); err != nil {
		return err
	}
	if _, err := r.Strobe(shinywaffle.SFRX); err != nil {
		return err
	}
	_, err := r.Strobe(shinywaffle.SRX)
	return err
}

// Configure applies the profile and overrides and logs the resulting
// register values (read back, which also checks SPI is working).
func Configure(r Radio, cfg Config) error {
	if _, err := r.Strobe(shinywaffle.SIDLE); err != nil {
		return err
	}
	all := append(append([]Reg{}, cfg.Profile.Regs...), cfg.Extra...)
	for _, reg := range all {
		if err := r.WriteSingleByte(reg.Addr, reg.Val); err != nil {
			return fmt.Errorf("writing register 0x%02x: %w", reg.Addr, err)
		}
	}
	var parts []string
	for _, name := range []string{"FREQ2", "FREQ1", "FREQ0", "MDMCFG4", "MDMCFG3", "MDMCFG2", "DEVIATN", "SYNC1", "SYNC0", "PKTCTRL1", "PKTCTRL0", "PKTLEN", "AGCCTRL1"} {
		v, err := r.ReadSingleByte(regNames[name])
		if err != nil {
			return err
		}
		parts = append(parts, fmt.Sprintf("%s=0x%02x", name, v))
	}
	cfg.Logf("profile %q: %s", cfg.Profile.Name, cfg.Profile.Description)
	cfg.Logf("registers: %s", strings.Join(parts, " "))
	return nil
}

// Run receives until ctx is cancelled, logging every packet and every burst
// of RF activity above the RSSI threshold.
func Run(ctx context.Context, r Radio, cfg Config) error {
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 3 * time.Millisecond
	}
	if err := Configure(r, cfg); err != nil {
		return err
	}
	if err := restartRX(r); err != nil {
		return err
	}
	cfg.Logf("listening; logging RF activity above %d dBm", cfg.RSSIThreshold)

	var b burst
	t := time.NewTicker(cfg.PollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			b.finish(cfg.Logf)
			r.Strobe(shinywaffle.SIDLE)
			return nil
		case <-t.C:
		}

		st, err := r.ReadSingleByte(shinywaffle.MARCSTATE_STATUS)
		if err != nil {
			return err
		}
		switch st & 0x1f {
		case shinywaffle.MARCSTATE_RX, shinywaffle.MARCSTATE_RX_END, shinywaffle.MARCSTATE_RX_RST:
			raw, err := r.ReadSingleByte(shinywaffle.RSSI_STATUS)
			if err != nil {
				return err
			}
			b.sample(time.Now(), shinywaffle.ConvertRSSI(raw), cfg.RSSIThreshold, cfg.Logf)
		case shinywaffle.MARCSTATE_RXFIFO_OVERFLOW:
			cfg.Logf("RX FIFO overflow (packet longer than 64 bytes?)")
			if err := restartRX(r); err != nil {
				return err
			}
		case shinywaffle.MARCSTATE_IDLE:
			b.sawPacket = true
			if err := readPacket(r, cfg); err != nil {
				return err
			}
			b.finish(cfg.Logf)
			if err := restartRX(r); err != nil {
				return err
			}
		}
	}
}

func readPacket(r Radio, cfg Config) error {
	rxbytes, err := readRXBytes(r)
	if err != nil {
		return err
	}
	n := int(rxbytes & shinywaffle.BYTES_IN_RXFIFO)
	if rxbytes&shinywaffle.OVERFLOW != 0 {
		cfg.Logf("RX FIFO overflow")
		return nil
	}
	if n == 0 {
		return nil
	}
	data, err := r.ReadFIFO(n)
	if err != nil {
		return err
	}

	if cfg.Profile.Raw {
		if n < 3 {
			cfg.Logf("raw capture too short: % x", data)
			return nil
		}
		payload, status := data[:n-2], data[n-2:]
		cfg.Logf("raw capture rssi=%d dBm bytes=% x", shinywaffle.ConvertRSSI(status[0]), payload)
		for _, line := range AnalyzeRaw(payload) {
			cfg.Logf("  %s", line)
		}
		return nil
	}

	l := int(data[0])
	if 1+l+2 > n {
		cfg.Logf("truncated packet: claimed len=%d, got % x", l, data)
		return nil
	}
	payload := data[1 : 1+l]
	rssi, lqi := data[1+l], data[2+l]
	crc := "bad"
	if lqi&0x80 != 0 {
		crc = "OK"
	}
	line := fmt.Sprintf("packet len=%d crc=%s rssi=%d dBm lqi=%d payload=% x",
		l, crc, shinywaffle.ConvertRSSI(rssi), lqi&0x7f, payload)
	if d := Describe(payload); d != "" {
		line += " [" + d + "]"
	}
	cfg.Logf("%s", line)
	if crc == "bad" {
		cfg.Logf("  with whitening removed: % x", Whiten(data[:1+l+2]))
	}
	return nil
}
