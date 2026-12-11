package main

import (
	"testing"
	"time"

	"github.com/hatstand/shinywaffle/radiotest"
)

// TestGoldenPair records the whole pairing run for one address and compares
// it with testdata/pair.golden.
func TestGoldenPair(t *testing.T) {
	rec := radiotest.Install(t)
	sleep = rec.Sleep
	t.Cleanup(func() { sleep = time.Sleep })
	pair([]byte{0x2c, 0x2c})
	radiotest.Golden(t, "pair", rec.Transcript())
}
