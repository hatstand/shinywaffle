# New remote protocol

Notes on the newer wall remote (Tempco "RF Deco Delta" radiator and remote), reverse engineered from RTL-SDR captures on
2026-12-11. It uses the same CC1101-style framing as the original controllers
(see `../protocol`) but a different bit rate and a much larger payload.
Only one remote and one radiator were available, so some fields are still
unknown.

Files:

* `packets.txt`: every packet decoded from the captures, with what triggered it.
* `decode_cu8.py`: decodes rtl_433 `.cu8` captures and checks both CRCs.
* `fingerprint_cu8.py`: measures each burst's centre frequency and FSK
  deviation from the raw IQ, to tell transmitters apart (needs numpy).

## Radio

| | |
|---|---|
| Frequency | 868.3 MHz |
| Modulation | 2-FSK |
| Bit rate | ~38.4 kbaud (26 µs symbols). The original controllers use 1200 baud. |
| Preamble | `aa aa aa aa` |
| Sync word | `d3 91 d3 91` (CC1101 default, 30/32 sync mode) |
| Framing | CC1101 variable length: length byte, payload, CRC-16 |
| RF CRC | CC1101 CRC: poly 0x8005, init 0xffff, over length + payload, big-endian |
| Whitening | none |

Measured FSK deviation: about **±15.5 kHz** (remote), ±16 kHz (radiator),
using `fingerprint_cu8.py`. The CC1101 register settings for transmitting
haven't been worked out yet.

## Traffic pattern

* **One-way in normal use.** With the radiator powered off, the remote didn't
  retry or show any warning, and the radiator never replied to state
  packets. **Pairing is two-way**, though: the radiator echoes each pairing
  packet back (see below), so it does have a transmitter.
* Each change sends **two packets about 0.5 s apart**: a short one (42 bytes)
  and a long one (49 bytes). The long one is the short one plus a clock field.
* Every ~4 minutes (231–236 s) the remote **re-sends its full state**
  unprompted. The timer restarts after each transmission. This is presumably
  how it copes with lost packets, since it gets no acknowledgement.
* **The schedule lives on the remote.** "Back to schedule" sends the current
  scheduled setpoint with the auto flag set. No schedule table is ever sent.
* The remote sends its own room temperature reading. Per the manual, the
  radiator regulates on **its own** sensor by default (installer setting
  `Sd EHt`); the remote's sensor is only used if that's changed to `Sd Int`.
  The radiator stores the last setpoint it received and keeps regulating if
  the remote goes silent.

## Payload layout

The payload is shown without the length byte or the RF CRC. Offsets are for
the short packet.

```
off  bytes              meaning
 0   d0 30 53 2d        source ID (the remote)
 4   c6                 ? fixed; stays in place when the IDs swap
 5   d0 e4 b0 09        destination ID (the radiator)
 9   8d                 message type? (pairing packets have 00/01 here)
10   00 01 04           ? fixed
13   8a TT TT MM        setpoint: TT TT = °F × 10, big-endian; MM = mode
17   4b RR RR           room temperature from the remote: °F × 10, big-endian
20   3b 00 8e 0a 24     ? fixed
25   FF                 installer-setting flags (see below); 7f, then 5f after pairing
26   45 00 00 e1 00 64 00 00   ? fixed in every capture
     [5b 00 78]         only present with a manual override; 0x78 = 120 min (the 2 h "exemption")
     0e 00              ? fixed
     [4c 00 04 b3 HH MM SS]  long packet only: remote clock (see below)
     bb 81 00 00        ? fixed
     CC CC              CRC-16/MODBUS of all preceding payload bytes, little-endian
```

The single bytes before each value (`8a`, `4b`, `5b`, `4c`, `0e`, `3b`, `bb`)
look like field tags, which would explain why the override packet just
inserts an extra field. This is unconfirmed.

### Settings flags (offset 25)

A bitmask of installer settings, sent in every state packet:

| Bit | Meaning | Evidence |
|---|---|---|
| `0x04` | set = `Sd EHt` (regulate on the radiator's sensor); clear = `Sd Int` (use the remote's reading in `4b RR RR`) | changed `5f` → `5b` when `Sd` was switched to `Int` (14:40:31) |
| `0x20` | ? cleared by pairing | `7f` → `5f` straight after `rF INI` |
| others | probably the other yes/no settings (`At`, `oP`, `Ch`, …) | untested |

Because it's in every packet, a controller can presumably choose per packet
which sensor the radiator regulates on. With `Sd Int` it can supply its own
room temperature in `4b RR RR`. We haven't verified that the radiator
actually regulates on that value. We're assuming it does, since that's what
the manual describes for the remote's sensor.

### IDs

Two 4-byte IDs: source then destination. The pairing capture shows the
remote is `d0 30 53 2d` and the radiator is `d0 e4 b0 09`: the radiator's
replies have them swapped. The `c6` between them stays put, so it isn't part
of either ID. Both IDs start with `d0`, which may be a manufacturer or
product prefix.

### Pairing

Captured 14:31:05. The radiator was put in pairing mode (button B held for
5 s), then `rF INI` was selected on the remote. Four 13-byte packets, 20–30
ms apart:

```
+0 ms   d030532d c6 d0e4b009 00 00 | b6e2   remote   -> radiator, step 0
+21 ms  d0e4b009 c6 d030532d 00 00 | 6adc   radiator -> remote,   step 0
+28 ms  d030532d c6 d0e4b009 01 00 | b772   remote   -> radiator, step 1
+61 ms  d0e4b009 c6 d030532d 01 00 | 6b4c   radiator -> remote,   step 1
```

(After the `|` is the inner CRC-16/MODBUS, as transmitted.)

The swapped-ID packets really are from the radiator, not the remote
repeating itself. Measured from the IQ samples with `fingerprint_cu8.py`,
the remote's packets (pairing steps and all normal state packets across
the day) sit at a centre offset of −8.8 to −9.7 kHz. The two reply packets
sit at −14.7 and −15.0 kHz. That's a ~6 ppm crystal difference, which is
what you'd expect from a second device.

The format is the same as everywhere else: the same IDs,
`c6`, and the inner CRC. There's no key exchange, so pairing a new
controller under its own ID looks feasible. We don't know whether the
radiator accepts more than one remote, or whether pairing a new ID would
drop the existing remote.

After pairing, the remote's state packets changed `24 7f 45` to `24 5f 45`
in the fixed block, and the first one also had `bb c5` instead of `bb 81`.
These are unexplained so far.

### Setpoint and mode

Temperatures are **tenths of a degree Fahrenheit**, big-endian. To convert:
`°C = (raw / 10 - 32) * 5 / 9`.

| Mode | Bytes | Raw | °F | °C |
|---|---|---|---|---|
| day | `8a 02 96 00` | 662 | 66.2 | 19.0 |
| night | `8a 02 72 03` | 626 | 62.6 | 17.0 |
| frost | `8a 01 d9 02` | 473 | 47.3 | 8.5 |
| auto (schedule) | `8a 02 96 08` | 662 | 66.2 | 19.0 |
| auto + manual override | `8a 02 9f 0c` | 671 | 67.1 | 19.5 |

Mode byte: `00` day, `03` night, `02` frost, `08` auto, and `04` is OR'd in
for a manual override in auto mode. The manual calls these Comfort, Eco,
Anti-frost and Auto, and the override a "timer exemption", which it says
ends automatically after **2 hours**. That matches the `5b 00 78` (120)
field. Vacation and Boost (10-120 min) modes haven't been captured yet. These were the remote's configured
setpoints: day 19.0, night 17.0, frost 8.5. The remote has no "off" mode.

Changing the temperature back to the scheduled value sends the same bytes as
plain auto, so overrides aren't tracked separately once they match the
schedule.

### Room temperature

`4b RR RR`, same °F × 10 encoding. Observed 0x026d–0x028d (16.7–18.5 °C).
It rose while the remote was being handled and fell back afterwards. It's
sent in every state packet whatever the `Sd` setting is. The radiator only
regulates on it when the `Sd Int` flag is set (see settings flags above), so
a controller can supply a reading from its own sensor here.

### Clock (long packet only)

`4c 00 04 b3 HH MM SS`. Hours, minutes and seconds of the remote's own clock,
which was about 13.5 minutes fast. The seconds byte tracks real elapsed time
exactly. Once, the minutes byte seemed to lag a rollover, so the minute field
may not be exactly that. `00 04 b3` (1203) might be a date or a day counter.

### Inner checksum

The last two payload bytes are **CRC-16/MODBUS** (reflected poly 0x8005,
init 0xffff, no final XOR) over every payload byte before them, stored
little-endian. This matched all 35 distinct payloads captured. The CC1101 RF
CRC comes after it as usual.

## From the manual

Source: the Tempco "RF Deco Delta" manual (English section).

* Setpoint ranges: Comfort 5.5–30 °C, Eco 5.5–19 °C (always ≥0.5 °C below
  Comfort), Anti-frost 5–10 °C. Factory reset returns to Comfort 19 °C.
* Auto mode follows preset programs `d1`–`d9` or custom `U1`–`U4`, all on the
  remote. An optional "E3 program controller" can take over the schedule and
  syncs the remote's clock. That's another device speaking this protocol.
* Pairing: hold button B on the radiator's thermostat for 5 s (LED flashes
  orange), then on the remote hold OK for 10 s for the installer menu, press
  `+` once to `rF INI`, and press OK. Capturing this would show which ID is
  which, and whether a new "remote" (e.g. shinywaffle) can pair with its
  own ID.
* Installer settings, all candidates for the fixed bytes:
  `bL` fan fitted (no), `tP` show ambient (no), `At` adaptive start (yes),
  `oP` open window detection (yes), `t 30.0` max setpoint (20–30 °C),
  `Sd` sensor (EHt = radiator), `t 0.0` offset (±3 °C), `tS` surface limit
  (100/70/55 %), `AC` sensor calibration, `Ch` DST (yes), firmware `UE 0.1`.
  `tS 100` may be the `64` (100) in the fixed block. Changing one setting at a
  time and capturing would map them.
* The manual doesn't mention the USB port.

## Unknowns

* The fixed block `3b 00 8e 0a 24 7f 45 00 00 e1 00 64 00 00`, and the
  `00 01 04`, `0e 00` and `bb 81 00 00` fields. They never changed, so they
  can probably be replayed as-is.
* FSK deviation, and the exact CC1101 register settings to transmit this.
* The remote's mini-USB port didn't show up as a USB device when plugged
  into a PC. It may be charge-only or factory-only.

## Reproducing

```sh
rtl_433 -f 868.3M -s 1024k -A -S unknown     # saves g*.cu8 for unknown bursts
RTL_433=rtl_433 ./decode_cu8.py g*.cu8
```

The radiators' old 1200 baud packets (from the shinywaffle controller) appear
in the same captures. They decode with `m=FSK_PCM,s=833,l=833`.
