"""Minimal PDF object model and serialiser (standard library only).

Python type -> PDF type: Name -> name, str -> text string, bytes -> byte string, dict, list, bool, int, float,
None -> null, Obj -> indirect reference, Stream (always wrapped in an Obj) -> stream.

serialise() can write one document in several file layouts: object order, object streams and stream filters.
The same input gives the same bytes everywhere, so nothing here depends on a zlib build or on the random module.
"""
import functools
import hashlib
import struct
import zlib

PAD = bytes.fromhex('28BF4E5E4E758A4164004E56FFFA01082E2E00B6D0683E802F0CA9FE6453697A')


class Name(str):
    """A PDF name, written without the leading slash."""


class Obj:
    """An indirect object. Identity matters: use the same Obj to refer to the same object."""

    def __init__(self, value=None):
        self.value = value


class Stream:
    def __init__(self, data=b'', d=None, plain=False):
        self.data, self.d, self.plain = data, dict(d or {}), plain


def _md5(data):
    return hashlib.md5(data, usedforsecurity=False).digest()  # the standard security handler is defined with MD5


# RFC 1951 3.2.6: the fixed Huffman codes of the 256 literals.
LITERALS = [format(0x30 + b, '08b') if b < 144 else format(0x190 + b - 144, '09b') for b in range(256)]


@functools.lru_cache(maxsize=None)  # the layouts share most streams
def flate(data, huffman=True):
    """A zlib stream with fixed Huffman codes, or with stored blocks. zlib itself compresses differently per build."""
    if huffman:
        bits = '110' + ''.join([LITERALS[b] for b in data]) + '0000000'  # last block, fixed codes; end of block
        body = int(bits[::-1], 2).to_bytes((len(bits) + 7) // 8, 'little')
    else:
        blocks = [data[i:i + 0xFFFF] for i in range(0, len(data), 0xFFFF)] or [b'']
        body = b''.join(struct.pack('<BHH', i == len(blocks) - 1, len(b), 0xFFFF - len(b)) + b
                        for i, b in enumerate(blocks))
    return b'\x78\x01' + body + struct.pack('>I', zlib.adler32(data))


def rc4(key, data):
    s, j, out = list(range(256)), 0, bytearray()
    for i in range(256):
        j = (j + s[i] + key[i % len(key)]) & 255
        s[i], s[j] = s[j], s[i]
    i = j = 0
    for c in data:
        i = (i + 1) & 255
        j = (j + s[i]) & 255
        s[i], s[j] = s[j], s[i]
        out.append(c ^ s[(s[i] + s[j]) & 255])
    return bytes(out)


class Crypt:
    """Standard security handler, V2 R3, 128-bit RC4, empty user password."""

    def __init__(self, permissions, file_id):
        self.p = permissions
        k = _md5(b'owner' + PAD[:27])
        for _ in range(50):
            k = _md5(k)
        o = PAD
        for i in range(20):
            o = rc4(bytes(b ^ i for b in k), o)
        self.o = o
        k = _md5(PAD + o + struct.pack('<i', permissions) + file_id)
        for _ in range(50):
            k = _md5(k)
        self.key = k
        u = _md5(PAD + file_id)
        for i in range(20):
            u = rc4(bytes(b ^ i for b in k), u)
        self.u = u + bytes(16)

    def dict(self):
        return {'Filter': Name('Standard'), 'V': 2, 'R': 3, 'Length': 128, 'P': self.p, 'O': self.o, 'U': self.u}

    def apply(self, num, data):
        k = _md5(self.key + struct.pack('<I', num)[:3] + b'\0\0')
        return rc4(k, data)


def _name(n):
    return b'/' + b''.join(bytes([c]) if 33 <= c <= 126 and c not in b'#/()<>[]{}%' else b'#%02X' % c
                           for c in n.encode('utf-8'))


def _string(b):
    esc = b.replace(b'\\', b'\\\\').replace(b'(', b'\\(').replace(b')', b'\\)').replace(b'\r', b'\\r')
    return b'(' + esc + b')'


def text_bytes(s):
    return s.encode('ascii') if s.isascii() else b'\xfe\xff' + s.encode('utf-16-be')


def dump(v, num, enc=None):
    """Bytes of a direct value. num maps id(Obj) to its number; enc encrypts string bytes."""
    if v is None:
        return b'null'
    if isinstance(v, bool):
        return b'true' if v else b'false'
    if isinstance(v, int):
        return b'%d' % v
    if isinstance(v, float):
        return (b'%.4f' % v).rstrip(b'0').rstrip(b'.')
    if isinstance(v, Name):
        return _name(v)
    if isinstance(v, (str, bytes)):
        b = text_bytes(v) if isinstance(v, str) else v
        return _string(enc(b) if enc else b)
    if isinstance(v, Obj):
        return b'%d 0 R' % num[id(v)]
    if isinstance(v, dict):
        return b'<<' + b' '.join(_name(k) + b' ' + dump(x, num, enc) for k, x in v.items()) + b'>>'
    if isinstance(v, (list, tuple)):
        return b'[' + b' '.join(dump(x, num, enc) for x in v) + b']'
    raise TypeError(type(v))


def _collect(trailer):
    seen, order, stack = set(), [], [trailer]
    while stack:
        v = stack.pop()
        if isinstance(v, Obj):
            if id(v) in seen:
                continue
            seen.add(id(v))
            order.append(v)
            v = v.value
        if isinstance(v, Stream):
            v = v.d
        if isinstance(v, dict):
            stack.extend(reversed(list(v.values())))
        elif isinstance(v, (list, tuple)):
            stack.extend(reversed(v))
    return order


def _encode(st, mode):
    d = dict(st.d)
    if 'Filter' in d or st.plain or mode == 'none':
        return d, st.data
    if mode == 'flate':
        d['Filter'] = Name('FlateDecode')
        return d, flate(st.data)
    if mode == 'hexflate':
        d['Filter'] = [Name('ASCIIHexDecode'), Name('FlateDecode')]
        return d, flate(st.data, huffman=False).hex().encode() + b'>'
    raise ValueError(mode)


def serialise(root, info=None, version='1.7', objstm=False, compress='flate', shuffle=False, permissions=None):
    """root and info are Obj. shuffle permutes object numbers and file order."""
    file_id = _md5(b'defect set')
    trailer = {'Root': root}
    if info is not None:
        trailer['Info'] = info
    order = _collect(trailer)
    if shuffle:
        order = [o for _, o in sorted(enumerate(order), key=lambda pair: _md5(b'%d' % pair[0]))]
    num = {id(o): i + 1 for i, o in enumerate(order)}
    crypt = Crypt(permissions, file_id) if permissions is not None else None
    out = bytearray(b'%PDF-' + version.encode() + b'\n%\xe2\xe3\xcf\xd3\n')
    place = {}  # object number -> ('n', offset) or ('c', container, index)

    def emit(n, body):
        place[n] = ('n', len(out))
        out.extend(b'%d 0 obj\n' % n + body + b'\nendobj\n')

    def emit_stream(n, d, data, encrypt=True):
        enc = (lambda b: crypt.apply(n, b)) if crypt and encrypt else None
        if enc:
            data = enc(data)
        emit(n, dump({**d, 'Length': len(data)}, num, enc) + b'\nstream\n' + data + b'\nendstream')

    packed = []
    for o in order:
        n, v = num[id(o)], o.value
        if isinstance(v, Stream):
            d, data = _encode(v, compress)
            emit_stream(n, d, data)
        elif objstm:
            packed.append((n, v))
        else:
            emit(n, dump(v, num, (lambda b, n=n: crypt.apply(n, b)) if crypt else None))
    nxt = len(order) + 1
    if crypt:
        trailer['Encrypt'] = enc_obj = Obj()
        num[id(enc_obj)] = nxt
        emit(nxt, dump(crypt.dict(), num))
        nxt += 1
    trailer['ID'] = [file_id, file_id]
    for i in range(0, len(packed), 40):
        head, body = b'', b''
        for k, (n, v) in enumerate(packed[i:i + 40]):
            head += b'%d %d ' % (n, len(body))
            body += dump(v, num) + b'\n'
            place[n] = ('c', nxt, k)
        d, data = _encode(Stream(head + body, {'Type': Name('ObjStm'), 'N': len(packed[i:i + 40]),
                                              'First': len(head)}), compress)
        emit_stream(nxt, d, data)
        nxt += 1
    start = len(out)
    if objstm:
        place[nxt] = ('n', start)
        rows = b'\0' + struct.pack('>IH', 0, 65535)
        for n in range(1, nxt + 1):
            p = place[n]
            rows += (b'\1' + struct.pack('>IH', p[1], 0)) if p[0] == 'n' else (b'\2' + struct.pack('>IH', p[1], p[2]))
        d, data = _encode(Stream(rows, {'Type': Name('XRef'), 'W': [1, 4, 2], 'Size': nxt + 1, **trailer}), compress)
        out.extend(b'%d 0 obj\n' % nxt + dump({**d, 'Length': len(data)}, num) + b'\nstream\n' + data
                   + b'\nendstream\nendobj\n')
    else:
        out.extend(b'xref\n0 %d\n0000000000 65535 f \n' % nxt)
        for n in range(1, nxt):
            out.extend(b'%010d 00000 n \n' % place[n][1])
        out.extend(b'trailer\n' + dump({'Size': nxt, **trailer}, num) + b'\n')
    out.extend(b'startxref\n%d\n%%%%EOF\n' % start)
    return bytes(out)
