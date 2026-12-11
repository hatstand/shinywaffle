package tempco

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle/protocol"
)

var (
	remote   = [4]byte{0xd0, 0x30, 0x53, 0x2d}
	radiator = []byte{0xd0, 0xe4, 0xb0, 0x09}
)

// capture is one packet from testdata/captures.txt (PR 33's packets.txt):
// the length byte, payload and CC1101 CRC as received.
type capture struct {
	line string
	raw  []byte
}

func captures(t *testing.T) []capture {
	t.Helper()
	f, err := os.Open("testdata/captures.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []capture
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		raw, err := hex.DecodeString(fields[1])
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		out = append(out, capture{line: line, raw: raw})
	}
	if len(out) != 62 {
		t.Fatalf("got %d captured packets, want 62", len(out))
	}
	return out
}

// cc1101CRC is the CC1101's packet CRC: CRC-16, polynomial 0x8005, initial
// value 0xffff, MSB first, over the length byte and payload.
func cc1101CRC(data []byte) uint16 {
	c := uint16(0xffff)
	for _, b := range data {
		c ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x8005
			} else {
				c <<= 1
			}
		}
	}
	return c
}

// payload checks a capture's framing and returns its payload.
func (c capture) payload(t *testing.T) []byte {
	t.Helper()
	n := int(c.raw[0])
	if len(c.raw) != 1+n+2 {
		t.Fatalf("%s: length byte %d doesn't match %d bytes", c.line, n, len(c.raw))
	}
	if got, want := cc1101CRC(c.raw[:1+n]), uint16(c.raw[1+n])<<8|uint16(c.raw[2+n]); got != want {
		t.Fatalf("%s: CC1101 CRC %04x, want %04x", c.line, got, want)
	}
	return c.raw[1 : 1+n]
}

// parse reads a state packet's variable fields, so that the test can
// rebuild it with Packet.Bytes.
func parse(t *testing.T, b []byte) Packet {
	t.Helper()
	var p Packet
	copy(p.Source[:], b[0:4])
	copy(p.Dest[:], b[5:9])
	p.Setpoint = uint16(b[14])<<8 | uint16(b[15])
	p.Mode = b[16]
	p.Room = uint16(b[18])<<8 | uint16(b[19])
	p.Flags = b[25]
	i := 34
	if b[i] == 0x5b {
		o := uint16(b[i+1])<<8 | uint16(b[i+2])
		p.Override = &o
		i += 3
	}
	i += 2 // 0e 00
	if b[i] == 0x4c {
		c := time.Date(2026, 12, 11, int(b[i+4]), int(b[i+5]), int(b[i+6]), 0, time.UTC)
		p.Clock = &c
	}
	return p
}

// Every captured packet, rebuilt from its variable fields, comes out byte
// for byte the same, inner CRC included. Pairing packets go through
// PairingPacket instead.
func TestCapturesRoundTrip(t *testing.T) {
	var state, pairing, odd int
	for _, c := range captures(t) {
		b := c.payload(t)
		var got []byte
		if bytes.Contains(b, []byte{0x0e, 0x00, 0xbb, 0xc5}) {
			// The first state packet after pairing had bb c5 where every
			// other one has bb 81. Unexplained; the encoder always sends
			// bb 81.
			odd++
			continue
		}
		if len(b) == 13 {
			var src, dst [4]byte
			copy(src[:], b[0:4])
			copy(dst[:], b[5:9])
			got = PairingPacket(src, dst, b[9])
			pairing++
		} else {
			got = parse(t, b).Bytes()
			state++
		}
		if !bytes.Equal(got, b) {
			t.Errorf("%s\n got %x\nwant %x", c.line, got, b)
		}
	}
	if state != 57 || pairing != 4 || odd != 1 {
		t.Errorf("got %d state, %d pairing and %d odd packets, want 57, 4 and 1", state, pairing, odd)
	}
}

func TestFahrenheit10(t *testing.T) {
	for _, tc := range []struct {
		c    float32
		want uint16
	}{
		{19, 662}, {17, 626}, {8.5, 473}, {19.5, 671}, {5, 410}, {30, 860}, {18.5, 653},
	} {
		if got := Fahrenheit10(tc.c); got != tc.want {
			t.Errorf("Fahrenheit10(%g) = %d, want %d", tc.c, got, tc.want)
		}
	}
}

func clockAt(h, m, s int) func() time.Time {
	return func() time.Time { return time.Date(2026, 12, 11, h, m, s, 0, time.UTC) }
}

func payloads(t *testing.T, frames []protocol.Frame) []string {
	t.Helper()
	var out []string
	for _, f := range frames {
		if f.After != Gap {
			t.Errorf("frame %x waits %v, want %v", f.Payload, f.After, Gap)
		}
		out = append(out, hex.EncodeToString(f.Payload))
	}
	return out
}

// Encode reproduces what the remote sent for each mode after pairing,
// apart from the room temperature, which Encode fills with the setpoint
// when it has no reading to send.
func TestEncodeMatchesRemote(t *testing.T) {
	p := Protocol{Remote: remote, Now: clockAt(14, 44, 42)}
	room := float32(18.5) // 0x028d, as in the 14:31:10 capture
	for _, tc := range []struct {
		name string
		cmd  protocol.Command
		// From captures, with flags 5f->5b where a room temperature is sent.
		want []string
	}{
		{
			name: "comfort 19.0 with the remote's room temperature",
			cmd:  protocol.Command{Mode: protocol.Comfort, Comfort: 19, Eco: 17, Frost: 8.5, RoomTemp: &room},
			want: []string{
				// 14:31:10 "state update after pairing", flags 5f -> 5b.
				"d030532dc6d0e4b0098d0001048a0296004b028d3b008e0a245b450000e1006400000e00bb810000",
				"d030532dc6d0e4b0098d0001048a0296004b028d3b008e0a245b450000e1006400000e004c0004b30e2c2abb810000",
			},
		},
		{
			name: "comfort 19.0, radiator's own sensor",
			cmd:  protocol.Command{Mode: protocol.Comfort, Comfort: 19, Eco: 17, Frost: 8.5},
			want: []string{
				"d030532dc6d0e4b0098d0001048a0296004b02963b008e0a245f450000e1006400000e00bb810000",
				"d030532dc6d0e4b0098d0001048a0296004b02963b008e0a245f450000e1006400000e004c0004b30e2c2abb810000",
			},
		},
		{
			name: "eco 17.0",
			cmd:  protocol.Command{Mode: protocol.Eco, Comfort: 19, Eco: 17, Frost: 8.5, RoomTemp: &room},
			want: []string{
				"d030532dc6d0e4b0098d0001048a0272034b028d3b008e0a245b450000e1006400000e00bb810000",
				"d030532dc6d0e4b0098d0001048a0272034b028d3b008e0a245b450000e1006400000e004c0004b30e2c2abb810000",
			},
		},
		{
			name: "frost 8.5",
			cmd:  protocol.Command{Mode: protocol.Frost, Comfort: 19, Eco: 17, Frost: 8.5, RoomTemp: &room},
			want: []string{
				"d030532dc6d0e4b0098d0001048a01d9024b028d3b008e0a245b450000e1006400000e00bb810000",
				"d030532dc6d0e4b0098d0001048a01d9024b028d3b008e0a245b450000e1006400000e004c0004b30e2c2abb810000",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames, err := p.Encode(radiator, tc.cmd)
			if err != nil {
				t.Fatal(err)
			}
			got := payloads(t, frames)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d frames, want %d", len(got), len(tc.want))
			}
			for i := range got {
				// The captures' CRCs don't apply after the edits above, so
				// compare without them and check the CRC separately.
				body := got[i][:len(got[i])-4]
				if body != tc.want[i] {
					t.Errorf("frame %d\n got %s\nwant %s", i, body, tc.want[i])
				}
				b, _ := hex.DecodeString(got[i])
				if crc := CRC(b[:len(b)-2]); b[len(b)-2] != byte(crc) || b[len(b)-1] != byte(crc>>8) {
					t.Errorf("frame %d: bad inner CRC", i)
				}
			}
		})
	}
}

// The 14:31:10 capture itself, exactly, CRC included: the remote's room
// temperature reading with Sd EHt.
func TestEncodeExactCapture(t *testing.T) {
	pkt := Packet{Source: remote, Dest: [4]byte{0xd0, 0xe4, 0xb0, 0x09}, Setpoint: Fahrenheit10(19), Room: 0x028d, Mode: ModeComfort, Flags: FlagsPaired}
	want := "d030532dc6d0e4b0098d0001048a0296004b028d3b008e0a245f450000e1006400000e00bb8100001d1e"
	if got := hex.EncodeToString(pkt.Bytes()); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestEncodeClampsToModeRange(t *testing.T) {
	p := Protocol{Remote: remote, Now: clockAt(0, 0, 0)}
	for _, tc := range []struct {
		cmd  protocol.Command
		want uint16
	}{
		{protocol.Command{Mode: protocol.Comfort, Comfort: 35}, Fahrenheit10(30)},
		{protocol.Command{Mode: protocol.Comfort, Comfort: 4}, Fahrenheit10(5.5)},
		{protocol.Command{Mode: protocol.Eco, Eco: 25}, Fahrenheit10(19)},
		{protocol.Command{Mode: protocol.Frost, Frost: 12}, Fahrenheit10(10)},
	} {
		frames, err := p.Encode(radiator, tc.cmd)
		if err != nil {
			t.Fatal(err)
		}
		b := frames[0].Payload
		if got := uint16(b[14])<<8 | uint16(b[15]); got != tc.want {
			t.Errorf("%+v: setpoint %d, want %d", tc.cmd, got, tc.want)
		}
	}
}

func TestEncodeErrors(t *testing.T) {
	p := Protocol{Remote: remote}
	if _, err := p.Encode(radiator, protocol.Command{Mode: protocol.Off}); err == nil {
		t.Error("off: no error")
	}
	if _, err := p.Encode(radiator, protocol.Command{Mode: protocol.Auto}); err == nil {
		t.Error("auto: no error")
	}
	if _, err := p.Encode([]byte{0x2e, 0x04}, protocol.Command{Mode: protocol.Comfort, Comfort: 20}); err == nil {
		t.Error("2-byte address: no error")
	}
	if _, err := (Protocol{}).Encode(radiator, protocol.Command{Mode: protocol.Comfort, Comfort: 20}); err == nil {
		t.Error("no remote ID: no error")
	}
}

func TestPairingFrames(t *testing.T) {
	frames, err := Protocol{Remote: remote}.PairingFrames(radiator)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"d030532dc6d0e4b0090000b6e2", "d030532dc6d0e4b0090100b772"}
	if len(frames) != len(want) {
		t.Fatalf("got %d frames, want %d", len(frames), len(want))
	}
	for i, f := range frames {
		if got := hex.EncodeToString(f.Payload); got != want[i] {
			t.Errorf("frame %d: got %s, want %s", i, got, want[i])
		}
	}
}

func TestCapabilities(t *testing.T) {
	caps := Protocol{}.Capabilities()
	for _, m := range caps.Modes {
		if _, ok := modeBytes[m]; !ok {
			t.Errorf("mode %v offered but not encodable", m)
		}
	}
	if !caps.RoomTemp {
		t.Error("RoomTemp should be true")
	}
}

// A room temperature past RoomTempUntil is dropped: the radiator goes back
// to its own sensor.
func TestEncodeStaleRoomTemperature(t *testing.T) {
	p := Protocol{Remote: remote, Now: clockAt(12, 0, 0)}
	room := float32(18.5)
	for _, tc := range []struct {
		name  string
		until time.Time
		flags byte
		room  uint16
	}{
		{"no expiry", time.Time{}, 0x5b, 0x028d},
		{"fresh", time.Date(2026, 12, 11, 12, 0, 1, 0, time.UTC), 0x5b, 0x028d},
		{"stale", time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC), 0x5f, Fahrenheit10(20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames, err := p.Encode(radiator, protocol.Command{Mode: protocol.Comfort, Comfort: 20, RoomTemp: &room, RoomTempUntil: tc.until})
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range frames {
				b := f.Payload
				if b[25] != tc.flags || uint16(b[18])<<8|uint16(b[19]) != tc.room {
					t.Errorf("flags %02x room %04x, want %02x %04x", b[25], uint16(b[18])<<8|uint16(b[19]), tc.flags, tc.room)
				}
			}
		})
	}
}
