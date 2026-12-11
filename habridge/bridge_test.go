package habridge

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/protocol"
	"github.com/hatstand/shinywaffle/protocol/tempco"
	"github.com/hatstand/shinywaffle/radiotest"
	"github.com/hatstand/shinywaffle/scheduler"
)

const testConfig = `
mqtt:
  broker: tcp://broker:1883
zones:
  - name: Study
    addresses: ["2e04"]
  - name: Living Room
    protocol: legacy
    addresses: ["2bdb", "2bdc"]
    mode: setpoint
  - name: Hall
    addresses: ["2c2c"]
    off: "off"
`

type fakeClient struct {
	mu        sync.Mutex
	published []string
	retained  map[string]string
	handlers  map[string]func(string, []byte)
}

func newFakeClient() *fakeClient {
	return &fakeClient{retained: map[string]string{}, handlers: map[string]func(string, []byte){}}
}

func (c *fakeClient) Publish(topic string, retained bool, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.published = append(c.published, fmt.Sprintf("%s retained=%v %s", topic, retained, payload))
	if retained {
		c.retained[topic] = string(payload)
	}
	return nil
}

func (c *fakeClient) Subscribe(topic string, h func(string, []byte)) error {
	c.mu.Lock()
	c.handlers[topic] = h
	c.mu.Unlock()
	return nil
}

// send delivers a message as the broker would.
func (c *fakeClient) send(t *testing.T, topic, payload string) {
	t.Helper()
	c.mu.Lock()
	h := c.handlers[topic]
	c.mu.Unlock()
	if h == nil {
		t.Fatalf("nothing subscribed to %s", topic)
	}
	h(topic, []byte(payload))
}

func (c *fakeClient) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.published
	c.published = nil
	return out
}

type fakeSender struct {
	sets    []string
	cmds    []protocol.Command
	resends []string
}

func (s *fakeSender) Set(z scheduler.Zone, cmd protocol.Command) error {
	s.cmds = append(s.cmds, cmd)
	s.sets = append(s.sets, fmt.Sprintf("%s %x %v %g/%g/%g", z.Name, z.Addresses, cmd.Mode, cmd.Comfort, cmd.Eco, cmd.Frost))
	return nil
}

func (s *fakeSender) Resend(name string) error {
	s.resends = append(s.resends, name)
	return nil
}

func newBridge(t *testing.T) (*Bridge, *fakeClient, *fakeSender) {
	t.Helper()
	cfg, zones, err := ParseConfig([]byte(testConfig), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	client := newFakeClient()
	sender := &fakeSender{}
	b := New(cfg.MQTT, zones, client, sender)
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	return b, client, sender
}

func check(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestGoldenDiscovery records everything the bridge publishes on start-up:
// Home Assistant discovery for each zone and the availability message.
func TestGoldenDiscovery(t *testing.T) {
	_, client, sender := newBridge(t)
	var lines []string
	for _, l := range client.take() {
		lines = append(lines, l)
	}
	radiotest.Golden(t, "discovery", strings.Join(lines, "\n")+"\n")
	if len(sender.sets) != 0 {
		t.Errorf("start-up sent %v; nothing should be sent before Home Assistant or retained state says so", sender.sets)
	}
}

func TestSwitchZone(t *testing.T) {
	_, client, sender := newBridge(t)
	client.take()
	client.send(t, "shinywaffle/study/power/set", "ON")
	client.send(t, "shinywaffle/study/power/set", "OFF")
	client.send(t, "shinywaffle/hall/power/set", "OFF")
	client.send(t, "shinywaffle/study/power/set", "toast")
	check(t, sender.sets,
		"Study [2e04] comfort 30/30/10",
		"Study [2e04] frost 30/30/10",
		"Hall [2c2c] off 30/30/10",
	)
	check(t, client.take(),
		`shinywaffle/study/state retained=true {"power":"ON","comfort":30,"eco":30,"frost":10,"target":30}`,
		`shinywaffle/study/state retained=true {"power":"OFF","comfort":30,"eco":30,"frost":10,"target":30}`,
		`shinywaffle/hall/state retained=true {"power":"OFF","comfort":30,"eco":30,"frost":10,"target":30}`,
	)
}

func TestSetpointZone(t *testing.T) {
	_, client, sender := newBridge(t)
	client.take()
	client.send(t, "shinywaffle/living_room/mode/set", "heat")
	client.send(t, "shinywaffle/living_room/temperature/set", "21.5")
	client.send(t, "shinywaffle/living_room/preset/set", "eco")
	client.send(t, "shinywaffle/living_room/temperature/set", "16")
	client.send(t, "shinywaffle/living_room/preset/set", "away")
	client.send(t, "shinywaffle/living_room/mode/set", "auto")
	client.send(t, "shinywaffle/living_room/mode/set", "off")
	client.send(t, "shinywaffle/living_room/temperature/set", "45")
	check(t, sender.sets,
		"Living Room [2bdb 2bdc] comfort 20/17/10",
		"Living Room [2bdb 2bdc] comfort 21.5/17/10",
		"Living Room [2bdb 2bdc] eco 21.5/17/10",
		"Living Room [2bdb 2bdc] eco 21.5/16/10",
		"Living Room [2bdb 2bdc] frost 21.5/16/10",
		"Living Room [2bdb 2bdc] auto 21.5/16/10",
		"Living Room [2bdb 2bdc] frost 21.5/16/10",
	)
	got := client.take()
	if want := `shinywaffle/living_room/state retained=true {"hvac":"heat","preset":"eco","comfort":21.5,"eco":16,"frost":10,"target":16}`; got[3] != want {
		t.Errorf("state after setting eco temperature:\n got %s\nwant %s", got[3], want)
	}
}

func TestRestoreRetainedStateOnce(t *testing.T) {
	_, client, sender := newBridge(t)
	client.send(t, "shinywaffle/study/state", `{"power":"ON","comfort":30,"eco":30,"frost":10,"target":30}`)
	// The bridge's own later state messages must not be re-applied.
	client.send(t, "shinywaffle/study/state", `{"power":"OFF","comfort":30,"eco":30,"frost":10,"target":30}`)
	client.send(t, "shinywaffle/hall/state", `not json`)
	check(t, sender.sets, "Study [2e04] comfort 30/30/10")
}

func TestResendButton(t *testing.T) {
	_, client, sender := newBridge(t)
	client.send(t, "shinywaffle/study/resend", "PRESS")
	check(t, sender.resends, "Study")
}

func TestConfigErrors(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"no broker", "zones: [{name: A, addresses: ['2e04']}]", "no MQTT broker"},
		{"no zones", "mqtt: {broker: tcp://b:1883}", "no zones"},
		{"bad protocol", "mqtt: {broker: x}\nzones: [{name: A, protocol: nope, addresses: ['2e04']}]", "unknown protocol"},
		{"bad hex", "mqtt: {broker: x}\nzones: [{name: A, addresses: ['zz']}]", "not hex"},
		{"wrong length", "mqtt: {broker: x}\nzones: [{name: A, addresses: ['2e0401']}]", "2 bytes"},
		{"bad mode", "mqtt: {broker: x}\nzones: [{name: A, addresses: ['2e04'], mode: auto}]", "mode must be"},
		{"tempco without remote", "mqtt: {broker: x}\nzones: [{name: A, protocol: tempco, addresses: ['d0e4b009']}]", "need the paired remote"},
		{"tempco bad remote", "mqtt: {broker: x}\nzones: [{name: A, protocol: tempco, remote: d030, addresses: ['d0e4b009']}]", "4-byte hex ID"},
		{"tempco short address", "mqtt: {broker: x}\nzones: [{name: A, protocol: tempco, remote: d030532d, addresses: ['2e04']}]", "4 bytes"},
		{"tempco real off", "mqtt: {broker: x}\nzones: [{name: A, protocol: tempco, remote: d030532d, addresses: ['d0e4b009'], off: 'off'}]", "no real off"},
		{"legacy with remote", "mqtt: {broker: x}\nzones: [{name: A, remote: d030532d, addresses: ['2e04']}]", "only for tempco"},
		{"legacy room-fed", "mqtt: {broker: x}\nzones: [{name: A, addresses: ['2e04'], mode: room-fed}]", "can't send a room temperature"},
		{"duplicate", "mqtt: {broker: x}\nzones: [{name: A b, addresses: ['2e04']}, {name: a-B, addresses: ['2e05']}]", "same id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseConfig([]byte(tc.yaml), func(string) string { return "" })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func TestConfigEnvironmentOverrides(t *testing.T) {
	env := map[string]string{"MQTT_BROKER": "tcp://ha:1883", "MQTT_PASSWORD": "secret"}
	cfg, _, err := ParseConfig([]byte("zones: [{name: A, addresses: ['2e04']}]"), func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MQTT.Broker != "tcp://ha:1883" || cfg.MQTT.Password != "secret" || cfg.MQTT.TopicPrefix != "shinywaffle" {
		t.Errorf("got %+v", cfg.MQTT)
	}
}

// TestGoldenSwitchOnMatchesController drives the whole chain, from a Home
// Assistant command through the scheduler to the CC1101 driver, and records
// it. The Study "ON" sends the same bytes as the original controller's
// TurnOn (control/testdata/radio_controller.golden).
func TestGoldenSwitchOnMatchesController(t *testing.T) {
	rec := radiotest.Install(t)
	c, err := shinywaffle.OpenCC1101()
	if err != nil {
		t.Fatal(err)
	}
	sched := scheduler.New(c, rec.Clock(), shinywaffle.BaseRegisters())
	sent := make(chan string, 10)
	sched.OnSent(func(z string, _ protocol.Command) { sent <- z })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sched.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	cfg, zones, err := ParseConfig([]byte(testConfig), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	client := newFakeClient()
	if err := New(cfg.MQTT, zones, client, sched).Start(); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"ON", "OFF"} {
		rec.Mark("Home Assistant: Study " + cmd)
		client.send(t, "shinywaffle/study/power/set", cmd)
		select {
		case <-sent:
		case <-time.After(5 * time.Second):
			t.Fatal("never sent")
		}
	}
	radiotest.Golden(t, "switch_on_off", rec.Transcript())

	// The retained state topics are what Home Assistant will show.
	var topics []string
	for k := range client.retained {
		topics = append(topics, k)
	}
	sort.Strings(topics)
	if client.retained["shinywaffle/study/state"] == "" {
		t.Errorf("no retained state for the study; retained topics: %v", topics)
	}
}

func TestTempcoZone(t *testing.T) {
	cfg, zones, err := ParseConfig([]byte(`
mqtt: {broker: tcp://broker:1883}
zones:
  - name: Bedroom
    protocol: tempco
    remote: d030532d
    addresses: ["d0e4b009"]
    mode: setpoint
`), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := zones[0].Protocol.(tempco.Protocol); !ok || p.Remote != [4]byte{0xd0, 0x30, 0x53, 0x2d} {
		t.Fatalf("got protocol %#v", zones[0].Protocol)
	}
	client := newFakeClient()
	sender := &fakeSender{}
	b := New(cfg.MQTT, zones, client, sender)
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	var discovery string
	for _, p := range client.take() {
		if strings.HasPrefix(p, "homeassistant/climate/") {
			discovery = p
		}
	}
	// No auto: the schedule would live on the remote.
	if !strings.Contains(discovery, `"modes":["off","heat"]`) || !strings.Contains(discovery, `"model":"tempco radiator"`) {
		t.Errorf("discovery: %s", discovery)
	}
	client.send(t, "shinywaffle/bedroom/mode/set", "heat")
	client.send(t, "shinywaffle/bedroom/preset/set", "eco")
	client.send(t, "shinywaffle/bedroom/mode/set", "off")
	check(t, sender.sets,
		"Bedroom [d0e4b009] comfort 20/17/10",
		"Bedroom [d0e4b009] eco 20/17/10",
		"Bedroom [d0e4b009] frost 20/17/10",
	)
}

func TestRoomFedZone(t *testing.T) {
	cfg, zones, err := ParseConfig([]byte(`
mqtt: {broker: tcp://broker:1883}
zones:
  - name: Bedroom
    protocol: tempco
    remote: d030532d
    addresses: ["d0e4b009"]
    mode: room-fed
`), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	client := newFakeClient()
	sender := &fakeSender{}
	b := New(cfg.MQTT, zones, client, sender)
	now := time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)
	b.now = func() time.Time { return now }
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	var climate, number string
	for _, p := range client.take() {
		switch {
		case strings.HasPrefix(p, "homeassistant/climate/"):
			climate = p
		case strings.HasPrefix(p, "homeassistant/number/"):
			number = p
		}
	}
	if !strings.Contains(climate, `"current_temperature_template":"{{ value_json.room }}"`) {
		t.Errorf("climate discovery has no current temperature: %s", climate)
	}
	if !strings.HasPrefix(number, "homeassistant/number/shinywaffle/bedroom_room_temperature/config ") ||
		!strings.Contains(number, `"command_topic":"shinywaffle/bedroom/room_temperature/set"`) {
		t.Errorf("number discovery: %s", number)
	}

	// Before the zone has a state, a reading is kept but nothing is sent.
	client.send(t, "shinywaffle/bedroom/room_temperature/set", "18.5")
	if len(sender.sets) != 0 {
		t.Fatalf("sent %v before the zone had a state", sender.sets)
	}
	// The retained state's stale reading doesn't replace the fresh one.
	client.send(t, "shinywaffle/bedroom/state", `{"hvac":"heat","preset":"comfort","comfort":20,"eco":17,"frost":10,"target":20,"room":12}`)
	now = now.Add(time.Minute)
	client.send(t, "shinywaffle/bedroom/room_temperature/set", "18.7")
	client.send(t, "shinywaffle/bedroom/room_temperature/set", "toast")
	client.send(t, "shinywaffle/bedroom/room_temperature/set", "85")
	check(t, sender.sets,
		"Bedroom [d0e4b009] comfort 20/17/10",
		"Bedroom [d0e4b009] comfort 20/17/10",
	)
	for i, want := range []struct {
		room  float32
		until time.Time
	}{
		{18.5, time.Date(2026, 12, 11, 19, 0, 0, 0, time.UTC)},
		{18.7, time.Date(2026, 12, 11, 19, 1, 0, 0, time.UTC)},
	} {
		c := sender.cmds[i]
		if c.RoomTemp == nil || *c.RoomTemp != want.room || !c.RoomTempUntil.Equal(want.until) {
			t.Errorf("command %d: room %v until %v, want %g until %v", i, c.RoomTemp, c.RoomTempUntil, want.room, want.until)
		}
	}
	got := client.take()
	if want := `shinywaffle/bedroom/state retained=true {"hvac":"heat","preset":"comfort","comfort":20,"eco":17,"frost":10,"target":20,"room":18.7}`; got[len(got)-1] != want {
		t.Errorf("last state:\n got %s\nwant %s", got[len(got)-1], want)
	}
}

// A setpoint zone never sends a room temperature, even for a protocol that
// could.
func TestSetpointZoneSendsNoRoomTemperature(t *testing.T) {
	cfg, zones, err := ParseConfig([]byte(`
mqtt: {broker: tcp://broker:1883}
zones: [{name: Bedroom, protocol: tempco, remote: d030532d, addresses: ["d0e4b009"], mode: setpoint}]
`), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	client := newFakeClient()
	sender := &fakeSender{}
	b := New(cfg.MQTT, zones, client, sender)
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if _, ok := client.handlers["shinywaffle/bedroom/room_temperature/set"]; ok {
		t.Error("setpoint zone subscribed to room temperatures")
	}
	client.send(t, "shinywaffle/bedroom/mode/set", "heat")
	if sender.cmds[0].RoomTemp != nil {
		t.Error("setpoint zone sent a room temperature")
	}
}
