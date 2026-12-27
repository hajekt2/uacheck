package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

func inlineEntry(d map[string]SyntaxValue, long, short string) (SyntaxValue, error) {
	v, ok := d[long]
	s, also := d[short]
	if ok && also {
		return SyntaxValue{}, fmt.Errorf("inline_duplicate_alias")
	}
	if also {
		return s, nil
	}
	return v, nil
}

// inlineExtentBounds are the plumbing bounds of one inline-image extent read.
// charge bounds the work of scanning the encoded data, limit and remaining bound
// the raw and decoded byte counts, components reports a colour space's component
// count, zero when the caller cannot read it, and flate holds the Flate reader
// the extent read reuses. A nil flate makes the read use a fresh reader, exactly
// as it did before one was shared.
type inlineExtentBounds struct {
	charge     func(int) bool
	limit      int64
	remaining  int64
	components func(SyntaxValue) int64
	flate      *inlineFlate
}

// flateResetter returns the reset seam a zlib reader publishes. Every reader
// zlib.NewReader returns has one; a reader that somehow did not would leave the
// nil seam in place, and every later image would then open its own reader,
// which is exactly the read this reuse replaced.
func flateResetter(reader io.ReadCloser) zlib.Resetter {
	reset, _ := reader.(zlib.Resetter)
	return reset
}

// inlineFlate reuses one zlib reader across every Flate inline-image extent read
// of one content scan. A fresh reader reserves a 32 KiB history buffer and its
// decompressor, and one document can carry thousands of inline images, so the
// reader is made once per scan and reset for each stream. Reset performs the same
// header check, decode and Adler-32 trailer check a new reader performs, so the
// extent and the decoded byte count are the ones a fresh reader gives. created
// counts the readers made, so a test can prove one reader serves every image of
// a scan.
type inlineFlate struct {
	reader  io.ReadCloser
	reset   zlib.Resetter
	created int
}

// decode reads data through the shared reader and reports how many encoded bytes
// it consumed and how many bytes it decoded.
func (f *inlineFlate) decode(data []byte, remaining int64) (n int, decoded int64, err error) {
	source := bytes.NewReader(data)
	if f.reset == nil {
		reader, openErr := zlib.NewReader(source)
		if openErr != nil {
			return 0, 0, openErr
		}
		f.reader, f.reset = reader, flateResetter(reader)
		f.created++
	} else if resetErr := f.reset.Reset(source, nil); resetErr != nil {
		return 0, 0, resetErr
	}
	count, err := io.Copy(io.Discard, io.LimitReader(f.reader, remaining+1))
	closeErr := f.reader.Close()
	if err == nil {
		err = closeErr
	}
	if count > remaining {
		err = contentBudgetError("inline_decode_limit")
	}
	return len(data) - source.Len(), count, err
}

var errInlineExtent = errors.New("inline_extent_unsupported")

// inlineImageExtent returns the encoded byte length of the inline image data
// that follows the ID operator, taken from the outer filter's end marker or the
// image geometry. It never scans for EI, which can occur inside arbitrary image
// bytes. decoded is the number of bytes a Flate read decoded, so the caller can
// charge them against its byte limit; every other filter returns zero.
func inlineImageExtent(l *contentLexer, d map[string]SyntaxValue, bounds inlineExtentBounds) (n int, decoded int64, err error) {
	filter, err := inlineEntry(d, "Filter", "F")
	if err != nil {
		return 0, 0, err
	}
	if filter.Kind == "array" {
		if len(filter.Array) == 0 {
			return 0, 0, fmt.Errorf("inline_filter_invalid")
		}
		filter = filter.Array[0]
	}
	data := l.data[l.pos:l.limit()]
	switch {
	case filter.Kind == "":
		n, err = inlineRawLength(d, bounds)
	case filter.Kind != "name":
		err = fmt.Errorf("inline_filter_invalid")
	case filter.Name == "ASCIIHexDecode" || filter.Name == "AHx":
		for n < len(data) && data[n] != '>' {
			b := data[n]
			if !rawPDFSpace(b) && !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F') {
				return 0, 0, fmt.Errorf("inline_hex_invalid")
			}
			if !bounds.charge(0) {
				return 0, 0, contentBudgetError("content_limit")
			}
			n++
		}
		n++
	case filter.Name == "ASCII85Decode" || filter.Name == "A85":
		for n+1 < len(data) && !(data[n] == '~' && data[n+1] == '>') {
			b := data[n]
			if !rawPDFSpace(b) && b != 'z' && !(b >= '!' && b <= 'u') {
				return 0, 0, fmt.Errorf("inline_ascii85_invalid")
			}
			if !bounds.charge(0) {
				return 0, 0, contentBudgetError("content_limit")
			}
			n++
		}
		n += 2
	case filter.Name == "RunLengthDecode" || filter.Name == "RL":
		for n < len(data) {
			if !bounds.charge(0) {
				return 0, 0, contentBudgetError("content_limit")
			}
			b := int(data[n])
			n++
			if b == 128 {
				break
			}
			if b < 128 {
				n += b + 1
			} else {
				n++
			}
		}
	case filter.Name == "FlateDecode" || filter.Name == "Fl":
		if bounds.remaining <= 0 {
			return 0, 0, contentBudgetError("inline_decode_limit")
		}
		if bounds.flate != nil {
			n, decoded, err = bounds.flate.decode(data, bounds.remaining)
			break
		}
		reader := bytes.NewReader(data)
		var z io.ReadCloser
		z, err = zlib.NewReader(reader)
		if err == nil {
			var count int64
			count, err = io.Copy(io.Discard, io.LimitReader(z, bounds.remaining+1))
			closeErr := z.Close()
			if err == nil {
				err = closeErr
			}
			if count > bounds.remaining {
				err = contentBudgetError("inline_decode_limit")
			}
			decoded = count
			n = len(data) - reader.Len()
		}
	default:
		err = errInlineExtent
	}
	if err != nil {
		return n, decoded, err
	}
	if n < 0 || n > len(data) {
		return n, decoded, fmt.Errorf("inline_data_truncated")
	}
	return n, decoded, nil
}

// Determine the encoded extent from the image geometry or the outer filter's
// end marker. Never scan for EI, which can occur inside arbitrary image bytes.
func (p *contentParser) inlineImage() error {
	d := map[string]SyntaxValue{}
	for p.l.space() && p.l.pos < len(p.l.data) {
		if p.l.data[p.l.pos] != '/' {
			if p.l.word() != "ID" {
				return fmt.Errorf("inline_dictionary_invalid")
			}
			break
		}
		k, err := p.l.value(0)
		if err != nil {
			return err
		}
		if _, ok := d[k.Name]; ok {
			return fmt.Errorf("inline_duplicate_key")
		}
		v, err := p.l.value(0)
		if err != nil {
			return err
		}
		d[k.Name] = v
	}
	p.l.advanceSegment()
	if p.l.pos >= p.l.limit() || !rawPDFSpace(p.l.data[p.l.pos]) {
		return fmt.Errorf("inline_data_separator_invalid")
	}
	p.l.pos++
	p.l.advanceSegment()
	data := p.l.data[p.l.pos:p.l.limit()]
	n, decoded, err := inlineImageExtent(&p.l, d, inlineExtentBounds{
		charge:    p.c.g.charge,
		limit:     int64(p.c.limits.Bytes),
		remaining: int64(p.c.limits.Bytes - p.c.bytes),
		components: func(cs SyntaxValue) int64 {
			return p.colorComponents(cs, 0)
		},
		flate: &p.c.imageFlate,
	})
	p.c.bytes += decoded
	p.c.g.spend(int(decoded / bytesPerStep))
	if err != nil {
		return err
	}
	if p.c.trace {
		trace := p.c.f.Contexts[p.index].Operators
		entry := &trace.Operators[len(trace.Operators)-1]
		v := p.c.g.value(SyntaxValue{Kind: "dictionary", Dict: d}, 0)
		entry.InlineDictionary = &v
		entry.InlineData = p.c.g.copyBytes(data[:n])
		if p.c.g.err != nil {
			return fmt.Errorf("content_limit")
		}
	}
	p.l.pos += n
	if p.l.pos < p.l.limit() && !rawPDFSpace(p.l.data[p.l.pos]) || !p.l.space() || p.l.word() != "EI" {
		return fmt.Errorf("inline_end_invalid")
	}
	if p.c.trace {
		trace := p.c.f.Contexts[p.index].Operators
		trace.Operators[len(trace.Operators)-1].End = p.endPosition(p.l.pos)
	}
	return nil
}

func inlineRawLength(d map[string]SyntaxValue, bounds inlineExtentBounds) (int, error) {
	width, err := inlineEntry(d, "Width", "W")
	if err != nil {
		return 0, err
	}
	height, err := inlineEntry(d, "Height", "H")
	if err != nil {
		return 0, err
	}
	bpc, err := inlineEntry(d, "BitsPerComponent", "BPC")
	if err != nil {
		return 0, err
	}
	mask, err := inlineEntry(d, "ImageMask", "IM")
	if err != nil {
		return 0, err
	}
	components := int64(1)
	if mask.Kind == "boolean" && mask.Boolean {
		one := int64(1)
		bpc = SyntaxValue{Kind: "integer", Integer: &one}
	} else {
		cs, err := inlineEntry(d, "ColorSpace", "CS")
		if err != nil {
			return 0, err
		}
		components = bounds.components(cs)
	}
	if width.Integer == nil || height.Integer == nil || bpc.Integer == nil || *width.Integer <= 0 || *height.Integer <= 0 || components <= 0 {
		return 0, fmt.Errorf("inline_geometry_unsupported")
	}
	w, h, b := *width.Integer, *height.Integer, *bpc.Integer
	if b != 1 && b != 2 && b != 4 && b != 8 && b != 16 {
		return 0, fmt.Errorf("inline_bpc_invalid")
	}
	limit := bounds.limit
	if w > limit || h > limit || w > (limit*8-7)/(b*components) {
		return 0, fmt.Errorf("inline_byte_limit")
	}
	row := (w*b*components + 7) / 8
	if row > limit/h {
		return 0, fmt.Errorf("inline_byte_limit")
	}
	return int(row * h), nil
}

// colorComponents reports the colour components of a colour space value, or
// zero when it is not read. resolve looks a name up in the caller's resources:
// false means the caller cannot read that name.
func colorComponents(v SyntaxValue, depth int, charge func(int) bool, resolve func(name string) (SyntaxValue, bool)) int64 {
	if !charge(depth) {
		return 0
	}
	if v.Kind == "name" {
		switch v.Name {
		case "DeviceGray", "G":
			return 1
		case "DeviceRGB", "RGB":
			return 3
		case "DeviceCMYK", "CMYK":
			return 4
		}
		if resolved, ok := resolve(v.Name); ok {
			return colorComponents(resolved, depth+1, charge, resolve)
		}
	}
	if v.Kind == "array" && len(v.Array) > 0 {
		switch v.Array[0].Name {
		case "Indexed", "I", "Separation":
			return 1
		case "CalGray":
			return 1
		case "CalRGB", "Lab":
			return 3
		case "DeviceN":
			if len(v.Array) > 1 && v.Array[1].Kind == "array" {
				return int64(len(v.Array[1].Array))
			}
		}
	}
	return 0
}

// colorComponents resolves the colour-space names the observer's resources
// hold.
func (p *contentParser) colorComponents(v SyntaxValue, depth int) int64 {
	return colorComponents(v, depth, p.c.g.charge, func(name string) (SyntaxValue, bool) {
		f, resolved := p.c.resource(p.resources.value, "ColorSpace", name, p.c.f.Contexts[p.index].Path)
		return resolved, f.State == "present"
	})
}
