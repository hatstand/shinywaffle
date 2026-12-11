// Package radio defines the boundary between radiator protocols and the
// radio hardware, so protocol and bridge code can be tested without a
// CC1101 and the hardware driver can change without touching them.
package radio

// Reg is a single CC1101 configuration register write.
type Reg struct {
	Addr byte
	Val  byte
}

// Transmitter sends packets over the air.
type Transmitter interface {
	// Configure writes registers on top of the radio's base configuration,
	// for protocols whose settings differ from it.
	Configure(regs []Reg) error
	// Send transmits one packet and returns once it has been sent.
	Send(packet []byte) error
}
