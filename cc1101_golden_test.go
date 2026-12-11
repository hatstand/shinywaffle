package shinywaffle_test

import (
	"testing"

	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/radio"
	"github.com/hatstand/shinywaffle/radiotest"
)

// These tests record the full hardware transcript (every SPI transfer, GPIO
// call and deliberate delay) of each way the radio is brought up, and compare
// it with testdata/*.golden. Any change to radio configuration fails them.

func TestGoldenNewCC1101TransmitOnly(t *testing.T) {
	rec := radiotest.Install(t)
	shinywaffle.NewCC1101(nil)
	radiotest.Golden(t, "new_cc1101_transmit_only", rec.Transcript())
}

func TestGoldenNewCC1101Receive(t *testing.T) {
	rec := radiotest.Install(t)
	ch := make(chan []byte, 1)
	shinywaffle.NewCC1101(ch)
	radiotest.Golden(t, "new_cc1101_receive", rec.Transcript())
}

func TestGoldenOpenCC1101AndClose(t *testing.T) {
	rec := radiotest.Install(t)
	c, err := shinywaffle.OpenCC1101()
	if err != nil {
		t.Fatal(err)
	}
	rec.Mark("close")
	c.Close()
	radiotest.Golden(t, "open_cc1101_and_close", rec.Transcript())
}

func TestGoldenSend(t *testing.T) {
	rec := radiotest.Install(t)
	c := shinywaffle.NewCC1101(nil)
	rec.Mark("send")
	if err := c.Send([]byte{0x57, 0x16, 0x0a, 0x2e, 0x04, 0x05, 0x3c, 0x3c, 0x14}); err != nil {
		t.Fatal(err)
	}
	radiotest.Golden(t, "send", rec.Transcript())
}

func TestGoldenConfigure(t *testing.T) {
	rec := radiotest.Install(t)
	c := shinywaffle.NewCC1101(nil)
	rec.Mark("configure")
	if err := c.Configure([]radio.Reg{{Addr: shinywaffle.MDMCFG4, Val: 0x85}, {Addr: shinywaffle.DEVIATN, Val: 0x40}}); err != nil {
		t.Fatal(err)
	}
	radiotest.Golden(t, "configure", rec.Transcript())
}
