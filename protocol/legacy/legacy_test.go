package legacy

import (
	"bytes"
	"testing"

	"github.com/hatstand/shinywaffle/protocol"
)

// Packets recorded from the wall remotes, from data/protocol (decimal).
func TestEncodeMatchesRecordedPackets(t *testing.T) {
	for _, tc := range []struct {
		name string
		addr []byte
		cmd  protocol.Command
		want []byte
	}{
		{"study sun 30.5", []byte{46, 4}, protocol.Command{Mode: protocol.Comfort, Comfort: 30.5, Eco: 19, Frost: 7}, []byte{87, 22, 10, 46, 4, 5, 61, 38, 14}},
		{"study sun 29.5", []byte{46, 4}, protocol.Command{Mode: protocol.Comfort, Comfort: 29.5, Eco: 19, Frost: 7}, []byte{87, 22, 10, 46, 4, 5, 59, 38, 14}},
		{"snow 7.5", []byte{46, 4}, protocol.Command{Mode: protocol.Frost, Comfort: 29.5, Eco: 19, Frost: 7.5}, []byte{87, 22, 10, 46, 4, 9, 59, 38, 15}},
		{"night 19.5", []byte{46, 4}, protocol.Command{Mode: protocol.Eco, Comfort: 29.5, Eco: 19.5, Frost: 7.5}, []byte{87, 22, 10, 46, 4, 3, 59, 39, 15}},
		{"off", []byte{46, 4}, protocol.Command{Mode: protocol.Off, Comfort: 29.5, Eco: 19.5, Frost: 7.5}, []byte{87, 22, 10, 46, 4, 96, 59, 39, 15}},
		{"auto", []byte{46, 4}, protocol.Command{Mode: protocol.Auto, Comfort: 29.5, Eco: 19.5, Frost: 7.5}, []byte{87, 22, 10, 46, 4, 17, 59, 39, 15}},
		{"kitchen", []byte{43, 126}, protocol.Command{Mode: protocol.Frost, Comfort: 20, Eco: 19, Frost: 10}, []byte{87, 22, 10, 43, 126, 9, 40, 38, 20}},
		{"bedroom", []byte{43, 118}, protocol.Command{Mode: protocol.Off, Comfort: 20, Eco: 16.5, Frost: 9.5}, []byte{87, 22, 10, 43, 118, 96, 40, 33, 19}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames, err := Protocol{}.Encode(tc.addr, tc.cmd)
			if err != nil {
				t.Fatal(err)
			}
			if len(frames) != 1 || !bytes.Equal(frames[0].Payload, tc.want) || frames[0].After != 0 {
				t.Errorf("got %v, want one frame %v", frames, tc.want)
			}
		})
	}
}

func TestPairingFrame(t *testing.T) {
	frames, err := Protocol{}.PairingFrames([]byte{0x2c, 0x2c})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x57, 0x96, 0x0a, 0x2c, 0x2c, 0x60, 40, 30, 20}
	if len(frames) != 1 || !bytes.Equal(frames[0].Payload, want) {
		t.Errorf("got %v, want %v", frames, want)
	}
}

func TestEncodeRejectsBadAddress(t *testing.T) {
	if _, err := (Protocol{}).Encode([]byte{1, 2, 3}, protocol.Command{}); err == nil {
		t.Error("3-byte address accepted")
	}
}
