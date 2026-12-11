package main

import (
	"github.com/hatstand/shinywaffle/radiotest"
	"github.com/jonboulle/clockwork"
	"testing"
)

// TestGoldenPair records the whole pairing run for one address and compares
// it with testdata/pair.golden.
func TestGoldenPair(t *testing.T) {
	rec := radiotest.Install(t)
	clock = rec.Clock()
	t.Cleanup(func() { clock = clockwork.NewRealClock() })
	pair([]byte{0x2c, 0x2c})
	radiotest.Golden(t, "pair", rec.Transcript())
}
