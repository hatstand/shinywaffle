package control

import (
	"log"

	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/protocol/legacy"
	"github.com/hatstand/shinywaffle/radio"
)

var (
	// onCommand forces a radiator on: comfort mode at 30°C.
	onCommand = protocol.Command{Mode: protocol.Comfort, Comfort: 30, Eco: 30, Frost: 10}
	// offCommand effectively turns a radiator off: frost mode at 10°C.
	offCommand = protocol.Command{Mode: protocol.Frost, Comfort: 30, Eco: 30, Frost: 10}
)

type RadioController struct {
	radio radio.Transmitter
}

// NewRadioController opens the CC1101 and controls radiators through it.
func NewRadioController() *RadioController {
	c := shinywaffle.NewCC1101(nil)
	return NewRadioControllerWith(&c)
}

// NewRadioControllerWith controls radiators through any transmitter.
func NewRadioControllerWith(t radio.Transmitter) *RadioController {
	return &RadioController{radio: t}
}

func (c *RadioController) TurnOn(addr []byte) {
	c.send(addr, onCommand)
}

// OffPacket is the packet TurnOff sends: frost mode at 10C.
func OffPacket(addr []byte) []byte {
	frames, err := legacy.Protocol{}.Encode(addr, offCommand)
	if err != nil {
		log.Printf("encoding off packet for %x: %v", addr, err)
		return nil
	}
	return frames[0].Payload
}

func (c *RadioController) TurnOff(addr []byte) {
	c.send(addr, offCommand)
}

func (c *RadioController) send(addr []byte, cmd protocol.Command) {
	p := legacy.Protocol{}
	frames, err := p.Encode(addr, cmd)
	if err != nil {
		log.Printf("encoding command for %x: %v", addr, err)
		return
	}
	for i := 0; i < p.Capabilities().Repeats; i++ {
		for _, f := range frames {
			c.radio.Send(f.Payload)
		}
	}
}
