package control

import (
	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/radio"
)

const (
	Day     = 0x05
	Night   = 0x03
	Defrost = 0x09
	Off     = 0x60
	Auto    = 0x11
)

func convertTemp(temp float32) byte {
	return byte(int(temp*10) * 2 / 10)
}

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
	packet := []byte{0x57, 0x16, 0x0a}
	packet = append(packet, addr[0])
	packet = append(packet, addr[1])
	packet = append(packet, Day)
	packet = append(packet, convertTemp(30))
	packet = append(packet, convertTemp(30))
	packet = append(packet, convertTemp(10))
	c.radio.Send(packet)
	c.radio.Send(packet)
	c.radio.Send(packet)
}

// OffPacket is the packet TurnOff sends: defrost mode at 10C.
func OffPacket(addr []byte) []byte {
	packet := []byte{0x57, 0x16, 0x0a}
	packet = append(packet, addr[0])
	packet = append(packet, addr[1])
	packet = append(packet, Defrost)
	packet = append(packet, convertTemp(30))
	packet = append(packet, convertTemp(30))
	packet = append(packet, convertTemp(10))
	return packet
}

func (c *RadioController) TurnOff(addr []byte) {
	packet := OffPacket(addr)
	c.radio.Send(packet)
	c.radio.Send(packet)
	c.radio.Send(packet)
}
