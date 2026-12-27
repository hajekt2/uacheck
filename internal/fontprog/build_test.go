package fontprog

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func u16(values ...int) []byte {
	var b []byte
	for _, v := range values {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return b
}

func u32(values ...int) []byte {
	var b []byte
	for _, v := range values {
		b = binary.BigEndian.AppendUint32(b, uint32(v))
	}
	return b
}

func join(parts ...[]byte) []byte { return slices.Concat(parts...) }

// sfnt assembles a program from tag and table pairs.
func sfnt(version string, tables ...any) []byte {
	count := len(tables) / 2
	directory := join([]byte(version), u16(count, 0, 0, 0))
	var body []byte
	offset := 12 + 16*count
	for i := 0; i < len(tables); i += 2 {
		tag, table := tables[i].(string), tables[i+1].([]byte)
		directory = join(directory, []byte(tag), u32(0, offset+len(body), len(table)))
		body = append(body, table...)
	}
	return join(directory, body)
}

func headTable(units int) []byte {
	b := make([]byte, 54)
	binary.BigEndian.PutUint16(b[18:], uint16(units))
	return b
}

func maxpTable(glyphs int) []byte { return join(u32(0x5000), u16(glyphs)) }

func hheaTable(long int) []byte {
	b := make([]byte, 36)
	binary.BigEndian.PutUint16(b[34:], uint16(long))
	return b
}

type encodingRecord struct {
	platform, encoding int
	body               []byte
}

func cmapTable(records ...encodingRecord) []byte {
	head := u16(0, len(records))
	var bodies []byte
	for _, r := range records {
		head = join(head, u16(r.platform, r.encoding), u32(4+8*len(records)+len(bodies)))
		bodies = append(bodies, r.body...)
	}
	return join(head, bodies)
}

func format0(glyphs map[int]byte) []byte {
	ids := make([]byte, 256)
	for code, gid := range glyphs {
		ids[code] = gid
	}
	return join(u16(0, 262, 0), ids)
}

// format4 takes segments as start, end, delta, range offset.
func format4(glyphIDs []int, segments ...[4]int) []byte {
	var ends, starts, deltas, offsets []int
	for _, s := range segments {
		starts, ends = append(starts, s[0]), append(ends, s[1])
		deltas, offsets = append(deltas, s[2]), append(offsets, s[3])
	}
	n := len(segments)
	body := join(u16(ends...), u16(0), u16(starts...), u16(deltas...), u16(offsets...), u16(glyphIDs...))
	return join(u16(4, 14+len(body), 0, 2*n, 0, 0, 0), body)
}

func format6(first int, glyphs ...int) []byte {
	return join(u16(6, 10+2*len(glyphs), 0, first, len(glyphs)), u16(glyphs...))
}

func format12(groups ...[3]int) []byte {
	b := join(u16(12, 0), u32(16+12*len(groups), 0, len(groups)))
	for _, g := range groups {
		b = append(b, u32(g[0], g[1], g[2])...)
	}
	return b
}

func postHeader(format int) []byte { return join(u32(format), make([]byte, 28)) }

func pascal(names ...string) []byte {
	var b []byte
	for _, n := range names {
		b = append(append(b, byte(len(n))), n...)
	}
	return b
}

// index builds a CFF INDEX with two-byte offsets.
func index(items ...[]byte) []byte {
	if len(items) == 0 {
		return u16(0)
	}
	b := join(u16(len(items)), []byte{2}, u16(1))
	end := 1
	for _, item := range items {
		end += len(item)
		b = append(b, u16(end)...)
	}
	return join(b, join(items...))
}

// num encodes an integer in the fixed five-byte DICT form, so that offsets can
// be patched without moving anything.
func num(v int) []byte { return join([]byte{29}, u32(v)) }

func entry(op int, operands ...[]byte) []byte {
	code := []byte{byte(op)}
	if op > 0xff {
		code = []byte{12, byte(op)}
	}
	return join(join(operands...), code)
}

// cs encodes a charstring: ints are numbers, bytes are copied.
func cs(parts ...any) []byte {
	var b []byte
	for _, p := range parts {
		switch v := p.(type) {
		case int:
			b = append(b, 28, byte(v>>8), byte(v))
		case []byte:
			b = append(b, v...)
		default:
			panic(fmt.Sprintf("charstring part %T", p))
		}
	}
	return b
}

var (
	endchar  = []byte{14}
	ret      = []byte{11}
	callsubr = []byte{10}
	gsubr    = []byte{29}
	rmoveto  = []byte{21}
	hmoveto  = []byte{22}
	vmoveto  = []byte{4}
	hstem    = []byte{1}
	hintmask = []byte{19, 0x80}
	rlineto  = []byte{5}
)

type privateSpec struct {
	defaultWidth, nominalWidth int
	subrs                      [][]byte
}

type fontDictSpec struct {
	matrix  []byte // FontMatrix operands, or nil
	private privateSpec
}

type cffSpec struct {
	charStrings [][]byte
	charset     []byte // nil selects ISOAdobe
	encoding    []byte // nil selects Standard
	strings     []string
	global      [][]byte
	top         []byte // extra Top DICT entries
	private     privateSpec

	cid      bool
	fdSelect []byte
	fonts    []fontDictSpec
}

func (p privateSpec) build() (dict, subrs []byte) {
	dict = join(entry(opDefaultWidthX, num(p.defaultWidth)), entry(opNominalWidthX, num(p.nominalWidth)))
	if len(p.subrs) > 0 {
		dict = join(dict, entry(opSubrs, num(len(dict)+6)))
		subrs = index(p.subrs...)
	}
	return dict, subrs
}

func (s cffSpec) build() []byte {
	var strs [][]byte
	for _, v := range s.strings {
		strs = append(strs, []byte(v))
	}
	// The Top DICT has a fixed size once its keys are chosen, so lay it out
	// twice: first to measure, then with the real offsets.
	var offsets struct{ charset, encoding, charStrings, private, privateSize, fdArray, fdSelect int }
	topDict := func() []byte {
		top := join(s.top, entry(opCharStrings, num(offsets.charStrings)))
		if s.cid {
			top = join(entry(opROS, num(391), num(392), num(0)), top,
				entry(opFDArray, num(offsets.fdArray)), entry(opFDSelect, num(offsets.fdSelect)))
		} else {
			top = join(top, entry(opPrivate, num(offsets.privateSize), num(offsets.private)))
		}
		if s.charset != nil {
			top = join(top, entry(opCharset, num(offsets.charset)))
		}
		if s.encoding != nil {
			top = join(top, entry(opEncoding, num(offsets.encoding)))
		}
		return top
	}
	head := func() []byte {
		return join([]byte{1, 0, 4, 2}, index([]byte("Test")), index(topDict()), index(strs...), index(s.global...))
	}
	at := len(head())
	var tail []byte
	place := func(part []byte) int {
		offset := at + len(tail)
		tail = append(tail, part...)
		return offset
	}
	if s.charset != nil {
		offsets.charset = place(s.charset)
	}
	if s.encoding != nil {
		offsets.encoding = place(s.encoding)
	}
	offsets.charStrings = place(index(s.charStrings...))
	if s.cid {
		offsets.fdSelect = place(s.fdSelect)
		var dicts [][]byte
		for _, font := range s.fonts {
			private, subrs := font.private.build()
			where := place(join(private, subrs))
			dict := entry(opPrivate, num(len(private)), num(where))
			if font.matrix != nil {
				dict = join(font.matrix, []byte{12, 7}, dict)
			}
			dicts = append(dicts, dict)
		}
		offsets.fdArray = place(index(dicts...))
	} else {
		private, subrs := s.private.build()
		offsets.private, offsets.privateSize = place(join(private, subrs)), len(private)
	}
	return join(head(), tail)
}

func encrypt(plain []byte, r uint16) []byte {
	out := make([]byte, len(plain))
	for i, p := range plain {
		out[i] = p ^ byte(r>>8)
		r = (uint16(out[i])+r)*52845 + 22719
	}
	return out
}

// t1num encodes a Type 1 charstring number.
func t1num(v int) []byte { return join([]byte{255}, u32(v)) }

func hsbw(width int) []byte { return join(t1num(0), t1num(width), []byte{13, 14}) }

type type1Glyph struct {
	name string
	code []byte
}

type type1Spec struct {
	header string // clear text before eexec; a default when empty
	glyphs []type1Glyph
	subrs  [][]byte
	lenIV  *int
	rd, nd string
	close  string // what follows the Subrs entries; "ND" when empty
	hex    bool
}

const plainHeader = `%!PS-AdobeFont-1.0: Test
12 dict begin
/FontInfo 1 dict dup begin /Notice (eexec (nested) \) text) readonly def end readonly def
/FontName /Test def
/FontMatrix [0.001 0 0 0.001 0 0] readonly def
/Encoding StandardEncoding def
currentdict end
currentfile eexec`

func (s type1Spec) build() []byte {
	header := s.header
	if header == "" {
		header = plainHeader
	}
	rd, nd := s.rd, s.nd
	if rd == "" {
		rd, nd = "RD", "ND"
	}
	lenIV := 4
	if s.lenIV != nil {
		lenIV = *s.lenIV
	}
	seal := func(code []byte) []byte {
		if lenIV < 0 {
			return code
		}
		return encrypt(join(make([]byte, lenIV), code), 4330)
	}
	var p strings.Builder
	p.WriteString("XXXXdup /Private 8 dict dup begin\n")
	fmt.Fprintf(&p, "/%s {string currentfile exch readstring pop} executeonly def\n", rd)
	if s.lenIV != nil {
		fmt.Fprintf(&p, "/lenIV %d def\n", lenIV)
	}
	if s.subrs != nil {
		fmt.Fprintf(&p, "/Subrs %d array\n", len(s.subrs))
		for i, subr := range s.subrs {
			code := seal(subr)
			fmt.Fprintf(&p, "dup %d %d %s %s NP\n", i, len(code), rd, code)
		}
		p.WriteString(cmp.Or(s.close, "ND") + "\n")
	}
	fmt.Fprintf(&p, "2 index /CharStrings %d dict dup begin\n", len(s.glyphs))
	for _, g := range s.glyphs {
		code := seal(g.code)
		fmt.Fprintf(&p, "/%s %d %s %s %s\n", g.name, len(code), rd, code, nd)
	}
	p.WriteString("end\nend\nreadonly put\nmark currentfile closefile\n")
	cipher := encrypt([]byte(p.String()), 55665)
	if s.hex {
		cipher = []byte(hex.EncodeToString(cipher))
		for i := 64; i < len(cipher); i += 65 {
			cipher = slices.Insert(cipher, i, '\n')
		}
	}
	return join([]byte(header), []byte("\r\n"), cipher, []byte("\n"+strings.Repeat("0", 512)+"\ncleartomark\n"))
}

var kinds = []error{ErrAbsent, ErrMalformed, ErrUnsupported, ErrLimit}

// checkKind fails when err is not exactly one of the four declared kinds.
func checkKind(t testing.TB, err error) {
	t.Helper()
	if err == nil {
		return
	}
	matches := 0
	for _, kind := range kinds {
		if errors.Is(err, kind) {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("error %v matches %d kinds", err, matches)
	}
}

func wantKind(t *testing.T, err, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Errorf("error = %v, want %v", err, kind)
	}
}
