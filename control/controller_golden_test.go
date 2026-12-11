package control

import (
	"fmt"
	"testing"

	"github.com/hatstand/shinywaffle/radiotest"
)

// The radiator addresses from control/cmd/config.textproto.
var configuredAddresses = [][]byte{
	{0x2e, 0x04}, // Study
	{0x2b, 0xdb}, // Living Room
	{0x2b, 0xdc}, // Living Room
	{0x2b, 0x76}, // Bedroom
	{0x2c, 0x2c}, // Hall
}

// TestGoldenRadioController records everything the heating controller does
// to the radio, from start-up to turning every configured radiator on and
// off, and compares it with testdata/radio_controller.golden.
func TestGoldenRadioController(t *testing.T) {
	rec := radiotest.Install(t)
	c := NewRadioController()
	for _, addr := range configuredAddresses {
		rec.Mark(fmt.Sprintf("TurnOn %x", addr))
		c.TurnOn(addr)
		rec.Mark(fmt.Sprintf("TurnOff %x", addr))
		c.TurnOff(addr)
	}
	radiotest.Golden(t, "radio_controller", rec.Transcript())
}
