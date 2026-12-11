package habridge

import (
	"encoding/json"
	"fmt"

	"github.com/hatstand/shinywaffle/protocol"
)

type device struct {
	Identifiers  []string `json:"identifiers"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
}

func (b *Bridge) device(z *zone) device {
	return device{
		Identifiers:  []string{"shinywaffle_" + z.ID},
		Name:         z.Name + " radiators",
		Manufacturer: "shinywaffle",
		Model:        z.Protocol.Name() + " radiator",
	}
}

func (b *Bridge) discoveryTopic(component, objectID string) string {
	return fmt.Sprintf("%s/%s/shinywaffle/%s/config", b.cfg.DiscoveryPrefix, component, objectID)
}

// discover publishes Home Assistant MQTT discovery for a zone: a switch or
// a climate entity, and a resend button.
func (b *Bridge) discover(z *zone) error {
	common := map[string]interface{}{
		"availability_topic": b.AvailabilityTopic(),
		"device":             b.device(z),
	}
	var component string
	var entity map[string]interface{}
	if z.Mode == ModeSwitch {
		component = "switch"
		entity = map[string]interface{}{
			"name":           nil, // use the device name
			"unique_id":      "shinywaffle_" + z.ID + "_heat",
			"command_topic":  b.topic(z, "power", "set"),
			"state_topic":    b.topic(z, "state"),
			"value_template": "{{ value_json.power }}",
			"icon":           "mdi:radiator",
		}
	} else {
		caps := z.Protocol.Capabilities()
		modes := []string{HVACOff, HVACHeat}
		if hasMode(z.Protocol, protocol.Auto) {
			modes = append(modes, HVACAuto)
		}
		component = "climate"
		entity = map[string]interface{}{
			"name":                       nil,
			"unique_id":                  "shinywaffle_" + z.ID + "_climate",
			"modes":                      modes,
			"mode_command_topic":         b.topic(z, "mode", "set"),
			"mode_state_topic":           b.topic(z, "state"),
			"mode_state_template":        "{{ value_json.hvac }}",
			"preset_modes":               []string{PresetComfort, PresetEco, PresetAway},
			"preset_mode_command_topic":  b.topic(z, "preset", "set"),
			"preset_mode_state_topic":    b.topic(z, "state"),
			"preset_mode_value_template": "{{ value_json.preset }}",
			"temperature_command_topic":  b.topic(z, "temperature", "set"),
			"temperature_state_topic":    b.topic(z, "state"),
			"temperature_state_template": "{{ value_json.target }}",
			"min_temp":                   caps.MinTemp,
			"max_temp":                   caps.MaxTemp,
			"temp_step":                  caps.Step,
			"precision":                  0.5,
			"temperature_unit":           "C",
		}
		if z.Mode == ModeRoomFed {
			entity["current_temperature_topic"] = b.topic(z, "state")
			entity["current_temperature_template"] = "{{ value_json.room }}"
		}
	}
	for k, v := range common {
		entity[k] = v
	}
	if err := b.publishJSON(b.discoveryTopic(component, z.ID), entity); err != nil {
		return err
	}
	if z.Mode == ModeRoomFed {
		// Home Assistant sets this from its own sensor with an automation.
		room := map[string]interface{}{
			"name":                "Room temperature input",
			"unique_id":           "shinywaffle_" + z.ID + "_room_temperature",
			"command_topic":       b.topic(z, "room_temperature", "set"),
			"state_topic":         b.topic(z, "state"),
			"value_template":      "{{ value_json.room }}",
			"device_class":        "temperature",
			"unit_of_measurement": "°C",
			"min":                 -10,
			"max":                 50,
			"step":                0.1,
			"mode":                "box",
			"icon":                "mdi:home-thermometer",
		}
		for k, v := range common {
			room[k] = v
		}
		if err := b.publishJSON(b.discoveryTopic("number", z.ID+"_room_temperature"), room); err != nil {
			return err
		}
	}
	button := map[string]interface{}{
		"name":            "Resend",
		"unique_id":       "shinywaffle_" + z.ID + "_resend",
		"command_topic":   b.topic(z, "resend"),
		"entity_category": "config",
		"icon":            "mdi:send",
	}
	for k, v := range common {
		button[k] = v
	}
	return b.publishJSON(b.discoveryTopic("button", z.ID+"_resend"), button)
}

func (b *Bridge) publishJSON(topic string, v interface{}) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := b.client.Publish(topic, true, payload); err != nil {
		return fmt.Errorf("publishing %s: %w", topic, err)
	}
	return nil
}
