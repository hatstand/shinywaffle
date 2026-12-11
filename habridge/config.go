package habridge

import (
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/protocol/legacy"
	"github.com/hatstand/shinywaffle/protocol/tempco"
	"gopkg.in/yaml.v3"
)

// Config is the bridge's configuration file.
type Config struct {
	MQTT  MQTTConfig   `yaml:"mqtt"`
	Zones []ZoneConfig `yaml:"zones"`
}

// MQTTConfig says where Home Assistant's broker is. Broker, Username and
// Password can be overridden with the MQTT_BROKER, MQTT_USERNAME and
// MQTT_PASSWORD environment variables.
type MQTTConfig struct {
	Broker          string `yaml:"broker"`
	Username        string `yaml:"username"`
	Password        string `yaml:"password"`
	ClientID        string `yaml:"client_id"`
	DiscoveryPrefix string `yaml:"discovery_prefix"`
	TopicPrefix     string `yaml:"topic_prefix"`
}

// Control modes. See the plan's "Control mode per zone".
const (
	// ModeSwitch exposes an on/off switch: on is comfort at 30°C, off is
	// the zone's off command. Home Assistant runs the thermostat loop.
	ModeSwitch = "switch"
	// ModeSetpoint exposes a climate entity with real setpoints, and the
	// radiator regulates on its own sensor.
	ModeSetpoint = "setpoint"
	// ModeRoomFed is ModeSetpoint, but the radiator regulates on a room
	// temperature that Home Assistant sends, for protocols that carry
	// one. Home Assistant sets it through a number entity.
	ModeRoomFed = "room-fed"
)

// Off behaviours.
const (
	// OffFrost sends frost mode at the zone's frost temperature.
	OffFrost = "frost"
	// OffOff sends the protocol's real off, where it has one.
	OffOff = "off"
)

// ZoneConfig is one group of radiators that always get the same command.
type ZoneConfig struct {
	Name      string   `yaml:"name"`
	Protocol  string   `yaml:"protocol"`
	Addresses []string `yaml:"addresses"`
	Mode      string   `yaml:"mode"`
	Off       string   `yaml:"off"`
	// Remote is the hex ID that tempco packets come from. Use the ID of
	// the wall remote the radiators are paired with.
	Remote string `yaml:"remote"`
}

// protocols builds each protocol from its zone's configuration.
var protocols = map[string]func(ZoneConfig) (protocol.Protocol, error){
	"legacy": func(zc ZoneConfig) (protocol.Protocol, error) {
		if zc.Remote != "" {
			return nil, fmt.Errorf("remote is only for tempco zones")
		}
		return legacy.Protocol{}, nil
	},
	"tempco": func(zc ZoneConfig) (protocol.Protocol, error) {
		if zc.Remote == "" {
			return nil, fmt.Errorf("tempco zones need the paired remote's ID in remote")
		}
		b, err := hex.DecodeString(strings.TrimSpace(zc.Remote))
		if err != nil || len(b) != 4 {
			return nil, fmt.Errorf("remote %q is not a 4-byte hex ID", zc.Remote)
		}
		p := tempco.Protocol{}
		copy(p.Remote[:], b)
		return p, nil
	},
}

// Zone is a validated zone.
type Zone struct {
	ID        string
	Name      string
	Protocol  protocol.Protocol
	Addresses [][]byte
	Mode      string
	Off       protocol.Mode
}

// LoadConfig reads and validates a configuration file, applying
// environment overrides and defaults.
func LoadConfig(path string) (*Config, []Zone, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return ParseConfig(data, os.Getenv)
}

// ParseConfig parses and validates configuration. getenv supplies
// environment overrides.
func ParseConfig(data []byte, getenv func(string) string) (*Config, []Zone, error) {
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, nil, fmt.Errorf("parsing config: %w", err)
	}
	for env, field := range map[string]*string{
		"MQTT_BROKER":   &cfg.MQTT.Broker,
		"MQTT_USERNAME": &cfg.MQTT.Username,
		"MQTT_PASSWORD": &cfg.MQTT.Password,
	} {
		if v := getenv(env); v != "" {
			*field = v
		}
	}
	if cfg.MQTT.Broker == "" {
		return nil, nil, fmt.Errorf("no MQTT broker: set mqtt.broker or MQTT_BROKER")
	}
	if cfg.MQTT.ClientID == "" {
		cfg.MQTT.ClientID = "shinywaffle-habridge"
	}
	if cfg.MQTT.DiscoveryPrefix == "" {
		cfg.MQTT.DiscoveryPrefix = "homeassistant"
	}
	if cfg.MQTT.TopicPrefix == "" {
		cfg.MQTT.TopicPrefix = "shinywaffle"
	}
	if len(cfg.Zones) == 0 {
		return nil, nil, fmt.Errorf("no zones configured")
	}
	seen := map[string]bool{}
	var zones []Zone
	for _, zc := range cfg.Zones {
		z, err := zc.validate()
		if err != nil {
			return nil, nil, err
		}
		if seen[z.ID] {
			return nil, nil, fmt.Errorf("zone %q: another zone has the same id %q", z.Name, z.ID)
		}
		seen[z.ID] = true
		zones = append(zones, z)
	}
	return &cfg, zones, nil
}

func (zc ZoneConfig) validate() (Zone, error) {
	z := Zone{Name: zc.Name, ID: Slug(zc.Name), Mode: zc.Mode}
	if z.ID == "" {
		return z, fmt.Errorf("zone without a name")
	}
	if zc.Protocol == "" {
		zc.Protocol = "legacy"
	}
	build, ok := protocols[zc.Protocol]
	if !ok {
		return z, fmt.Errorf("zone %q: unknown protocol %q", zc.Name, zc.Protocol)
	}
	p, err := build(zc)
	if err != nil {
		return z, fmt.Errorf("zone %q: %w", zc.Name, err)
	}
	z.Protocol = p
	if len(zc.Addresses) == 0 {
		return z, fmt.Errorf("zone %q: no addresses", zc.Name)
	}
	for _, a := range zc.Addresses {
		b, err := hex.DecodeString(strings.TrimSpace(a))
		if err != nil {
			return z, fmt.Errorf("zone %q: address %q is not hex: %w", zc.Name, a, err)
		}
		if _, err := p.Encode(b, protocol.Command{Mode: protocol.Frost, Comfort: 20, Eco: 17, Frost: 10}); err != nil {
			return z, fmt.Errorf("zone %q: address %q: %w", zc.Name, a, err)
		}
		z.Addresses = append(z.Addresses, b)
	}
	switch z.Mode {
	case "":
		z.Mode = ModeSwitch
	case ModeSwitch, ModeSetpoint:
	case ModeRoomFed:
		if !p.Capabilities().RoomTemp {
			return z, fmt.Errorf("zone %q: protocol %s can't send a room temperature, so it can't be %s", zc.Name, p.Name(), ModeRoomFed)
		}
	default:
		return z, fmt.Errorf("zone %q: mode must be %q, %q or %q", zc.Name, ModeSwitch, ModeSetpoint, ModeRoomFed)
	}
	switch zc.Off {
	case "", OffFrost:
		z.Off = protocol.Frost
	case OffOff:
		if !hasMode(p, protocol.Off) {
			return z, fmt.Errorf("zone %q: protocol %s has no real off", zc.Name, p.Name())
		}
		z.Off = protocol.Off
	default:
		return z, fmt.Errorf("zone %q: off must be %q or %q", zc.Name, OffFrost, OffOff)
	}
	return z, nil
}

func hasMode(p protocol.Protocol, m protocol.Mode) bool {
	for _, x := range p.Capabilities().Modes {
		if x == m {
			return true
		}
	}
	return false
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns a zone name into an id for topics and unique ids.
func Slug(name string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "_"), "_")
}
