// Package tempco is the protocol of the Tempco "RF Deco Delta" radiators
// and their wall remote, reverse engineered from SDR captures (PR 33,
// data/new-remote). It is one-way like the legacy protocol, but runs at
// 38.4 kbaud with a much larger payload that carries 4-byte source and
// destination IDs, a setpoint in tenths of a °F, the room temperature and
// an inner CRC-16/MODBUS.
//
// UNVERIFIED ON HARDWARE. The encoder reproduces every captured packet
// byte for byte, but no radiator has yet been driven by it. The radio's
// centre frequency and the pairing exchange are still open questions.
package tempco

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/radio"
)

// Mode bytes, at the end of the setpoint field.
const (
	ModeComfort = 0x00
	ModeFrost   = 0x02
	ModeEco     = 0x03
	// ModeAuto follows the remote's schedule. The schedule lives on the
	// remote, so it means nothing when shinywaffle is the remote.
	ModeAuto = 0x08
	// ModeOverride is OR'd into ModeAuto for a 2-hour manual override.
	ModeOverride = 0x04
)

// Settings flags, the installer settings sent in every state packet.
const (
	// FlagsPaired is what the remote sends after pairing, with the
	// radiator regulating on its own sensor (Sd EHt).
	FlagsPaired = 0x5f
	// FlagsUnpaired is what the remote sent before it was paired.
	FlagsUnpaired = 0x7f
	// FlagRadiatorSensor set means Sd EHt: the radiator regulates on its
	// own sensor. Clear means Sd Int: it regulates on the room temperature
	// in the packet.
	FlagRadiatorSensor = 0x04
)

// Packet is one state packet's variable fields. Everything else is fixed
// bytes that never changed in any capture.
type Packet struct {
	Source, Dest [4]byte
	// Setpoint and Room are in tenths of a °F.
	Setpoint, Room uint16
	Mode           byte
	Flags          byte
	// Override adds the manual override field, in minutes.
	Override *uint16
	// Clock, if set, makes the long form of the packet, which carries the
	// remote's time of day.
	Clock *time.Time
}

// Bytes encodes the packet payload, ending with its CRC-16/MODBUS. The
// CC1101 adds the length byte and its own CRC.
func (p Packet) Bytes() []byte {
	b := make([]byte, 0, 49)
	b = append(b, p.Source[:]...)
	b = append(b, 0xc6)
	b = append(b, p.Dest[:]...)
	b = append(b, 0x8d, 0x00, 0x01, 0x04)
	b = append(b, 0x8a, byte(p.Setpoint>>8), byte(p.Setpoint), p.Mode)
	b = append(b, 0x4b, byte(p.Room>>8), byte(p.Room))
	b = append(b, 0x3b, 0x00, 0x8e, 0x0a, 0x24, p.Flags)
	b = append(b, 0x45, 0x00, 0x00, 0xe1, 0x00, 0x64, 0x00, 0x00)
	if p.Override != nil {
		b = append(b, 0x5b, byte(*p.Override>>8), byte(*p.Override))
	}
	b = append(b, 0x0e, 0x00)
	if p.Clock != nil {
		c := *p.Clock
		b = append(b, 0x4c, 0x00, 0x04, 0xb3, byte(c.Hour()), byte(c.Minute()), byte(c.Second()))
	}
	b = append(b, 0xbb, 0x81, 0x00, 0x00)
	return appendCRC(b)
}

// PairingPacket is one step of the pairing exchange: the remote sends step
// 0, the radiator echoes it with the IDs swapped, then the same for step 1.
func PairingPacket(source, dest [4]byte, step byte) []byte {
	b := append([]byte{}, source[:]...)
	b = append(b, 0xc6)
	b = append(b, dest[:]...)
	b = append(b, step, 0x00)
	return appendCRC(b)
}

// CRC is CRC-16/MODBUS: reflected polynomial 0x8005, initial value 0xffff,
// no final XOR.
func CRC(data []byte) uint16 {
	c := uint16(0xffff)
	for _, b := range data {
		c ^= uint16(b)
		for i := 0; i < 8; i++ {
			if c&1 != 0 {
				c = c>>1 ^ 0xa001
			} else {
				c >>= 1
			}
		}
	}
	return c
}

func appendCRC(b []byte) []byte {
	return binary.LittleEndian.AppendUint16(b, CRC(b))
}

// Fahrenheit10 converts °C to tenths of a °F, rounding to the nearest.
func Fahrenheit10(c float32) uint16 {
	return uint16(math.Round((float64(c)*9/5 + 32) * 10))
}

// Setpoint ranges from the manual, in °C. The radiator presumably clamps to
// them too.
var ranges = map[protocol.Mode][2]float32{
	protocol.Comfort: {5.5, 30},
	protocol.Eco:     {5.5, 19},
	protocol.Frost:   {5, 10},
}

// Register addresses, as in cc1101.go. They are spelled out here so that
// protocol code doesn't depend on the hardware driver.
const (
	regMDMCFG4 = 0x10
	regDEVIATN = 0x15
)

// Gap is the time between the short and long packet of one command, and
// between repeats, as the remote does it.
const Gap = 500 * time.Millisecond

// Protocol implements protocol.Protocol for Tempco radiators. Addresses
// are the radiators' 4-byte IDs.
type Protocol struct {
	// Remote is the 4-byte ID that packets come from. Use the ID of the
	// remote the radiator is already paired with to drive it without
	// pairing.
	Remote [4]byte
	// Now gives the time of day for the long packet. Nil means time.Now.
	Now func() time.Time
}

var _ protocol.Protocol = Protocol{}

// Name implements protocol.Protocol.
func (Protocol) Name() string { return "tempco" }

// RadioProfile implements protocol.Protocol: 38.4 kbaud with a 102 kHz
// receive filter, and ±15.9 kHz deviation (the remote measured ±15.5 kHz,
// the radiator ±16 kHz). Everything else, including the preamble, sync
// word, packet format and CC1101 CRC, already matches the base
// configuration. The centre frequency is left at the base value, which is
// 868.285 MHz, until it has been measured against a real remote.
func (Protocol) RadioProfile() []radio.Reg {
	return []radio.Reg{
		{Addr: regMDMCFG4, Val: 0xca},
		{Addr: regDEVIATN, Val: 0x32},
	}
}

// Capabilities implements protocol.Protocol. There is no off mode, and
// auto means the remote's own schedule, so neither is offered.
func (Protocol) Capabilities() protocol.Caps {
	return protocol.Caps{
		Modes:    []protocol.Mode{protocol.Comfort, protocol.Eco, protocol.Frost},
		RoomTemp: true,
		Repeats:  2,
		// The remote resends its state every 231–236 s.
		Refresh: 4 * time.Minute,
		MinTemp: 5,
		MaxTemp: 30,
		Step:    0.5,
	}
}

// Encode implements protocol.Protocol. Each command is a short packet and
// then a long one with the time of day, half a second apart, as the remote
// sends them. The setpoint is the active mode's temperature, clamped to
// the range the manual gives for that mode.
//
// With a room temperature, the packet tells the radiator to regulate on it
// (Sd Int). Without one, or once it is past RoomTempUntil, the radiator
// regulates on its own sensor (Sd EHt) and the room temperature field
// carries the setpoint, which it ignores.
func (p Protocol) Encode(addr []byte, c protocol.Command) ([]protocol.Frame, error) {
	dest, err := p.ids(addr)
	if err != nil {
		return nil, err
	}
	var t float32
	switch c.Mode {
	case protocol.Comfort:
		t = c.Comfort
	case protocol.Eco:
		t = c.Eco
	case protocol.Frost:
		t = c.Frost
	default:
		return nil, fmt.Errorf("tempco protocol has no mode %v", c.Mode)
	}
	r := ranges[c.Mode]
	t = float32(math.Max(float64(r[0]), math.Min(float64(r[1]), float64(t))))
	pkt := Packet{
		Source:   p.Remote,
		Dest:     dest,
		Setpoint: Fahrenheit10(t),
		Mode:     modeBytes[c.Mode],
		Room:     Fahrenheit10(t),
		Flags:    FlagsPaired,
	}
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	clock := now()
	if c.RoomTemp != nil && (c.RoomTempUntil.IsZero() || clock.Before(c.RoomTempUntil)) {
		pkt.Room = Fahrenheit10(*c.RoomTemp)
		pkt.Flags &^= FlagRadiatorSensor
	}
	short := pkt.Bytes()
	pkt.Clock = &clock
	return []protocol.Frame{
		{Payload: short, After: Gap},
		{Payload: pkt.Bytes(), After: Gap},
	}, nil
}

var modeBytes = map[protocol.Mode]byte{
	protocol.Comfort: ModeComfort,
	protocol.Eco:     ModeEco,
	protocol.Frost:   ModeFrost,
}

// PairingFrames implements protocol.Protocol, sending the remote's half of
// the exchange blind: step 0, then step 1 once the radiator should have
// answered. Untested: the real remote may wait for the radiator's echo,
// and the radiator may only accept a step 1 that follows it.
func (p Protocol) PairingFrames(addr []byte) ([]protocol.Frame, error) {
	dest, err := p.ids(addr)
	if err != nil {
		return nil, err
	}
	return []protocol.Frame{
		{Payload: PairingPacket(p.Remote, dest, 0), After: 30 * time.Millisecond},
		{Payload: PairingPacket(p.Remote, dest, 1)},
	}, nil
}

// ids checks that the protocol has a remote ID and returns the radiator's.
func (p Protocol) ids(addr []byte) ([4]byte, error) {
	var a [4]byte
	if p.Remote == a {
		return a, fmt.Errorf("tempco protocol has no remote ID")
	}
	if len(addr) != 4 {
		return a, fmt.Errorf("tempco addresses are 4 bytes, got %d", len(addr))
	}
	copy(a[:], addr)
	return a, nil
}
