// Package protocol defines how a radiator protocol turns a heating command
// into radio frames. Each radiator family is a plug-in implementing
// Protocol, so the Home Assistant bridge, scheduler and radio code never
// depend on one family's packet format.
package protocol

import (
	"fmt"
	"time"

	"github.com/hatstand/shinywaffle/radio"
)

// Mode is what a radiator should do.
type Mode int

const (
	// Comfort heats to the comfort (day) temperature.
	Comfort Mode = iota
	// Eco heats to the eco (night) temperature.
	Eco
	// Frost only heats to keep the room above the frost temperature.
	Frost
	// Off turns the radiator off entirely, where the protocol allows it.
	Off
	// Auto follows the radiator's own programme.
	Auto
)

func (m Mode) String() string {
	switch m {
	case Comfort:
		return "comfort"
	case Eco:
		return "eco"
	case Frost:
		return "frost"
	case Off:
		return "off"
	case Auto:
		return "auto"
	}
	return fmt.Sprintf("Mode(%d)", int(m))
}

// Command is the full state to send to a radiator. Protocols are
// stateless and one-way, so every command carries every setting.
type Command struct {
	Mode Mode
	// Temperatures in °C for each mode.
	Comfort, Eco, Frost float32
	// RoomTemp is a room temperature in °C for protocols that carry one,
	// or nil.
	RoomTemp *float32
	// RoomTempUntil is when RoomTemp goes stale. After it, protocols send
	// the command as if RoomTemp were nil. Zero means it never does.
	RoomTempUntil time.Time
}

// Frame is one radio packet.
type Frame struct {
	Payload []byte
	// After is how long to wait after sending this frame before the next
	// one of the same command.
	After time.Duration
}

// Caps describes what a protocol supports and how it should be sent.
type Caps struct {
	// Modes the protocol can express.
	Modes []Mode
	// RoomTemp is true if Command.RoomTemp is sent to the radiator.
	RoomTemp bool
	// Repeats is how many times to send each command, since nothing
	// acknowledges it.
	Repeats int
	// Refresh is how often to resend the last command, to recover from
	// lost packets.
	Refresh time.Duration
	// MinTemp, MaxTemp and Step bound the temperatures a command can carry.
	MinTemp, MaxTemp, Step float32
}

// Protocol encodes commands for one radiator family.
type Protocol interface {
	// Name identifies the protocol in configuration.
	Name() string
	// RadioProfile is the register writes needed on top of the radio's
	// base configuration before sending this protocol's frames.
	RadioProfile() []radio.Reg
	// Encode turns a command for the radiator at addr into frames.
	Encode(addr []byte, c Command) ([]Frame, error)
	// PairingFrames are the frames that pair a radiator to addr.
	PairingFrames(addr []byte) ([]Frame, error)
	// Capabilities describes the protocol.
	Capabilities() Caps
}
