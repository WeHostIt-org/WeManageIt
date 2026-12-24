"""Writes the 256 px placeholder icon for the Linux packages, in Graphite's
cyan and pink, until the real one is drawn: python3 ci/icon.py target/icon.png"""
import struct
import sys
import zlib

SIZE = 256
CYAN = b"\x00\xcb\xea\xff"
PINK = b"\xf3\x31\xc5\xff"


def chunk(kind, data):
    body = kind + data
    return struct.pack(">I", len(data)) + body + struct.pack(">I", zlib.crc32(body))


rows = b"".join(
    b"\x00" + b"".join(PINK if 72 <= x < 184 and 72 <= y < 184 else CYAN for x in range(SIZE))
    for y in range(SIZE)
)
png = (
    b"\x89PNG\r\n\x1a\n"
    + chunk(b"IHDR", struct.pack(">IIBBBBB", SIZE, SIZE, 8, 6, 0, 0, 0))
    + chunk(b"IDAT", zlib.compress(rows, 9))
    + chunk(b"IEND", b"")
)
with open(sys.argv[1], "wb") as f:
    f.write(png)
