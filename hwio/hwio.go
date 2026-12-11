// Package hwio is the small slice of SPI and GPIO that the CC1101 driver
// needs, with a production implementation on periph.io.
//
// The interfaces are deliberately narrow so that the radiotest package can
// record every call in a transcript and the unit tests can mock them.
package hwio

// SPIBus is an open SPI connection.
type SPIBus interface {
	// TransferAndReceiveData sends data and replaces it, byte for byte, with
	// what was clocked in at the same time (full duplex).
	TransferAndReceiveData(data []byte) error
	Close() error
}

// Edge selects which transition of a pin Watch waits for.
type Edge string

// The edges a pin can be watched for. The values are what the hardware
// transcripts print.
const (
	EdgeRising  Edge = "rising"
	EdgeFalling Edge = "falling"
)

// Pin is a GPIO pin used as an input.
type Pin interface {
	// In makes the pin an input, with its pull resistor unchanged and no edge
	// detection.
	In() error
	// Watch turns on edge detection and calls handler, from another
	// goroutine, each time the edge is seen, until StopWatching. Only edges
	// after Watch is called count.
	Watch(edge Edge, handler func()) error
	// StopWatching turns edge detection off. Once it returns, handler is not
	// called again.
	StopWatching() error
	Close() error
}
