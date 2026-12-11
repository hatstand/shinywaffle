#!/usr/bin/env python3
"""Decode new-style remote packets from rtl_433 .cu8 captures.

Capture with e.g.:
    rtl_433 -f 868.3M -s 1024k -A -S unknown

then run:
    decode_cu8.py g001_868.3M_1024k.cu8 ...

Set RTL_433 to the rtl_433 binary if it isn't on PATH.
See README.md in this directory for the packet format.
"""
import os
import re
import subprocess
import sys

RTL_433 = os.environ.get("RTL_433", "rtl_433")
SYNC = "1101001110010001" * 2  # d391 d391


def cc1101_crc(data):
    """CC1101 packet CRC: CRC-16 poly 0x8005, init 0xffff, MSB first."""
    c = 0xFFFF
    for b in data:
        c ^= b << 8
        for _ in range(8):
            c = ((c << 1) ^ 0x8005) & 0xFFFF if c & 0x8000 else (c << 1) & 0xFFFF
    return c


def modbus_crc(data):
    """Inner payload check: CRC-16/MODBUS (reflected 0x8005, init 0xffff)."""
    c = 0xFFFF
    for b in data:
        c ^= b
        for _ in range(8):
            c = (c >> 1) ^ 0xA001 if c & 1 else c >> 1
    return c


def decode(path):
    out = subprocess.run(
        [RTL_433, "-r", path, "-R", "0", "-F", "kv",
         "-X", "n=remote,m=FSK_PCM,s=26,l=26,r=2000"],
        capture_output=True, text=True).stdout
    out = re.sub(r"\x1b\[[0-9;]*m", "", out)
    for m in re.finditer(r"codes\s*:\s*\{(\d+)\}([0-9a-f]+)", out):
        n = int(m.group(1))
        bits = bin(int(m.group(2), 16))[2:].zfill(len(m.group(2)) * 4)[:n]
        i = bits.find(SYNC)
        if i < 0:
            continue
        rest = bits[i + len(SYNC):]
        b = bytes(int(rest[k:k + 8], 2) for k in range(0, len(rest) // 8 * 8, 8))
        length = b[0]
        if 1 + length + 2 > len(b):
            continue
        pkt = b[:1 + length + 2]
        payload = pkt[1:1 + length]
        rf_ok = cc1101_crc(pkt[:1 + length]) == int.from_bytes(pkt[-2:], "big")
        inner_ok = modbus_crc(payload[:-2]) == int.from_bytes(payload[-2:], "little")
        yield pkt, rf_ok, inner_ok


def main():
    for path in sys.argv[1:]:
        for pkt, rf_ok, inner_ok in decode(path):
            print(path, "rf_crc=%s inner_crc=%s" % ("OK" if rf_ok else "bad", "OK" if inner_ok else "bad"),
                  pkt.hex())


if __name__ == "__main__":
    main()
