// Package habridge exposes radiator zones to Home Assistant over MQTT, with
// MQTT discovery so the entities appear without any Home Assistant
// configuration. Commands from Home Assistant go to a scheduler, which owns
// the radio.
package habridge

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/scheduler"
)

// Client is the part of an MQTT client the bridge needs.
type Client interface {
	Publish(topic string, retained bool, payload []byte) error
	Subscribe(topic string, handler func(topic string, payload []byte)) error
}

// Sender is the part of the scheduler the bridge needs.
type Sender interface {
	Set(z scheduler.Zone, cmd protocol.Command) error
	Resend(name string) error
}

// Values for State.Power, State.HVAC and State.Preset, as Home Assistant
// names them.
const (
	PowerOn  = "ON"
	PowerOff = "OFF"

	HVACHeat = "heat"
	HVACOff  = "off"
	HVACAuto = "auto"

	PresetComfort = "comfort"
	PresetEco     = "eco"
	PresetAway    = "away"
)

// State is a zone's settings as Home Assistant sees them. It is published
// retained, so it survives restarts of both the bridge and Home Assistant,
// and the bridge restores it on start-up.
type State struct {
	Power   string  `json:"power,omitempty"`
	HVAC    string  `json:"hvac,omitempty"`
	Preset  string  `json:"preset,omitempty"`
	Comfort float32 `json:"comfort"`
	Eco     float32 `json:"eco"`
	Frost   float32 `json:"frost"`
	// Target is the temperature of the active preset, for display.
	Target float32 `json:"target"`
	// Room is the room temperature Home Assistant last sent a room-fed
	// zone. It is published for display but never restored, since it
	// would be stale.
	Room      *float32  `json:"room,omitempty"`
	RoomUntil time.Time `json:"-"`
}

// RoomTempTimeout is how long a room temperature from Home Assistant is
// used for. After that the radiators go back to their own sensors until
// the next one arrives, so a dead sensor or automation can't leave them
// regulating on an old reading.
const RoomTempTimeout = time.Hour

// Switch-mode temperatures, matching the original controller: on is
// comfort at 30°C, off is frost at 10°C.
var switchState = State{Comfort: 30, Eco: 30, Frost: 10}

func defaultState(z Zone) State {
	if z.Mode == ModeSwitch {
		s := switchState
		s.Power = PowerOff
		return s
	}
	return State{HVAC: HVACOff, Preset: PresetComfort, Comfort: 20, Eco: 17, Frost: 10}
}

// Bridge connects zones to Home Assistant.
type Bridge struct {
	cfg    MQTTConfig
	client Client
	sender Sender
	now    func() time.Time

	mu      sync.Mutex
	zones   map[string]*zone
	ordered []*zone
}

type zone struct {
	Zone
	state State
	// known is true once the zone has a state from Home Assistant or from
	// its retained state topic. Until then nothing is sent, so a restart
	// never changes what the radiators are doing.
	known bool
}

// New returns a bridge for zones.
func New(cfg MQTTConfig, zones []Zone, client Client, sender Sender) *Bridge {
	b := &Bridge{cfg: cfg, client: client, sender: sender, now: time.Now, zones: map[string]*zone{}}
	for _, z := range zones {
		zz := &zone{Zone: z, state: defaultState(z)}
		b.zones[z.ID] = zz
		b.ordered = append(b.ordered, zz)
	}
	return b
}

// AvailabilityTopic is where the bridge says whether it is online. Set
// "offline" as the MQTT client's last will on this topic, retained.
func AvailabilityTopic(cfg MQTTConfig) string {
	return cfg.TopicPrefix + "/status"
}

// AvailabilityTopic is AvailabilityTopic for this bridge's configuration.
func (b *Bridge) AvailabilityTopic() string {
	return AvailabilityTopic(b.cfg)
}

func (b *Bridge) topic(z *zone, parts ...string) string {
	return strings.Join(append([]string{b.cfg.TopicPrefix, z.ID}, parts...), "/")
}

// Start publishes discovery and availability, and subscribes to commands
// and to each zone's retained state. Call it again after reconnecting.
func (b *Bridge) Start() error {
	for _, z := range b.ordered {
		if err := b.discover(z); err != nil {
			return err
		}
		z := z
		subs := map[string]func([]byte){
			b.topic(z, "state"):  func(p []byte) { b.restore(z, p) },
			b.topic(z, "resend"): func([]byte) { b.resend(z) },
		}
		if z.Mode == ModeSwitch {
			subs[b.topic(z, "power", "set")] = func(p []byte) { b.command(z, func(s *State) error { return setPower(s, string(p)) }) }
		} else {
			subs[b.topic(z, "mode", "set")] = func(p []byte) { b.command(z, func(s *State) error { return setHVAC(s, string(p)) }) }
			subs[b.topic(z, "preset", "set")] = func(p []byte) { b.command(z, func(s *State) error { return setPreset(s, string(p)) }) }
			subs[b.topic(z, "temperature", "set")] = func(p []byte) { b.command(z, func(s *State) error { return b.setTemperature(z, s, string(p)) }) }
		}
		if z.Mode == ModeRoomFed {
			subs[b.topic(z, "room_temperature", "set")] = func(p []byte) { b.roomTemperature(z, string(p)) }
		}
		for t, h := range subs {
			h := h
			if err := b.client.Subscribe(t, func(_ string, p []byte) { h(p) }); err != nil {
				return fmt.Errorf("subscribing to %s: %w", t, err)
			}
		}
	}
	return b.client.Publish(b.AvailabilityTopic(), true, []byte("online"))
}

// restore adopts a zone's retained state once, at start-up.
func (b *Bridge) restore(z *zone, payload []byte) {
	b.mu.Lock()
	if z.known {
		b.mu.Unlock()
		return
	}
	var s State
	if err := json.Unmarshal(payload, &s); err != nil {
		b.mu.Unlock()
		log.Printf("zone %s: ignoring unreadable retained state: %v", z.Name, err)
		return
	}
	// A retained room temperature is stale; keep any fresher one.
	s.Room, s.RoomUntil = z.state.Room, z.state.RoomUntil
	z.state = s
	z.known = true
	b.mu.Unlock()
	log.Printf("zone %s: restored state %s", z.Name, payload)
	b.apply(z, s)
}

func (b *Bridge) command(z *zone, change func(*State) error) {
	b.mu.Lock()
	s := z.state
	if err := change(&s); err != nil {
		b.mu.Unlock()
		log.Printf("zone %s: %v", z.Name, err)
		return
	}
	z.state = s
	z.known = true
	b.mu.Unlock()
	b.apply(z, s)
}

// roomTemperature takes a room temperature in °C for a room-fed zone. It is
// sent straight away, unless the zone has no state yet, in which case it
// waits to go with the first command.
func (b *Bridge) roomTemperature(z *zone, p string) {
	var t float32
	if _, err := fmt.Sscanf(p, "%g", &t); err != nil {
		log.Printf("zone %s: room temperature %q: %v", z.Name, p, err)
		return
	}
	if t < -10 || t > 50 {
		log.Printf("zone %s: ignoring room temperature %g", z.Name, t)
		return
	}
	b.mu.Lock()
	z.state.Room = &t
	z.state.RoomUntil = b.now().Add(RoomTempTimeout)
	s, known := z.state, z.known
	b.mu.Unlock()
	if known {
		b.apply(z, s)
	}
}

func (b *Bridge) resend(z *zone) {
	if err := b.sender.Resend(z.Name); err != nil {
		log.Printf("zone %s: resend: %v", z.Name, err)
	}
}

// apply sends the state to the radiators and publishes it.
func (b *Bridge) apply(z *zone, s State) {
	cmd := z.command(s)
	if err := b.sender.Set(scheduler.Zone{Name: z.Name, Protocol: z.Protocol, Addresses: z.Addresses}, cmd); err != nil {
		log.Printf("zone %s: %v", z.Name, err)
		return
	}
	s.Target = target(s)
	payload, err := json.Marshal(s)
	if err != nil {
		log.Printf("zone %s: %v", z.Name, err)
		return
	}
	if err := b.client.Publish(b.topic(z, "state"), true, payload); err != nil {
		log.Printf("zone %s: publishing state: %v", z.Name, err)
	}
}

// command turns Home Assistant state into a radio command.
func (z *zone) command(s State) protocol.Command {
	cmd := protocol.Command{Comfort: s.Comfort, Eco: s.Eco, Frost: s.Frost}
	if z.Mode == ModeRoomFed && s.Room != nil {
		cmd.RoomTemp = s.Room
		cmd.RoomTempUntil = s.RoomUntil
	}
	if z.Mode == ModeSwitch {
		if s.Power == PowerOn {
			cmd.Mode = protocol.Comfort
		} else {
			cmd.Mode = z.Off
		}
		return cmd
	}
	switch s.HVAC {
	case HVACAuto:
		cmd.Mode = protocol.Auto
	case HVACHeat:
		switch s.Preset {
		case PresetEco:
			cmd.Mode = protocol.Eco
		case PresetAway:
			cmd.Mode = protocol.Frost
		default:
			cmd.Mode = protocol.Comfort
		}
	default:
		cmd.Mode = z.Off
	}
	return cmd
}

func target(s State) float32 {
	switch s.Preset {
	case PresetEco:
		return s.Eco
	case PresetAway:
		return s.Frost
	}
	return s.Comfort
}

func setPower(s *State, p string) error {
	if p != PowerOn && p != PowerOff {
		return fmt.Errorf("unknown power command %q", p)
	}
	s.Power = p
	return nil
}

func setHVAC(s *State, p string) error {
	switch p {
	case HVACHeat, HVACOff, HVACAuto:
		s.HVAC = p
		return nil
	}
	return fmt.Errorf("unknown mode %q", p)
}

func setPreset(s *State, p string) error {
	switch p {
	case PresetComfort, PresetEco, PresetAway:
		s.Preset = p
		// Choosing a preset means heating with it.
		s.HVAC = HVACHeat
		return nil
	}
	return fmt.Errorf("unknown preset %q", p)
}

func (b *Bridge) setTemperature(z *zone, s *State, p string) error {
	var t float32
	if _, err := fmt.Sscanf(p, "%g", &t); err != nil {
		return fmt.Errorf("temperature %q: %w", p, err)
	}
	caps := z.Protocol.Capabilities()
	if t < caps.MinTemp || t > caps.MaxTemp {
		return fmt.Errorf("temperature %g outside %g to %g", t, caps.MinTemp, caps.MaxTemp)
	}
	switch s.Preset {
	case PresetEco:
		s.Eco = t
	case PresetAway:
		s.Frost = t
	default:
		s.Comfort = t
	}
	return nil
}
