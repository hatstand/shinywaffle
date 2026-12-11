# New remote protocol

Notes on the newer wall remote, reverse engineered from RTL-SDR captures on
2026-12-11. It uses the same CC1101-style framing as the original controllers
(see `../protocol`) but a different bit rate and a much larger payload.
Only one remote and one radiator were available, so some fields are still
unknown.

Files:

* `packets.txt`: every packet decoded from the captures, with what triggered it.
* `decode_cu8.py`: decodes rtl_433 `.cu8` captures and checks both CRCs.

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

The FSK deviation hasn't been measured. Check it before transmitting.

## Traffic pattern

* **One-way.** With the radiator powered off, the remote didn't retry or show
  any warning, and no replies were ever seen.
* Each change sends **two packets about 0.5 s apart**: a short one (42 bytes)
  and a long one (49 bytes). The long one is the short one plus a clock field.
* Every ~4 minutes (231–236 s) the remote **re-sends its full state**
  unprompted. The timer restarts after each transmission. This is presumably
  how it copes with lost packets, since it gets no acknowledgement.
* **The schedule lives on the remote.** "Back to schedule" sends the current
  scheduled setpoint with the auto flag set. No schedule table is ever sent.
* The remote sends its own room temperature reading, so it acts as the
  thermostat.

## Payload layout

The payload is shown without the length byte or the RF CRC. Offsets are for
the short packet.

```
off  bytes              meaning
 0   d0 30 53 2d c6     ID A (remote?) - fixed
 5   d0 e4 b0 09 8d     ID B (radiator?) - fixed
10   00 01 04           ? fixed
13   8a TT TT MM        setpoint: TT TT = °F × 10, big-endian; MM = mode
17   4b RR RR           room temperature from the remote: °F × 10, big-endian
20   3b 00 8e 0a 24 7f 45 00 00 e1 00 64 00 00   ? fixed in every capture
     [5b 00 78]         only present with a manual override; 0x78 = 120 (minutes?)
     0e 00              ? fixed
     [4c 00 04 b3 HH MM SS]  long packet only: remote clock (see below)
     bb 81 00 00        ? fixed
     CC CC              CRC-16/MODBUS of all preceding payload bytes, little-endian
```

The single bytes before each value (`8a`, `4b`, `5b`, `4c`, `0e`, `3b`, `bb`)
look like field tags, which would explain why the override packet just
inserts an extra field. This is unconfirmed.

### IDs

Two fixed 5-byte groups, both starting with `d0`. Probably "from" and "to"
addresses, with `d0` as a type prefix. With only one remote and one radiator
available, we couldn't tell which is which. Since the link is one-way, the
remote ID is most likely a pairing check on the radiator.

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
for a manual override in auto mode. These were the remote's configured
setpoints: day 19.0, night 17.0, frost 8.5. The remote has no "off" mode.

Changing the temperature back to the scheduled value sends the same bytes as
plain auto, so overrides aren't tracked separately once they match the
schedule.

### Room temperature

`4b RR RR`, same °F × 10 encoding. Observed 0x026d–0x028a (16.7–18.3 °C).
It rose while the remote was being handled and fell back afterwards.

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

## Unknowns

* Which ID is the remote and which is the radiator.
* The fixed block `3b 00 8e 0a 24 7f 45 00 00 e1 00 64 00 00`, and the
  `00 01 04`, `0e 00` and `bb 81 00 00` fields. They never changed, so they
  can probably be replayed as-is.
* Whether the override really lasts 120 minutes.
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
