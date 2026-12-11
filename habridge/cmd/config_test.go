package main

import (
	"os"
	"testing"

	"github.com/hatstand/shinywaffle/habridge"
)

// The shipped configuration must parse, and must cover the radiators the
// old controller drives (control/cmd/config.textproto) that are still
// installed. 2bdc, the old Kitchen radiator, was replaced by a Mill heater,
// and 2e04, the old Study radiator, by a Tempco one (d0e4b009).
func TestShippedConfig(t *testing.T) {
	data, err := os.ReadFile("habridge.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, zones, err := habridge.ParseConfig(data, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, z := range zones {
		for _, a := range z.Addresses {
			got[string(a)] = true
		}
	}
	for _, a := range []string{"\xd0\xe4\xb0\x09", "\x2b\xdb", "\x2b\x76", "\x2c\x2c"} {
		if !got[a] {
			t.Errorf("radiator %x missing", a)
		}
	}
}
