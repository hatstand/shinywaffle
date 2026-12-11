package sniff

import (
	"bytes"
	"strings"
	"testing"
)

func TestCRC16CheckValue(t *testing.T) {
	// CRC-16/CMS (poly 0x8005, init 0xffff, no reflection) check value.
	if got := CRC16([]byte("123456789")); got != 0xaee7 {
		t.Fatalf("CRC16 = %04x, want aee7", got)
	}
}

func TestWhitenSequence(t *testing.T) {
	// Start of the PN9 sequence from TI DN509.
	want := []byte{0xff, 0xe1, 0x1d, 0x9a, 0xed, 0x85, 0x33, 0x24}
	if got := Whiten(make([]byte, len(want))); !bytes.Equal(got, want) {
		t.Fatalf("Whiten(zeros) = % x, want % x", got, want)
	}
}

func TestDescribe(t *testing.T) {
	got := Describe([]byte{0x57, 0x16, 0x0a, 0x2e, 0x04, 0x05, 61, 38, 14})
	want := "command ident=57160a addr=2e04 mode=day day=30.5 night=19.0 frost=7.0"
	if got != want {
		t.Fatalf("Describe = %q, want %q", got, want)
	}
	if Describe([]byte{1, 2, 3}) != "" {
		t.Fatal("Describe should ignore non-9-byte payloads")
	}
}

// onAir builds what the radio would transmit: preamble, sync word twice,
// length, payload and CRC, shifted by an arbitrary number of bits.
func onAir(payload []byte, whiten bool, shift int) []byte {
	pkt := append([]byte{byte(len(payload))}, payload...)
	crc := CRC16(pkt)
	pkt = append(pkt, byte(crc>>8), byte(crc))
	if whiten {
		pkt = Whiten(pkt)
	}
	frame := append([]byte{0xaa, 0xaa, 0xaa, 0xaa, 0xd3, 0x91, 0xd3, 0x91}, pkt...)
	frame = append(frame, 0, 0)
	// Shift right by `shift` bits, prefixing noise-ish zero bits.
	out := make([]byte, len(frame)+1)
	for i := 0; i < len(frame)*8; i++ {
		if bit(frame, i) == 1 {
			j := i + shift
			out[j/8] |= 0x80 >> uint(j%8)
		}
	}
	return out
}

func TestAnalyzeRawFindsPacket(t *testing.T) {
	payload := []byte{0x57, 0x16, 0x0a, 0x2e, 0x04, 0x05, 61, 38, 14}
	for _, tc := range []struct {
		name   string
		whiten bool
		invert bool
		want   string
	}{
		{"plain", false, false, "as plain packet:     len=9 crc=OK"},
		{"whitened", true, false, "as whitened packet:  len=9 crc=OK"},
		{"inverted", false, true, "inverted polarity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := onAir(payload, tc.whiten, 3)
			if tc.invert {
				data = invert(data)
			}
			got := strings.Join(AnalyzeRaw(data), "\n")
			if !strings.Contains(got, tc.want) {
				t.Fatalf("AnalyzeRaw output missing %q:\n%s", tc.want, got)
			}
			if !strings.Contains(got, "addr=2e04 mode=day") {
				t.Fatalf("AnalyzeRaw did not decode payload:\n%s", got)
			}
		})
	}
}

func TestAnalyzeRawUnknownSync(t *testing.T) {
	data := []byte{0x00, 0xaa, 0xaa, 0xaa, 0xab, 0xcd, 0x12, 0x34, 0x09}
	got := strings.Join(AnalyzeRaw(data), "\n")
	if !strings.Contains(got, "candidate sync word") {
		t.Fatalf("expected a candidate sync word, got:\n%s", got)
	}
}

func TestAnalyzeRawNoise(t *testing.T) {
	got := AnalyzeRaw([]byte{0x00, 0xff, 0x0f, 0xf0})
	if len(got) != 1 || !strings.Contains(got[0], "noise") {
		t.Fatalf("expected noise, got %q", got)
	}
}
