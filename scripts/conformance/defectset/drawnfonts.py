"""Fonts drawn by this file: TrueType, CFF and Type 1 programs that hold only the glyphs a document uses.

A glyph is a stem with one arm for every set bit of the character's position in CHARS, so every character has its own
shape. Glyph 0 is .notdef and glyph i+1 is the i-th requested character.
"""
import struct

CHARS = ' ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789.,:;-+=*/()%&!?•'

NAMES = {' ': 'space', '.': 'period', ',': 'comma', ':': 'colon', ';': 'semicolon', '-': 'hyphen', '+': 'plus',
         '=': 'equal', '*': 'asterisk', '/': 'slash', '(': 'parenleft', ')': 'parenright', '%': 'percent',
         '&': 'ampersand', '!': 'exclam', '?': 'question', '•': 'bullet',
         **dict(zip('0123456789', 'zero one two three four five six seven eight nine'.split()))}

BBOX = [40, -200, 800, 720]  # of every glyph, in thousandths of the em
ASCENT, DESCENT, CAP_HEIGHT = 720, -200, 700
TT_EM = 2048  # units per em of the TrueType programs; CFF and Type 1 use 1000


def glyph_name(ch):
    return NAMES.get(ch, ch)


def _advance(ch, bold):
    """Advance width in thousandths of the em: letters differ, as in a proportional font."""
    base = 250 if ch in ' ijlI.,:;!()' else 800 if ch in 'mwMW%' else 640 if ch.isupper() else 500
    return base + 3 * (CHARS.index(ch) % 13) + (40 if bold else 0)


def _boxes(ch, bold):
    """The shape of a character as separate boxes (x0, y0, x1, y1), in thousandths of the em."""
    if ch == ' ':
        return []
    bits, right = CHARS.index(ch), _advance(ch, bold) - 60
    low = -200 if ch in 'gjpqy,;' else 0
    stem = 130 if bold else 90
    arms = [(stem, low + 100 * i + 20, right, low + 100 * i + 80) for i in range(7) if bits >> i & 1]
    return [(40, low, stem, low + 700)] + arms


NOTDEF_WIDTH, NOTDEF = 600, [(60, 0, 100, 700), (100, 0, 500, 40), (100, 660, 500, 700), (500, 0, 540, 700)]


def _glyphs(chars, bold=False):
    """(advance, boxes) of .notdef and of every character."""
    return [(NOTDEF_WIDTH, NOTDEF)] + [(_advance(c, bold), _boxes(c, bold)) for c in chars]


def _tt(v):
    return round(v * TT_EM / 1000)


def width(ch, truetype=False, bold=False):
    """Width for a PDF font dictionary, equal to the width in the font program."""
    w = _advance(ch, bold)
    return _tt(w) * 1000 / TT_EM if truetype else w


# ---------------------------------------------------------------- TrueType

def _cmap(subtables):
    """subtables: list of (platform, encoding, {code: gid}). Format 4 for platforms 0 and 3, format 6 for platform 1."""
    head, body = struct.pack('>HH', 0, len(subtables)), b''
    for platform, encoding, codes in subtables:
        head += struct.pack('>HHI', platform, encoding, 4 + 8 * len(subtables) + len(body))
        if platform == 1:
            lo, hi = min(codes), max(codes)
            body += struct.pack('>HHHHH', 6, 10 + 2 * (hi - lo + 1), 0, lo, hi - lo + 1)
            body += b''.join(struct.pack('>H', codes.get(c, 0)) for c in range(lo, hi + 1))
            continue
        segments = [(c, (codes[c] - c) & 0xFFFF) for c in sorted(codes)] + [(0xFFFF, 1)]  # one per code
        n = len(segments)
        power = 1 << n.bit_length() - 1
        codes_, deltas = (b''.join(struct.pack('>H', s[i]) for s in segments) for i in (0, 1))
        table = struct.pack('>HHHH', 2 * n, 2 * power, power.bit_length() - 1, 2 * (n - power))
        table += codes_ + b'\0\0' + codes_ + deltas + bytes(2 * n)
        body += struct.pack('>HHH', 4, 6 + len(table), 0) + table
    return head + body


def _glyf(boxes):
    if not boxes:
        return b''
    points = [p for x0, y0, x1, y1 in boxes for p in ((x0, y0), (x0, y1), (x1, y1), (x1, y0))]  # clockwise
    points = [(_tt(x), _tt(y)) for x, y in points]
    xs, ys = [p[0] for p in points], [p[1] for p in points]
    out = struct.pack('>hhhhh', len(boxes), min(xs), min(ys), max(xs), max(ys))
    out += b''.join(struct.pack('>H', 4 * i + 3) for i in range(len(boxes))) + b'\0\0' + b'\1' * len(points)
    for v in (xs, ys):
        out += b''.join(struct.pack('>h', b - a) for a, b in zip([0] + v, v))
    return out + bytes(-len(out) % 4)


def _checksum(data):
    return sum(struct.unpack('>%dI' % (len(data) // 4), data)) & 0xFFFFFFFF


def truetype(chars, cmaps, bold=False):
    glyphs = _glyphs(chars, bold)
    data = [_glyf(boxes) for _, boxes in glyphs]
    offsets = [sum(map(len, data[:i])) for i in range(len(data) + 1)]
    box = [_tt(v) for v in BBOX]
    side = [_tt(boxes[0][0]) if boxes else 0 for _, boxes in glyphs]
    longest = max(len(boxes) for _, boxes in glyphs)
    tables = {
        'cmap': _cmap(cmaps),
        'glyf': b''.join(data),
        'head': struct.pack('>IIIIHHQQhhhhHHhhh', 0x10000, 0x10000, 0, 0x5F0F3CF5, 3, TT_EM, 0, 0, *box, int(bold), 8,
                            2, 1, 0),
        'hhea': struct.pack('>IhhhHhhhhhh8xhH', 0x10000, _tt(ASCENT), _tt(DESCENT), 0, _tt(900), box[0], 0, box[2], 1,
                            0, 0, 0, len(glyphs)),
        'hmtx': b''.join(struct.pack('>Hh', _tt(w), lsb) for (w, _), lsb in zip(glyphs, side)),
        'loca': struct.pack('>%dI' % len(offsets), *offsets),
        'maxp': struct.pack('>IHHHHHHHHHHHHHH', 0x10000, len(glyphs), 4 * longest, longest, 0, 0, 2, 0, 0, 0, 0, 0, 0,
                            0, 0),
        'post': struct.pack('>IIhhIIIII', 0x30000, 0, _tt(-100), _tt(50), 0, 0, 0, 0, 0)}
    n = len(tables)
    power = 1 << n.bit_length() - 1
    directory = struct.pack('>IHHHH', 0x10000, n, 16 * power, power.bit_length() - 1, 16 * (n - power))
    body, at = b'', {}
    for tag, table in sorted(tables.items()):
        padded = table + bytes(-len(table) % 4)
        at[tag] = 12 + 16 * n + len(body)
        directory += struct.pack('>4sIII', tag.encode(), _checksum(padded), at[tag], len(table))
        body += padded
    font = bytearray(directory + body)
    struct.pack_into('>I', font, at['head'] + 8, (0xB1B0AFBA - _checksum(font)) & 0xFFFFFFFF)
    return bytes(font)


# ---------------------------------------------------------------- CFF

def _number(v):
    """An integer in a charstring. Type 1 and Type 2 agree on these forms."""
    if -107 <= v <= 107:
        return bytes([v + 139])
    if 108 <= v <= 1131:
        return bytes([247 + (v - 108 >> 8), v - 108 & 255])
    if -1131 <= v <= -108:
        return bytes([251 + (-v - 108 >> 8), -v - 108 & 255])
    raise ValueError(v)


def _code(*items):
    """A charstring from integers and operator bytes."""
    return b''.join(i if isinstance(i, bytes) else _number(i) for i in items)


def _index(items):
    if not items:
        return b'\0\0'
    offsets = [1 + sum(map(len, items[:i])) for i in range(len(items) + 1)]
    return struct.pack('>HB', len(items), 4) + b''.join(struct.pack('>I', o) for o in offsets) + b''.join(items)


def _operator(op, *values):
    """A DICT entry. Every number takes five bytes, so offsets can be filled in without changing the length."""
    return b''.join(b'\x1d' + struct.pack('>i', v) for v in values) + bytes([op])


def cff(chars, name):
    """A CFF program that is not CID-keyed: in a CIDFont its CIDs are glyph indices (ISO 32000-1 9.7.4.2)."""
    default, nominal = 500, 600
    charstrings = []
    for w, boxes in _glyphs(chars):
        code, x, y = b'' if w == default else _code(w - nominal), 0, 0
        for x0, y0, x1, y1 in boxes:  # counterclockwise; the pen ends in the top left corner
            code += _code(x0 - x, y0 - y, b'\x15', x1 - x0, y1 - y0, x0 - x1, b'\x06')  # rmoveto, hlineto
            x, y = x0, y1
        charstrings.append(code + b'\x0e')  # endchar
    charstrings = _index(charstrings)
    # Predefined string ids: ASCII in code order from space = 1, and bullet = 116.
    charset = b'\0' + b''.join(struct.pack('>H', 116 if c == '•' else ord(c) - 31) for c in chars)
    private = _operator(20, default) + _operator(21, nominal)
    before, after = b'\1\0\4\4' + _index([name.encode()]), _index([name.encode()]) + _index([])

    def top(at):
        return _index([_operator(2, 391) + _operator(5, *BBOX) + _operator(15, at) + _operator(17, at + len(charset))
                       + _operator(18, len(private), at + len(charset) + len(charstrings))])
    return before + top(len(before) + len(top(0)) + len(after)) + after + charset + charstrings + private


# ---------------------------------------------------------------- Type 1

T1_CLEAR = '''%%!PS-AdobeFont-1.0: %(name)s 001.000
11 dict begin
/FontInfo 2 dict dup begin
/FullName (%(name)s) readonly def
/isFixedPitch false def
end readonly def
/FontName /%(name)s def
/PaintType 0 def
/FontType 1 def
/FontMatrix [0.001 0 0 0.001 0 0] readonly def
/Encoding StandardEncoding def
/FontBBox {%(bbox)s} readonly def
currentdict end
currentfile eexec
'''
T1_PRIVATE = b'''dup /Private 8 dict dup begin
/RD {string currentfile exch readstring pop} executeonly def
/ND {noaccess def} executeonly def
/NP {noaccess put} executeonly def
/BlueValues [] def
/MinFeature {16 16} def
/password 5839 def
/Subrs 1 array
dup 0 %d RD %s NP
ND
2 index /CharStrings %d dict dup begin
'''
T1_END = b'''end
end
readonly put
noaccess put
dup /FontName get exch definefont pop
mark currentfile closefile
'''


def _encrypt(data, r):
    out = bytearray()
    for c in bytes(4) + data:  # four leading bytes, as eexec and the default lenIV expect
        out.append(c ^ r >> 8)
        r = (out[-1] + r) * 52845 + 22719 & 0xFFFF
    return bytes(out)


def type1(chars, name, rename=None):
    """Returns (data, Length1, Length2, Length3). rename: {glyph name: name to use instead}."""
    glyphs = {'.notdef': (NOTDEF_WIDTH, NOTDEF)}
    for c in sorted(set(chars)):
        glyph = glyph_name(c)
        glyphs[(rename or {}).get(glyph, glyph)] = _advance(c, False), _boxes(c, False)
    subroutine = _encrypt(b'\x0b', 4330)  # return; some parsers expect a Subrs array, so there is one
    private = T1_PRIVATE % (len(subroutine), subroutine, len(glyphs))
    for glyph, (w, boxes) in glyphs.items():
        side = boxes[0][0] if boxes else 0
        code, x, y = _code(side, w, b'\x0d'), side, 0  # hsbw
        for x0, y0, x1, y1 in boxes:
            code += _code(x0 - x, y0 - y, b'\x15', x1 - x0, b'\x06', y1 - y0, b'\x07', x0 - x1, b'\x06\x09')
            x, y = x0, y1  # rmoveto hlineto vlineto hlineto closepath; closepath leaves the pen where it is
        code = _encrypt(code + b'\x0e', 4330)
        private += b'/%s %d RD %s ND\n' % (glyph.encode(), len(code), code)
    clear = (T1_CLEAR % {'name': name, 'bbox': ' '.join(map(str, BBOX))}).encode()
    hidden = _encrypt(private + T1_END, 55665)
    trailer = (b'0' * 64 + b'\n') * 8 + b'cleartomark\n'
    return clear + hidden + trailer, len(clear), len(hidden), len(trailer)
