"""Generate opaque iPad compass icons without third-party dependencies."""
from pathlib import Path
from struct import pack
import sys
import zlib


def chunk(kind, data):
    return pack('>I', len(data)) + kind + data + pack('>I', zlib.crc32(kind + data))


def color(x, y):
    r = x*x + y*y
    if 0.45 < r < 0.55:
        return (104, 222, 196)
    if abs(x+y)*2.7 + abs(x-y) < 0.82:
        return (249, 251, 255) if x > y else (78, 194, 179)
    return (14, 33, 51)


def icon(n):
    data = bytearray()
    for y in range(n):
        data.append(0)
        for x in range(n):
            samples = [color((x+i/4)*2/n-1, (y+j/4)*2/n-1)
                       for i in range(4) for j in range(4)]
            data.extend(sum(c)//16 for c in zip(*samples))
    return (b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', pack('>IIBBBBB', n, n, 8, 2, 0, 0, 0))
            + chunk(b'IDAT', zlib.compress(data)) + chunk(b'IEND', b''))


for size, name in [(76, 'Icon76'), (152, 'Icon76@2x'), (167, 'Icon83.5@2x')]:
    (Path(sys.argv[1]) / (name + '.png')).write_bytes(icon(size))
