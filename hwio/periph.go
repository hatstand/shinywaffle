package hwio

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"periph.io/x/conn/v3/gpio"
	"periph.io/x/conn/v3/physic"
	"periph.io/x/conn/v3/spi"
	"periph.io/x/conn/v3/spi/spireg"
	"periph.io/x/host/v3"
	"periph.io/x/host/v3/gpioioctl"
)

// Init loads the periph.io host drivers. It is safe to call more than once.
func Init() error {
	_, err := host.Init()
	return err
}

// Close is a no-op: periph.io has nothing global to release. It exists to
// mirror Init.
func Close() error { return nil }

// OpenSPI opens /dev/spidev0.<channel> with the given SPI mode, clock speed
// in Hz and bits per word. delay is the kernel's per-transfer delay in
// microseconds, which periph.io does not support, so it must be 0.
func OpenSPI(mode, channel byte, speed, bpw, delay int) (SPIBus, error) {
	if delay != 0 {
		return nil, fmt.Errorf("hwio: SPI transfer delay %dus is not supported", delay)
	}
	name := fmt.Sprintf("SPI0.%d", channel)
	port, err := spireg.Open(name)
	if err != nil {
		return nil, fmt.Errorf("hwio: opening %s: %w", name, err)
	}
	conn, err := port.Connect(physic.Frequency(speed)*physic.Hertz, spi.Mode(mode), bpw)
	if err != nil {
		port.Close()
		return nil, fmt.Errorf("hwio: configuring %s: %w", name, err)
	}
	return &periphBus{port: port, conn: conn}, nil
}

type periphBus struct {
	port spi.PortCloser
	conn spi.Conn
}

func (b *periphBus) TransferAndReceiveData(data []byte) error {
	r := make([]byte, len(data))
	if err := b.conn.Tx(data, r); err != nil {
		return err
	}
	copy(data, r)
	return nil
}

func (b *periphBus) Close() error { return b.port.Close() }

// OpenPin returns BCM GPIO n, through the Linux GPIO character device.
//
// It uses gpioioctl directly rather than the bcm283x driver because, when
// /dev/gpiomem is available, bcm283x leaves the kernel's edge detection on
// after In(..., NoEdge), so edges seen between two watches would queue up and
// wake the next one early.
func OpenPin(n int) (Pin, error) {
	if len(gpioioctl.Chips) == 0 {
		return nil, errors.New("hwio: no GPIO chips; was Init called?")
	}
	chip := gpioioctl.Chips[0]
	if n < 0 || n >= chip.LineCount() {
		return nil, fmt.Errorf("hwio: GPIO%d is not on %s", n, chip.Name())
	}
	return &periphPin{line: chip.ByNumber(n)}, nil
}

type periphPin struct {
	line *gpioioctl.GPIOLine

	mu   sync.Mutex
	stop chan struct{} // closed by StopWatching
	done chan struct{} // closed when the watch goroutine has exited
}

func (p *periphPin) In() error {
	return p.line.In(gpio.PullNoChange, gpio.NoEdge)
}

func (p *periphPin) Watch(edge Edge, handler func()) error {
	var e gpio.Edge
	switch edge {
	case EdgeRising:
		e = gpio.RisingEdge
	case EdgeFalling:
		e = gpio.FallingEdge
	default:
		return fmt.Errorf("hwio: unsupported edge %q", edge)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stop != nil {
		return fmt.Errorf("hwio: %s is already being watched", p.line.Name())
	}
	if err := p.line.In(gpio.PullNoChange, e); err != nil {
		return err
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	p.stop, p.done = stop, done
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// A bounded wait, so that a Halt that lands just before
			// WaitForEdge resets the read deadline still ends the loop soon.
			if !p.line.WaitForEdge(time.Second) {
				continue
			}
			select {
			case <-stop:
				return
			default:
			}
			handler()
		}
	}()
	return nil
}

func (p *periphPin) StopWatching() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stop == nil {
		return nil
	}
	close(p.stop)
	// Interrupt a pending WaitForEdge, repeatedly in case the goroutine was
	// about to start a new one.
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for waiting := true; waiting; {
		p.line.Halt()
		select {
		case <-p.done:
			waiting = false
		case <-tick.C:
		}
	}
	p.stop, p.done = nil, nil
	// Turn the kernel's edge detection off so nothing queues up until the
	// next Watch.
	return p.line.In(gpio.PullNoChange, gpio.NoEdge)
}

func (p *periphPin) Close() error {
	if err := p.StopWatching(); err != nil {
		return err
	}
	p.line.Close()
	return nil
}
