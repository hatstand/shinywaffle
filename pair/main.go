package main

import (
	"encoding/hex"
	"flag"
	"log"
	"time"

	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/protocol/legacy"
	"github.com/jonboulle/clockwork"
)

var address = flag.String("address", "", "Address in hexadecimal to pair as")

// clock is replaced in tests so the pairing sequence can be recorded.
var clock = clockwork.NewRealClock()

func main() {
	flag.Parse()

	addr, err := hex.DecodeString(*address)
	if err != nil || len(addr) != 2 {
		log.Fatal("Address must be exactly 2 bytes in hexadecimal")
	}
	pair(addr)
}

func pair(addr []byte) {
	packetCh := make(chan []byte, 10)
	cc1101 := shinywaffle.NewCC1101(packetCh)
	defer cc1101.Close()
	defer close(packetCh)
	cc1101.SetSyncWord(0xd391)

	frames, err := legacy.Protocol{}.PairingFrames(addr)
	if err != nil {
		log.Fatal(err)
	}
	packet := frames[0].Payload

	log.Printf("Pairing as: %x\n", addr)
	for i := 0; i < 10; i++ {
		cc1101.Send(packet)
		cc1101.Send(packet)
		cc1101.Send(packet)
		clock.Sleep(1 * time.Second)
	}
}
