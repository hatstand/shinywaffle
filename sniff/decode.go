package sniff

import (
	"fmt"
)

// SyncWord is the CC1101 default sync word, used by the known controllers.
const SyncWord = 0xd391

// CRC16 computes the CC1101 packet CRC (CRC-16, poly 0x8005, init 0xffff,
// MSB first, no final XOR) over the length byte and payload.
func CRC16(data []byte) uint16 {
	crc := uint16(0xffff)
	for _, b := range data {
		for i := 0; i < 8; i++ {
			if ((crc>>8)^uint16(b))&0x80 != 0 {
				crc = (crc << 1) ^ 0x8005
			} else {
				crc <<= 1
			}
			b <<= 1
		}
	}
	return crc
}

// Whiten XORs data with the CC1101 PN9 whitening sequence. Whitening is its
// own inverse so this also de-whitens.
func Whiten(data []byte) []byte {
	out := make([]byte, len(data))
	pn9 := uint16(0x1ff)
	for i, b := range data {
		out[i] = b ^ byte(pn9)
		for j := 0; j < 8; j++ {
			bit := (pn9 ^ (pn9 >> 5)) & 1
			pn9 = (pn9 >> 1) | (bit << 8)
		}
	}
	return out
}

var modeNames = map[byte]string{
	0x03: "night",
	0x05: "day",
	0x09: "frost",
	0x11: "auto",
	0x60: "off",
}

// Describe returns a human readable decoding of a payload in the known
// 9-byte radiator format, or "" if it doesn't look like one.
func Describe(p []byte) string {
	if len(p) != 9 {
		return ""
	}
	kind := "unknown-ident"
	switch {
	case p[0] == 0x57 && p[1] == 0x16 && p[2] == 0x0a:
		kind = "command"
	case p[0] == 0x57 && p[1] == 0x96 && p[2] == 0x0a:
		kind = "pair"
	}
	mode, ok := modeNames[p[5]]
	if !ok {
		mode = fmt.Sprintf("0x%02x?", p[5])
	}
	return fmt.Sprintf("%s ident=%02x%02x%02x addr=%02x%02x mode=%s day=%.1f night=%.1f frost=%.1f",
		kind, p[0], p[1], p[2], p[3], p[4], mode,
		float64(p[6])/2, float64(p[7])/2, float64(p[8])/2)
}

func bit(data []byte, i int) byte {
	return (data[i/8] >> (7 - uint(i%8))) & 1
}

// bitsAt reads n (<= 32) bits starting at bit offset off.
func bitsAt(data []byte, off, n int) uint32 {
	var v uint32
	for i := 0; i < n; i++ {
		v = v<<1 | uint32(bit(data, off+i))
	}
	return v
}

// bytesAt re-aligns data so that the byte at bit offset off becomes byte 0.
func bytesAt(data []byte, off int) []byte {
	n := (len(data)*8 - off) / 8
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(bitsAt(data, off+i*8, 8))
	}
	return out
}

func invert(data []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = ^b
	}
	return out
}

// findSync looks for a 16-bit word at any bit offset and returns the bit
// offset just after it (skipping a repeated copy, as sent in 30/32 mode), or
// -1.
func findSync(data []byte, word uint16) int {
	total := len(data) * 8
	for off := 0; off+16 <= total; off++ {
		if bitsAt(data, off, 16) == uint32(word) {
			end := off + 16
			if end+16 <= total && bitsAt(data, end, 16) == uint32(word) {
				end += 16
			}
			return end
		}
	}
	return -1
}

// findPreamble returns the bit offset just after the longest run of
// alternating bits, if that run is at least minBits long, or -1.
func findPreamble(data []byte, minBits int) int {
	total := len(data) * 8
	bestEnd, bestLen := -1, 0
	run := 1
	for i := 1; i < total; i++ {
		if bit(data, i) != bit(data, i-1) {
			run++
		} else {
			run = 1
		}
		if run > bestLen {
			bestLen = run
			bestEnd = i + 1
		}
	}
	if bestLen < minBits {
		return -1
	}
	return bestEnd
}

// tryPacket interprets b as length byte + payload + 2 CRC bytes.
func tryPacket(b []byte) string {
	if len(b) < 1 {
		return "empty"
	}
	l := int(b[0])
	if 1+l+2 > len(b) {
		return fmt.Sprintf("len=%d (longer than capture, can't check CRC)", l)
	}
	payload := b[1 : 1+l]
	want := CRC16(b[:1+l])
	got := uint16(b[1+l])<<8 | uint16(b[2+l])
	status := "bad"
	if want == got {
		status = "OK"
	}
	s := fmt.Sprintf("len=%d crc=%s payload=% x", l, status, payload)
	if d := Describe(payload); d != "" {
		s += " [" + d + "]"
	}
	return s
}

// AnalyzeRaw looks for a preamble and sync word in a raw (sync-less)
// capture and tries to decode what follows. It returns one line per finding.
func AnalyzeRaw(data []byte) []string {
	var out []string
	for _, c := range []struct {
		name string
		data []byte
	}{{"normal", data}, {"inverted", invert(data)}} {
		end := findSync(c.data, SyncWord)
		if end < 0 {
			continue
		}
		b := bytesAt(c.data, end)
		out = append(out,
			fmt.Sprintf("sync %04x found (%s polarity), ends at bit %d; following bytes: % x", SyncWord, c.name, end, b),
			"  as plain packet:     "+tryPacket(b),
			"  as whitened packet:  "+tryPacket(Whiten(b)),
		)
		return out
	}

	if end := findPreamble(data, 24); end >= 0 {
		total := len(data) * 8
		n := 32
		if end+n > total {
			n = total - end
		}
		out = append(out, fmt.Sprintf(
			"preamble found but no %04x sync word; preamble ends at bit %d, next %d bits: %0*x (candidate sync word); following bytes: % x",
			SyncWord, end, n, (n+3)/4, bitsAt(data, end, n), bytesAt(data, end)))
		return out
	}
	return []string{"no preamble or sync word found (probably noise)"}
}
