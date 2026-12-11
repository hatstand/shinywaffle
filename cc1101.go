package shinywaffle

import (
	"context"
	"flag"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/hatstand/shinywaffle/config"
	"github.com/hatstand/shinywaffle/hwio"
	"github.com/hatstand/shinywaffle/radio"
	"github.com/jonboulle/clockwork"
)

var gdo0pin = flag.Int("gdo0", 25, "GPIO pin connected to CC1101 GDO0 (BCM numbering)")
var gdo2pin = flag.Int("gdo2", 24, "GPIO pin connected to CC1101 GDO2 (BCM numbering)")

const (
	// Read/write flags.
	WRITE_SINGLE_BYTE = 0x00
	WRITE_BURST       = 0x40
	READ_SINGLE_BYTE  = 0x80
	READ_BURST        = 0xc0

	BYTES_IN_RXFIFO = 0x7f
	RXFIFO          = 0x3f
	TXFIFO          = 0x3f
	OVERFLOW        = 0x80

	// Bitmask for reading state out of chip status byte.
	STATE = 0x70

	CRC_OK      = 0x80
	RSSI        = 0
	LQI         = 1
	RSSI_OFFSET = 74

	// Strobes
	SRES  = 0x30 // Reset
	SRX   = 0x34 // Set receive mode
	STX   = 0x35 // Set transmit mode
	SIDLE = 0x36
	SFRX  = 0x3a // Flush RX FIFO buffer
	SFTX  = 0x3b // Flush TX FIFO buffer
	SNOP  = 0x3d

	// Status Registers
	PARTNUM = 0xf0
	VERSION = 0xf1
	RXBYTES = 0x3b

	// Config Registers
	IOCFG2 = 0x00
	IOCFG1 = 0x01
	IOCFG0 = 0x02

	FIFOTHR = 0x03

	SYNC1 = 0x04
	SYNC0 = 0x05

	PKTLEN   = 0x06
	PKTCTRL1 = 0x07
	PKTCTRL0 = 0x08

	ADDR = 0x09

	CHANNR  = 0x0a
	FSCTRL1 = 0x0b
	FSCTRL0 = 0x0c

	FREQ2 = 0x0d
	FREQ1 = 0x0e
	FREQ0 = 0x0f

	MDMCFG4 = 0x10
	MDMCFG3 = 0x11
	MDMCFG2 = 0x12
	MDMCFG1 = 0x13
	MDMCFG0 = 0x14

	DEVIATN = 0x15

	MCSM2 = 0x16
	MCSM1 = 0x17
	MCSM0 = 0x18

	FOCCFG = 0x19
	BSCFG  = 0x1a

	AGCCTRL2 = 0x1b
	AGCCTRL1 = 0x1c
	AGCCTRL0 = 0x1d

	WOREVT1 = 0x1e
	WOREVT0 = 0x1f
	WORCTRL = 0x20

	FREND1 = 0x21
	FREND0 = 0x22

	FSCAL3 = 0x23
	FSCAL2 = 0x24
	FSCAL1 = 0x25
	FSCAL0 = 0x26

	RCCTRL1 = 0x27
	RCCTRL0 = 0x28

	FSTEST  = 0x29
	PTEST   = 0x2a
	AGCTEST = 0x2b
	TEST2   = 0x2c
	TEST1   = 0x2d
	TEST0   = 0x2e
)

// Status registers. These are read with the burst bit set, which these
// constants already include: reading 0x30-0x3d without it issues a command
// strobe instead.
const (
	RSSI_STATUS      = 0xf4
	MARCSTATE_STATUS = 0xf5
	PKTSTATUS_STATUS = 0xf8
	RXBYTES_STATUS   = 0xfb
)

// MARCSTATE values (low 5 bits of MARCSTATE_STATUS).
const (
	MARCSTATE_IDLE            = 0x01
	MARCSTATE_RX              = 0x0d
	MARCSTATE_RX_END          = 0x0e
	MARCSTATE_RX_RST          = 0x0f
	MARCSTATE_RXFIFO_OVERFLOW = 0x11
)

// ConvertRSSI converts a raw RSSI register or status byte to dBm.
func ConvertRSSI(raw byte) int {
	return convertRSSI(int(raw))
}

// Copied from TI datasheet.
func convertRSSI(rssi int) int {
	if rssi >= 128 {
		return (rssi-256)/2 - RSSI_OFFSET
	} else {
		return rssi/2 - RSSI_OFFSET
	}
}

type CC1101 struct {
	bus hwio.SPIBus
	// Configured to emit a rising edge on receiving packets that pass the CRC check.
	// See IOCFG0.
	gdo0 hwio.Pin
	// Configured to emit a rising edge when the sync word has been transmitted
	// and to emit a falling edge once a packet has been transmitted.
	// See IOCFG2.
	gdo2 hwio.Pin
	lock sync.Mutex
}

// Hardware is the boundary between this package and the Raspberry Pi: SPI,
// GPIO and time. Production uses periph.io (via hwio) and the real clock; tests swap it with
// SetHardwareForTest to record every interaction with the radio.
type Hardware struct {
	InitSPI   func() error
	InitGPIO  func() error
	CloseSPI  func() error
	CloseGPIO func() error
	NewSPIBus func(mode, channel byte, speed, bpw, delay int) (hwio.SPIBus, error)
	NewPin    func(n int) (hwio.Pin, error)
	Clock     clockwork.Clock
}

var defaultHardware = Hardware{
	InitSPI:   hwio.Init,
	InitGPIO:  hwio.Init,
	CloseSPI:  hwio.Close,
	CloseGPIO: hwio.Close,
	NewSPIBus: hwio.OpenSPI,
	NewPin:    hwio.OpenPin,
	Clock:     clockwork.NewRealClock(),
}

var hw = defaultHardware

// SetHardwareForTest replaces the hardware layer and returns a function that
// restores the real one. Only for tests.
func SetHardwareForTest(h Hardware) (restore func()) {
	hw = h
	return func() { hw = defaultHardware }
}

// openHardware initialises SPI and the GDO pins without touching the radio.
func openHardware() (*CC1101, error) {
	if err := hw.InitSPI(); err != nil {
		return nil, err
	}
	if err := hw.InitGPIO(); err != nil {
		return nil, err
	}

	gdo0, err := hw.NewPin(*gdo0pin)
	if err != nil {
		return nil, err
	}
	if err := gdo0.In(); err != nil {
		return nil, err
	}

	gdo2, err := hw.NewPin(*gdo2pin)
	if err != nil {
		return nil, err
	}
	if err := gdo2.In(); err != nil {
		return nil, err
	}

	// SPI mode 0, /dev/spidev0.0, 50 kHz, 8 bits per word, no delay.
	bus, err := hw.NewSPIBus(0, 0, 50000, 8, 0)
	if err != nil {
		return nil, err
	}

	return &CC1101{
		bus:  bus,
		gdo0: gdo0,
		gdo2: gdo2,
	}, nil
}

// OpenCC1101 resets and configures the radio with the default settings but,
// unlike NewCC1101, does not start receiving and returns errors instead of
// panicking.
func OpenCC1101() (*CC1101, error) {
	c, err := openHardware()
	if err != nil {
		return nil, err
	}
	if err := c.Reset(); err != nil {
		c.Close()
		return nil, err
	}
	// Give the chip time to come back up after the reset.
	hw.Clock.Sleep(time.Millisecond)
	if err := c.SelfTest(); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.Init(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func NewCC1101(packetCh chan<- []byte) CC1101 {
	c, err := openHardware()
	if err != nil {
		panic(err)
	}
	cc1101 := CC1101{bus: c.bus, gdo0: c.gdo0, gdo2: c.gdo2}
	cc1101.Reset()
	cc1101.SelfTest()
	cc1101.Init()

	if packetCh != nil {
		cc1101.SetIdle()
		cc1101.SetRx()

		log.Print("Waiting for packets...")
		cc1101.gdo0.Watch(hwio.EdgeRising, func() {
			log.Println("Packet arrived")
			defer cc1101.SetRx()
			defer cc1101.SetIdle()

			recv, err := cc1101.Receive()
			if err != nil {
				log.Println("Failed to receive: ", err)
			} else {
				packetCh <- recv
			}
		})
	}

	return cc1101
}

func (c *CC1101) Close() {
	c.Strobe(SRES)
	c.bus.Close()
	c.gdo0.Close()
	c.gdo2.Close()
	hw.CloseGPIO()
	hw.CloseSPI()
}

func (cc1101 *CC1101) Strobe(address byte) (byte, error) {
	data := []byte{address, 0x00}
	err := cc1101.bus.TransferAndReceiveData(data)
	if err != nil {
		return 0, err
	}
	return data[0], nil
}

func (cc1101 *CC1101) ReadSingleByte(address byte) (byte, error) {
	data := []byte{address | READ_SINGLE_BYTE, 0x00}
	err := cc1101.bus.TransferAndReceiveData(data)
	if err != nil {
		return 0x00, err
	}
	return data[1], nil
}

func (c *CC1101) ReadBurst(address byte, num byte) ([]byte, error) {
	var buf []byte

	for i := byte(0); i < num+1; i++ {
		addr := (address + i*8) | READ_BURST
		buf = append(buf, addr)
	}

	err := c.bus.TransferAndReceiveData(buf)
	if err != nil {
		return nil, err
	}
	return buf[1:], nil
}

// ReadFIFO reads n bytes from the RX FIFO in a single burst.
func (c *CC1101) ReadFIFO(n int) ([]byte, error) {
	buf := make([]byte, n+1)
	buf[0] = RXFIFO | READ_BURST
	if err := c.bus.TransferAndReceiveData(buf); err != nil {
		return nil, err
	}
	return buf[1:], nil
}

func (cc1101 *CC1101) WriteSingleByte(address byte, in byte) error {
	data := []byte{address | WRITE_SINGLE_BYTE, in}
	return cc1101.bus.TransferAndReceiveData(data)
}

func (c *CC1101) WriteBurst(address byte, data []byte) error {
	var buf []byte
	buf = append(buf, address|WRITE_BURST)
	buf = append(buf, data...)
	err := c.bus.TransferAndReceiveData(buf)
	if err != nil {
		return err
	}
	return nil
}

func (cc1101 *CC1101) Reset() error {
	_, err := cc1101.Strobe(SRES)
	return err
}

// baseRegisters is the radio's base configuration, written by Init in this
// order. It is set up for the legacy radiators.
var baseRegisters = []radio.Reg{
	{Addr: FSCTRL1, Val: config.FSCTRL1},
	{Addr: FSCTRL0, Val: config.FSCTRL0},
	{Addr: FREQ2, Val: config.FREQ2},
	{Addr: FREQ1, Val: config.FREQ1},
	{Addr: FREQ0, Val: config.FREQ0},
	{Addr: MDMCFG4, Val: config.MDMCFG4},
	{Addr: MDMCFG3, Val: config.MDMCFG3},
	{Addr: MDMCFG2, Val: config.MDMCFG2},
	{Addr: MDMCFG1, Val: config.MDMCFG1},
	{Addr: MDMCFG0, Val: config.MDMCFG0},
	{Addr: CHANNR, Val: config.CHANNR},
	{Addr: DEVIATN, Val: config.DEVIATN},
	{Addr: FREND1, Val: config.FREND1},
	{Addr: FREND0, Val: config.FREND0},
	{Addr: MCSM0, Val: config.MCSM0},
	{Addr: FOCCFG, Val: config.FOCCFG},
	{Addr: BSCFG, Val: config.BSCFG},
	{Addr: AGCCTRL2, Val: config.AGCCTRL2},
	{Addr: AGCCTRL1, Val: config.AGCCTRL1},
	{Addr: AGCCTRL0, Val: config.AGCCTRL0},
	{Addr: FSCAL3, Val: config.FSCAL3},
	{Addr: FSCAL2, Val: config.FSCAL2},
	{Addr: FSCAL1, Val: config.FSCAL1},
	{Addr: FSCAL0, Val: config.FSCAL0},
	{Addr: FSTEST, Val: config.FSTEST},
	{Addr: TEST2, Val: config.TEST2},
	{Addr: TEST1, Val: config.TEST1},
	{Addr: TEST0, Val: config.TEST0},
	{Addr: IOCFG2, Val: config.IOCFG2},
	{Addr: IOCFG1, Val: config.IOCFG1},
	{Addr: IOCFG0, Val: config.IOCFG0},
	{Addr: PKTCTRL1, Val: config.PKTCTRL1},
	{Addr: PKTCTRL0, Val: config.PKTCTRL0},
	{Addr: ADDR, Val: config.ADDR},
	{Addr: PKTLEN, Val: config.PKTLEN},
}

// BaseRegisters returns the radio's base configuration, so that code which
// changes registers for another protocol can put them back.
func BaseRegisters() []radio.Reg {
	return append([]radio.Reg(nil), baseRegisters...)
}

func (c *CC1101) Init() error {
	for _, r := range baseRegisters {
		c.WriteSingleByte(r.Addr, r.Val)
	}
	return nil
}

func (cc1101 *CC1101) SelfTest() error {
	version, err := cc1101.ReadSingleByte(VERSION)
	if err != nil {
		return err
	}
	log.Printf("Version: 0x%x", version)
	partnum, err := cc1101.ReadSingleByte(PARTNUM)
	if err != nil {
		return err
	}
	log.Printf("Partnum: 0x%x", partnum)

	if version != 0x14 || partnum != 0x00 {
		return fmt.Errorf("Self test failed.\nGot Version: 0x%x Partnum: 0x%x", version, partnum)
	}
	return nil
}

// Configure writes each register in order. It implements radio.Transmitter.
func (c *CC1101) Configure(regs []radio.Reg) error {
	for _, r := range regs {
		if err := c.WriteSingleByte(r.Addr, r.Val); err != nil {
			return fmt.Errorf("writing register 0x%02x: %w", r.Addr, err)
		}
	}
	return nil
}

var _ radio.Transmitter = (*CC1101)(nil)

func (cc1101 *CC1101) SetSyncWord(word uint16) error {
	err := cc1101.WriteSingleByte(SYNC1, byte(word>>8))
	if err != nil {
		return err
	}
	return cc1101.WriteSingleByte(SYNC0, byte(word&0xff))
}

func (c *CC1101) SetState(state byte) error {
	_, err := c.Strobe(state)
	// Worst case state change is ~1ms for IDLE -> RX with calibration.
	// This was time.Sleep(1), which is 1ns, not 1ms.
	hw.Clock.Sleep(time.Millisecond)
	return err
}

func (c *CC1101) SetRx() error {
	return c.SetState(SRX)
}

func (c *CC1101) SetTx() error {
	return c.SetState(STX)
}

func (c *CC1101) SetIdle() error {
	return c.SetState(SIDLE)
}

func (c *CC1101) FlushRx() {
	c.SetState(SIDLE)
	c.Strobe(SFRX)
}

func (c *CC1101) Receive() ([]byte, error) {
	c.lock.Lock()
	defer c.lock.Unlock()

	rxbytes, err := c.ReadSingleByte(RXBYTES)
	if err != nil {
		return nil, err
	}
	// Flush RX buffer.
	defer c.FlushRx()

	if rxbytes&OVERFLOW > 0 {
		return nil, fmt.Errorf("FIFO Overflow")
	}

	if rxbytes&BYTES_IN_RXFIFO > 0 {
		numBytes, err := c.ReadSingleByte(RXFIFO)
		if err != nil {
			return nil, err
		}
		var recv []byte
		if numBytes > 0 {
			recv, err = c.ReadBurst(RXFIFO, numBytes)
			if err != nil {
				return nil, err
			}
		}
		_, err = c.ReadBurst(RXFIFO, 2)
		if err != nil {
			return nil, err
		}

		return recv, nil
	} else {
		return []byte{}, nil
	}
}

func (c *CC1101) Send(packet []byte) error {
	c.lock.Lock()
	defer c.lock.Unlock()

	if len(packet) > 60 {
		return fmt.Errorf("Packet too long: %d", len(packet))
	}
	if err := c.WriteSingleByte(TXFIFO, byte(len(packet))); err != nil {
		return err
	}
	if err := c.WriteBurst(TXFIFO, packet); err != nil {
		return err
	}

	c.SetTx()
	defer c.Strobe(SFTX)
	defer c.Strobe(SIDLE)

	ctx, cancel := clockwork.WithTimeout(context.Background(), hw.Clock, 5*time.Second)
	defer cancel()
	// Buffered and never blocking, so a late edge after a timeout cannot
	// wedge the watcher (StopWatching waits for the handler to return).
	doneCh := make(chan interface{}, 1)
	if err := c.gdo2.Watch(hwio.EdgeFalling, func() {
		select {
		case doneCh <- nil:
		default:
		}
	}); err != nil {
		return fmt.Errorf("Error waiting for packet send: %w", err)
	}
	// Watch should always be unregistered.
	defer func() {
		if err := c.gdo2.StopWatching(); err != nil {
			log.Printf("failed to stop watching GDO2: %v", err)
		}
	}()

	for {
		select {
		case <-doneCh:
			return nil
		case <-ctx.Done():
			return fmt.Errorf("Timed out waiting for packet send")
		}
	}
}
