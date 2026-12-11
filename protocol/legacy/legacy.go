// Package legacy is the protocol of the original radiators and their wall
// remotes, documented in data/protocol: a 9-byte payload at 1.2 kbaud with
// a 2-byte radiator address.
package legacy

import (
	"fmt"
	"time"

	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/radio"
)

var (
	commandIdent = []byte{0x57, 0x16, 0x0a}
	pairingIdent = []byte{0x57, 0x96, 0x0a}
)

// Mode bytes.
const (
	ModeDay   = 0x05
	ModeNight = 0x03
	ModeFrost = 0x09
	ModeOff   = 0x60
	ModeAuto  = 0x11
)

var modeBytes = map[protocol.Mode]byte{
	protocol.Comfort: ModeDay,
	protocol.Eco:     ModeNight,
	protocol.Frost:   ModeFrost,
	protocol.Off:     ModeOff,
	protocol.Auto:    ModeAuto,
}

// Protocol implements protocol.Protocol for the legacy radiators.
type Protocol struct{}

var _ protocol.Protocol = Protocol{}

// Name implements protocol.Protocol.
func (Protocol) Name() string { return "legacy" }

// RadioProfile implements protocol.Protocol. The radio's base configuration
// (config/cc1101_868_3.go) is already the legacy one.
func (Protocol) RadioProfile() []radio.Reg { return nil }

// Capabilities implements protocol.Protocol.
func (Protocol) Capabilities() protocol.Caps {
	return protocol.Caps{
		Modes:   []protocol.Mode{protocol.Comfort, protocol.Eco, protocol.Frost, protocol.Off, protocol.Auto},
		Repeats: 3,
		Refresh: time.Minute,
		MinTemp: 5,
		MaxTemp: 30.5,
		Step:    0.5,
	}
}

// Encode implements protocol.Protocol.
func (p Protocol) Encode(addr []byte, c protocol.Command) ([]protocol.Frame, error) {
	mode, ok := modeBytes[c.Mode]
	if !ok {
		return nil, fmt.Errorf("legacy protocol has no mode %v", c.Mode)
	}
	payload, err := packet(commandIdent, addr, mode, c)
	if err != nil {
		return nil, err
	}
	return []protocol.Frame{{Payload: payload}}, nil
}

// PairingFrames implements protocol.Protocol. A new radiator starts off,
// with comfort 20°C, eco 15°C and frost 10°C.
func (p Protocol) PairingFrames(addr []byte) ([]protocol.Frame, error) {
	payload, err := packet(pairingIdent, addr, ModeOff, protocol.Command{Comfort: 20, Eco: 15, Frost: 10})
	if err != nil {
		return nil, err
	}
	return []protocol.Frame{{Payload: payload}}, nil
}

func packet(ident, addr []byte, mode byte, c protocol.Command) ([]byte, error) {
	if len(addr) != 2 {
		return nil, fmt.Errorf("legacy addresses are 2 bytes, got %d", len(addr))
	}
	out := append([]byte{}, ident...)
	out = append(out, addr...)
	out = append(out, mode, Temp(c.Comfort), Temp(c.Eco), Temp(c.Frost))
	return out, nil
}

// Temp encodes a temperature in °C as half degrees, rounding down to the
// nearest 0.5°C, exactly as the original controller did.
func Temp(t float32) byte {
	return byte(int(t*10) * 2 / 10)
}
