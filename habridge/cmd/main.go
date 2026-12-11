// Command habridge exposes the radiators to Home Assistant over MQTT. It
// owns the CC1101, so it replaces the control service rather than running
// beside it.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/habridge"
	"github.com/hatstand/shinywaffle/radio"
	"github.com/hatstand/shinywaffle/scheduler"
	"github.com/jonboulle/clockwork"
)

var (
	configPath = flag.String("config", "habridge.yaml", "Path to the bridge configuration")
	dryRun     = flag.Bool("n", false, "Log radio packets instead of sending them")
)

// logTransmitter stands in for the radio in dry-run mode.
type logTransmitter struct{}

func (logTransmitter) Configure(regs []radio.Reg) error {
	log.Printf("dry run: configure %v", regs)
	return nil
}

func (logTransmitter) Send(p []byte) error {
	log.Printf("dry run: send %x", p)
	return nil
}

// pahoClient adapts a paho client to habridge.Client.
type pahoClient struct {
	c mqtt.Client
}

func (p pahoClient) Publish(topic string, retained bool, payload []byte) error {
	t := p.c.Publish(topic, 1, retained, payload)
	if !t.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("timed out publishing to %s", topic)
	}
	return t.Error()
}

func (p pahoClient) Subscribe(topic string, handler func(string, []byte)) error {
	t := p.c.Subscribe(topic, 1, func(_ mqtt.Client, m mqtt.Message) {
		handler(m.Topic(), m.Payload())
	})
	if !t.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("timed out subscribing to %s", topic)
	}
	return t.Error()
}

func main() {
	flag.Parse()
	cfg, zones, err := habridge.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	var tx radio.Transmitter = logTransmitter{}
	if !*dryRun {
		c, err := shinywaffle.OpenCC1101()
		if err != nil {
			log.Fatalf("opening radio: %v", err)
		}
		defer c.Close()
		tx = c
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	sched := scheduler.New(tx, clockwork.NewRealClock(), shinywaffle.BaseRegisters())
	go sched.Run(ctx)

	availability := habridge.AvailabilityTopic(cfg.MQTT)
	var bridge *habridge.Bridge
	opts := mqtt.NewClientOptions().
		AddBroker(cfg.MQTT.Broker).
		SetClientID(cfg.MQTT.ClientID).
		SetUsername(cfg.MQTT.Username).
		SetPassword(cfg.MQTT.Password).
		SetWill(availability, "offline", 1, true).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(10 * time.Second).
		SetOnConnectHandler(func(mqtt.Client) {
			log.Printf("connected to %s", cfg.MQTT.Broker)
			// Start waits for the broker, which paho can't do from
			// inside this handler. It runs again after every reconnect.
			go func() {
				if err := bridge.Start(); err != nil {
					log.Printf("starting bridge: %v", err)
				}
			}()
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			log.Printf("lost connection to %s: %v", cfg.MQTT.Broker, err)
		})
	client := mqtt.NewClient(opts)
	bridge = habridge.New(cfg.MQTT, zones, pahoClient{client}, sched)

	client.Connect()
	<-ctx.Done()
	client.Publish(availability, 1, true, "offline").WaitTimeout(5 * time.Second)
	client.Disconnect(1000)
}
