package radiotest

import "fmt"

var configRegs = []string{
	"IOCFG2", "IOCFG1", "IOCFG0", "FIFOTHR", "SYNC1", "SYNC0", "PKTLEN", "PKTCTRL1",
	"PKTCTRL0", "ADDR", "CHANNR", "FSCTRL1", "FSCTRL0", "FREQ2", "FREQ1", "FREQ0",
	"MDMCFG4", "MDMCFG3", "MDMCFG2", "MDMCFG1", "MDMCFG0", "DEVIATN", "MCSM2", "MCSM1",
	"MCSM0", "FOCCFG", "BSCFG", "AGCCTRL2", "AGCCTRL1", "AGCCTRL0", "WOREVT1", "WOREVT0",
	"WORCTRL", "FREND1", "FREND0", "FSCAL3", "FSCAL2", "FSCAL1", "FSCAL0", "RCCTRL1",
	"RCCTRL0", "FSTEST", "PTEST", "AGCTEST", "TEST2", "TEST1", "TEST0",
}

var strobes = map[byte]string{
	0x30: "SRES", 0x31: "SFSTXON", 0x32: "SXOFF", 0x33: "SCAL", 0x34: "SRX", 0x35: "STX",
	0x36: "SIDLE", 0x38: "SWOR", 0x39: "SPWD", 0x3a: "SFRX", 0x3b: "SFTX", 0x3c: "SWORRST",
	0x3d: "SNOP",
}

var statusRegs = map[byte]string{
	0x30: "PARTNUM", 0x31: "VERSION", 0x32: "FREQEST", 0x33: "LQI", 0x34: "RSSI",
	0x35: "MARCSTATE", 0x36: "WORTIME1", 0x37: "WORTIME0", 0x38: "PKTSTATUS",
	0x39: "VCO_VC_DAC", 0x3a: "TXBYTES", 0x3b: "RXBYTES", 0x3c: "RCCTRL1_STATUS",
	0x3d: "RCCTRL0_STATUS",
}

// Describe explains an SPI transfer using the CC1101 header byte rules from
// the datasheet (section 10). It is only a comment for people reading
// transcripts: the bytes themselves are what the golden files check.
func Describe(data []byte) string {
	if len(data) == 0 {
		return "empty"
	}
	h := data[0]
	read := h&0x80 != 0
	burst := h&0x40 != 0
	addr := h & 0x3f
	rw := "write"
	if read {
		rw = "read"
	}
	switch {
	case addr == 0x3e:
		return fmt.Sprintf("%s PATABLE", rw)
	case addr == 0x3f:
		if burst {
			return fmt.Sprintf("%s %sFIFO burst, %d bytes", rw, fifo(read), len(data)-1)
		}
		return fmt.Sprintf("%s %sFIFO byte", rw, fifo(read))
	case addr >= 0x30:
		if read && burst {
			return "read status " + statusRegs[addr]
		}
		if len(data) == 2 && data[1] == 0 {
			return "strobe " + strobes[addr]
		}
		return fmt.Sprintf("strobe %s with extra byte", strobes[addr])
	case int(addr) < len(configRegs):
		name := configRegs[addr]
		if burst {
			return fmt.Sprintf("%s burst from %s, %d bytes", rw, name, len(data)-1)
		}
		if read {
			return "read " + name
		}
		if len(data) == 2 {
			return fmt.Sprintf("write %s = 0x%02x", name, data[1])
		}
		return "write " + name
	default:
		return fmt.Sprintf("%s unknown register 0x%02x", rw, addr)
	}
}

func fifo(read bool) string {
	if read {
		return "RX"
	}
	return "TX"
}
