package facts

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/encoding/charmap"

	"ua1.dev/uacheck/internal/pdf"
)

const (
	// maxContentSteps bounds the work of reading and scanning the content of one
	// document, in steps of the content reader.
	maxContentSteps = 128 << 20
	// maxText bounds the characters kept for one document. A font can map one
	// code to many, so the limits of the content reader do not cover it.
	maxText = 16 << 20
	// maxImageBytes bounds the image data decoded for one document. Beyond it an
	// image counts as unreadable.
	maxImageBytes = 512 << 20
	// maxImageSteps bounds the work of telling images in other formats apart by their
	// stored data. It is enough for 512 MB. These steps are not those for the content,
	// so that which image it is never costs the text after it.
	maxImageSteps = 16 << 20
)

// digest is a hash of a sequence that can be joined with the next one and cut
// out of a longer one. An element's digest then costs the same however much it
// contains, and nesting does not make the document quadratic. It tells contents
// apart; it does not protect against someone who builds two equal ones.
type digest struct {
	sum    uint64
	length int
}

const (
	digestPrime = 1<<61 - 1
	digestBase  = 0x0b5ad4eceda1ce2a
)

func digestMul(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	sum := lo&digestPrime + (lo>>61 | hi<<3)
	if sum >= digestPrime {
		sum -= digestPrime
	}
	return sum
}

func digestPower(n int) uint64 {
	result, base := uint64(1), uint64(digestBase)
	for ; n > 0; n >>= 1 {
		if n&1 != 0 {
			result = digestMul(result, base)
		}
		base = digestMul(base, base)
	}
	return result
}

func (d *digest) add(unit uint32) {
	d.sum = (digestMul(d.sum, digestBase) + uint64(unit) + 1) % digestPrime
	d.length++
}

func (d digest) String() string { return fmt.Sprintf("%016x-%d", d.sum, d.length) }

// join returns the digest of the sequence a followed by the sequence b.
func (a digest) join(b digest) digest {
	return digest{(digestMul(a.sum, digestPower(b.length)) + b.sum) % digestPrime, a.length + b.length}
}

// after returns the digest of what follows prefix in the sequence of d.
func (d digest) after(prefix digest) digest {
	n := d.length - prefix.length
	return digest{(d.sum + digestPrime - digestMul(prefix.sum, digestPower(n))) % digestPrime, n}
}

// passage is the readable content of one marked-content sequence.
type passage struct {
	text   []rune
	digest digest
	found  bool
	// unread is set when a part of it could not be read or decoded.
	unread bool
	// unknownImage is set when it has an image, but nothing tells which one.
	unknownImage bool
	// shared is set when another element names it too, or would have it otherwise.
	shared  bool
	drawing drawing
}

// drawing is a digest of the lines and areas painted in a passage. Coordinates are as
// written but relative to the first point, so it can move on the page. Drawings that
// differ only in the distance between their passages, or in the shading that sh names,
// have the same digest. In one document the neighbour tells their elements apart.
type drawing struct {
	digest digest
	path   digest    // since the last painting operator
	origin []float64 // the first point, nil before it
	placed bool      // a path from the origin is painted
}

func (d *drawing) construct(operator string, operands []pdf.SyntaxValue) {
	d.path.addOperator(operator)
	for i, v := range operands {
		n := v.Number
		if v.Integer != nil {
			n = float64(*v.Integer)
		}
		if len(d.origin) == i && i < 2 {
			d.origin = append(d.origin, n)
		}
		if operator != "re" || i < 2 { // the others are its size
			n -= d.origin[i%2]
		}
		// Producers round positions, so the last digits change when a drawing moves. The
		// offset is larger than the error of the subtraction, so that 11.005 - 10 and
		// 101.005 - 100 do not differ. That holds for coordinates up to 10,000,000; the
		// largest page has 14,400 units. No page has the numbers beyond the limit, and
		// processors convert them differently. Some also join a multiplication with the
		// addition after it, and round only once, unless it is converted.
		unit := uint32(operatorUnit)
		if n = math.Floor(float64(n*100) + 0.5 + 1e-6); math.Abs(n) < 1<<30 {
			unit = uint32(int32(n))
		}
		d.path.add(unit)
	}
}

// clip drops a path that is not painted.
func (d *drawing) clip() {
	if d.path = (digest{}); !d.placed {
		d.origin = nil
	}
}

func (d *drawing) paint(operator string) {
	d.path.addOperator(operator)
	d.digest, d.path, d.placed = d.digest.join(d.path), digest{}, d.origin != nil
}

// operatorUnit is not among the units that coordinates have.
const operatorUnit = 1 << 31

func (d *digest) addOperator(name string) {
	for _, c := range []byte(name) {
		d.add(operatorUnit | uint32(c))
	}
}

func (p *passage) addText(r rune) {
	p.text = append(p.text, r)
	// How a producer breaks lines and spaces words is not content.
	if !unicode.IsSpace(r) && !unicode.IsControl(r) {
		p.digest.add(uint32(r))
	}
}

func (p *passage) addImage(sum [sha256.Size]byte) {
	p.digest.add(unicode.MaxRune + 1)
	for i := 0; i < len(sum); i += 4 {
		p.digest.add(binary.BigEndian.Uint32(sum[i:]) | 1<<31)
	}
}

type passageKey struct {
	page   int
	stream pdf.Ref // zero for the content of the page itself
	mcid   int
}

// wholeObject takes the place of an MCID when an element owns all of an XObject.
const wholeObject = -1

func (c *Content) passageKey() passageKey {
	key := passageKey{page: c.Page, mcid: c.MCID}
	if c.Kind == XObject {
		key.stream, key.mcid = *c.Object, wholeObject
	} else if c.Stream != nil {
		key.stream = *c.Stream
	}
	return key
}

// passages reads what the content items refer to, in the order of the items. An
// item gets nil when it has no content of its own, as an annotation.
//
// The error is that of a stop, or a mistake in how the reader is called. An
// unreadable page is not an error.
func (t *Tree) passages(ctx context.Context) ([]*passage, error) {
	r := passageReader{source: &source{ctx: ctx, doc: t.source.doc}, steps: pdf.ContentSteps{Left: maxContentSteps}, imageSteps: pdf.ContentSteps{Left: maxImageSteps}, byKey: map[passageKey]*passage{}, complete: map[int]bool{}, images: map[pdf.Ref]*image{}}
	list := make([]*passage, len(t.contents))
	wanted := map[int]bool{}
	for i, c := range t.contents {
		if c.Kind != MarkedContent && c.Kind != XObject {
			continue
		}
		list[i] = &passage{unread: true}
		// A sequence or XObject belongs to one element. If more name it, the first
		// has it; a copy for each would make a small file expand without limit.
		if owner := r.byKey[c.passageKey()]; owner != nil {
			owner.shared = true
			continue
		} else if c.Page == 0 {
			continue
		}
		list[i].unread = false
		r.byKey[c.passageKey()] = list[i]
		wanted[c.Page] = true
	}
	var pages []pdf.Page
	for i, page := range r.doc.Pages {
		if wanted[i+1] {
			pages = append(pages, page)
		}
	}
	if err := t.readContent(ctx, r.batches(pages)); err != nil {
		return nil, err
	}
	if err := r.stopped(); err != nil {
		return nil, err
	}
	for key, p := range r.byKey {
		// Content that is not there is empty. But it has to be known that it is
		// not there: only streams painted on the page are searched.
		if !p.found && (!r.complete[key.page] || key.stream != pdf.Ref{}) {
			p.unread = true
		}
	}
	return list, nil
}

// readContent hands the content of the pages to the reader. The geometry of the content
// needs the same pages, so it is read along when someone expects it.
func (t *Tree) readContent(ctx context.Context, passages *pageBatches) error {
	if t.document == nil || !t.document.expectGeometry || t.document.contentGeometry != nil {
		return readTogether(ctx, t.source.doc, passages)
	}
	geometry, err := newGeoReader(ctx, t.document.PDF, t)
	if err != nil {
		return err
	}
	pages := geometry.batches(t.document.PDF.Pages)
	if err := readTogether(ctx, t.source.doc, passages, pages); err != nil {
		return err
	}
	if t.document.contentGeometry, err = geometry.finish(pages.pages); err != nil {
		return err
	}
	return nil
}

type passageReader struct {
	*source
	byKey map[passageKey]*passage
	// complete has the pages whose content was read to the end.
	complete   map[int]bool
	images     map[pdf.Ref]*image // nil for one that cannot be read
	imageBytes int
	imageSteps pdf.ContentSteps // left of maxImageSteps
	text       int              // of characters kept so far

	content *pdf.ContentFacts
	next    int // context to read next
	// ends has the places where the content reader left a context early.
	ends  map[string]pdf.ContentDiagnostic
	steps pdf.ContentSteps // left of maxContentSteps
	// resources has the XObject dictionaries of the current page and its forms. One
	// can be inherited through the whole page tree.
	resources map[pdf.Ref]dict // zero for the page itself
	// objects has where a reference in them leads. That can be a long chain.
	objects map[pdf.Ref]pdf.Ref
}

func (r *passageReader) batches(pages []pdf.Page) *pageBatches {
	r.objects = map[pdf.Ref]pdf.Ref{}
	return newPageBatches(pages, &r.steps, func(pages []pdf.Page, content *pdf.ContentFacts, early bool) {
		r.content, r.next = content, 0
		r.ends = map[string]pdf.ContentDiagnostic{}
		for _, d := range content.Diagnostics {
			if _, known := r.ends[d.Path]; !known && d.Position != nil {
				r.ends[d.Path] = d
			}
		}
		for _, page := range pages {
			if r.next < len(content.Contexts) && content.Contexts[r.next].Page == page.ObjectRef {
				r.complete[page.Index+1] = !early
				r.resources = map[pdf.Ref]dict{}
				r.context(page.Index+1, nil)
			}
		}
	})
}

// pageBatches divides the pages for one reader of their content. Use gets each batch, and
// also learns whether the content reader stopped early. The content reader stops at a work
// limit that holds for one call, however many pages it covers, so a batch that
// reaches it is halved until every page has had the whole limit for itself. A
// size that was too large is tried again after four reads: at once would waste
// every second read of a long document, and never would let one page with much
// content make all later batches small.
type pageBatches struct {
	pages      []pdf.Page // that were not read
	steps      *pdf.ContentSteps
	use        func(pages []pdf.Page, content *pdf.ContentFacts, early bool)
	size, good int
}

func newPageBatches(pages []pdf.Page, steps *pdf.ContentSteps, use func([]pdf.Page, *pdf.ContentFacts, bool)) *pageBatches {
	return &pageBatches{pages: pages, steps: steps, use: use, size: 16}
}

// next returns the pages to read next. There are none at the end, or when no steps are left.
func (b *pageBatches) next() []pdf.Page {
	if b.steps.Left <= 0 {
		return nil
	}
	b.size = min(b.size, len(b.pages))
	return b.pages[:b.size]
}

// read takes the content of the pages that next returned.
func (b *pageBatches) read(content *pdf.ContentFacts) {
	early := stoppedEarly(content)
	if b.size > 1 && early {
		b.size, b.good = b.size/2, 0
		return
	}
	b.use(b.pages[:b.size], content, early)
	b.pages = b.pages[b.size:]
	if b.good++; b.good == 4 || early { // the latter was a page alone
		b.size, b.good = b.size*2, 0
	}
}

// inBatches reads the pages with one function and hands the result to the other. It returns
// the pages for which no steps were left.
func inBatches(pages []pdf.Page, steps *pdf.ContentSteps, read func([]pdf.Page) (*pdf.ContentFacts, error), use func([]pdf.Page, *pdf.ContentFacts, bool)) ([]pdf.Page, error) {
	b := newPageBatches(pages, steps, use)
	for {
		batch := b.next()
		if len(batch) == 0 {
			return b.pages, nil
		}
		content, err := read(batch)
		if err != nil {
			return nil, err
		}
		b.read(content)
	}
}

// readTogether reads the content of pages for several readers. Those that are at the same
// batch share it, so that it is parsed only once and no content waits for another reader.
func readTogether(ctx context.Context, doc *pdf.Document, readers ...*pageBatches) error {
	if doc.FullPageContentCached() {
		for _, r := range readers {
			if len(r.pages) > r.size && len(r.pages) == len(doc.Pages) {
				r.size = len(r.pages)
			}
		}
	}
	for {
		var batch []pdf.Page // the one that comes first
		for _, r := range readers {
			if next := r.next(); len(next) > 0 && (batch == nil || next[0].Index < batch[0].Index) {
				batch = next
			}
		}
		if batch == nil {
			return nil
		}
		var same []*pageBatches
		var steps []*pdf.ContentSteps
		for _, r := range readers {
			if slices.Equal(r.next(), batch) {
				same, steps = append(same, r), append(steps, r.steps)
			}
		}
		contents, err := doc.PageContentFor(ctx, batch, steps...)
		if err != nil {
			return err
		}
		for i, r := range same {
			r.read(contents[i])
		}
	}
}

// stoppedEarly reports whether the reader gave up for a reason that also
// affects what follows on other pages.
func stoppedEarly(content *pdf.ContentFacts) bool {
	for _, d := range content.Diagnostics {
		// How content links to the structure tree is not asked here.
		if d.Path == "content" && !strings.HasPrefix(d.Code, "linkage_") {
			return true
		}
	}
	for _, d := range content.Fonts.Diagnostics {
		if d.Code == "font_work_or_byte_limit" {
			return true
		}
	}
	return false
}

// context reads the next page or form XObject. The content reader has decoded
// its text and listed its marked content, but it does not say which images are
// painted. So the operators are read once more, counting along in both lists.
// Outer is the passage the form is painted in, if any.
func (r *passageReader) context(page int, outer *passage) {
	c := &r.content.Contexts[r.next]
	r.next++
	open := []*passage{outer}
	// A context that the content reader left early is good up to that point.
	if complete := r.scan(c, page, &open); !complete || !c.Complete {
		r.complete[page] = false
		for _, p := range open {
			if p != nil {
				p.unread = true
			}
		}
	}
	// Skip forms that the scan did not reach.
	for r.next < len(r.content.Contexts) && strings.HasPrefix(r.content.Contexts[r.next].Path, c.Path+"/forms/") {
		r.next++
	}
}

// scan reports whether it reached the end. The last member of open is the
// passage that owns what is painted now, nil when no element does.
func (r *passageReader) scan(c *pdf.ContentContext, page int, open *[]*passage) bool {
	data, ok := r.streams(c)
	if !ok {
		return false
	}
	var stream pdf.Ref
	if c.Form != nil {
		stream = *c.Form
	}
	scanner := pdf.NewContentScanner(data, &r.steps.Left)
	marked, text, images := 0, 0, 0
	for r.stopped() == nil {
		operator, operands, more, err := scanner.Next()
		// This can go a little below zero. The values were read, so the scan of the last
		// operands is still complete.
		r.steps.Left -= scanner.Values()
		if err != nil || !more {
			return err == nil
		}
		owner := (*open)[len(*open)-1]
		switch operator {
		case "BMC", "BDC":
			if marked == len(c.Marked) {
				return false
			}
			mark := c.Marked[marked]
			marked++
			// The innermost sequence that means something owns the content.
			if mark.Artifact {
				owner = nil
			} else if mark.MCID != nil {
				// It may be nobody's, but it is not part of the one around it.
				if owner = r.byKey[passageKey{page, stream, int(*mark.MCID)}]; owner != nil {
					owner.found = true
				}
			}
			if owner != nil && mark.End == nil { // the content reader stopped inside
				owner.unread = true
			}
			*open = append(*open, owner)
		case "EMC":
			if len(*open) == 1 {
				return false
			}
			*open = (*open)[:len(*open)-1]
		case "Tj", "TJ", "'", "\"":
			if text == len(c.Text) {
				return false
			}
			if owner != nil {
				r.show(owner, c.Text[text])
			}
			text++
		case "m", "l", "c", "v", "y", "h", "re": // the scan counted the operands
			if owner != nil {
				owner.drawing.construct(operator, operands)
			}
		case "n":
			if owner != nil {
				owner.drawing.clip()
			}
		case "f", "F", "f*", "S", "s", "B", "B*", "b", "b*", "sh":
			if owner != nil {
				owner.drawing.paint(operator)
			}
		case "Do":
			if len(operands) != 1 {
				return false
			}
			r.paint(c, page, r.xobject(r.xobjects(c, stream), operands[0].Name), owner)
		case "ID": // the entries since BI are its operands
			if images == c.InlineImages {
				return false
			}
			images++
			entries := map[string]pdf.SyntaxValue{}
			for i := 0; i+1 < len(operands); i += 2 {
				entries[operands[i].Name] = operands[i+1]
			}
			// This decodes the data again, at most as much as the content reader did.
			encoded, err := scanner.InlineImageData(entries)
			if err != nil {
				return false
			}
			if owner != nil {
				owner.addImage(sha256.Sum256(encoded))
			}
		}
	}
	return false
}

// streams joins the content streams of a page or returns that of a form, up to
// the place where the content reader stopped.
func (r *passageReader) streams(c *pdf.ContentContext) ([]byte, bool) {
	var data []byte
	end := r.ends[c.Path].Position
	if c.Complete {
		// The place is that of a remark about content that was read, such as an MCID
		// that is used twice.
		end = nil
	}
	// Without a place, the reader could not even begin. A form always has a
	// stream, but one that the reader did not open may not say so.
	if !c.Complete && end == nil || c.Form != nil && len(c.Streams) == 0 {
		return nil, false
	}
	for i, s := range c.Streams {
		part := c.Data[s.Start:][:s.Length]
		if end != nil && i == end.Segment {
			return append(data, part[:min(end.Offset, len(part))]...), true
		}
		// A token ends where the stream ends (ISO 32000-1, 7.8.2).
		data = append(append(data, part...), '\n')
	}
	return data, true
}

func (r *passageReader) show(p *passage, span pdf.TextSpan) {
	winAnsi := false
	if span.Font.Resource != nil {
		winAnsi = plainWinAnsi(&r.content.Fonts.Resources[*span.Font.Resource])
	}
	for _, codes := range span.Strings {
		p.unread = p.unread || !codes.Complete
		for _, code := range codes.Codes {
			switch {
			case r.text > maxText:
				p.unread = true
				return
			case code.Unicode != nil:
				r.text += max(1, len(*code.Unicode))
				for _, c := range *code.Unicode {
					p.addText(c)
				}
			case winAnsi && len(code.Bytes) == 1 && len(code.GlyphName) == 0:
				r.text++
				p.addText(winAnsiRune(code.Bytes[0]))
			default:
				r.text++
				p.addText(unicode.ReplacementChar)
				p.unread = true
			}
		}
	}
}

// winAnsiRune decodes WinAnsiEncoding. It is Windows code page 1252, except that
// the codes unused there stand for a bullet (ISO 32000-1, D.2, note 3).
func winAnsiRune(code byte) rune {
	r := charmap.Windows1252.DecodeByte(code)
	if code == 0x7f || r == unicode.ReplacementChar {
		return '\u2022'
	}
	return r
}

// plainWinAnsi reports a simple font without a ToUnicode map whose codes are
// those of WinAnsiEncoding. Many files rely on that (ISO 14289-1, 7.21.7).
func plainWinAnsi(f *pdf.FontResource) bool {
	if f.ToUnicode.State != "absent" || len(f.Descendants) > 0 || !f.Encoding.Complete {
		return false
	}
	for _, slot := range []pdf.GraphSlot{f.Encoding.Slot, f.Encoding.BaseEncoding} {
		if slot.State == "present" && slot.Value != nil && string(slot.Value.Name) == "WinAnsiEncoding" {
			return true
		}
	}
	return false
}

func (r *passageReader) paint(c *pdf.ContentContext, page int, object pdf.Ref, owner *passage) {
	// An element that names the XObject itself owns all of it, wherever it is
	// painted. It has the content once, however often that is.
	if whole := r.byKey[passageKey{page, object, wholeObject}]; whole != nil {
		// The element around it would have the content if this one did not name it.
		whole.shared = whole.shared || owner != nil
		if owner = whole; whole.found {
			owner = nil
		}
		whole.found = true
	}
	// A form has a context of its own, which comes next in the list.
	if r.next < len(r.content.Contexts) {
		next := &r.content.Contexts[r.next]
		if next.Form != nil && *next.Form == object && strings.HasPrefix(next.Path, c.Path+"/forms/") {
			r.context(page, owner)
			return
		}
	}
	if owner == nil {
		return
	}
	if image := r.image(object); image != nil {
		owner.addImage(image.sum)
		owner.unknownImage = owner.unknownImage || !image.known
	} else {
		owner.unread = true
	}
}

// xobject finds an XObject resource, or returns the zero reference.
func (r *passageReader) xobject(d dict, name string) pdf.Ref {
	raw := d.entries[name]
	if raw.Ref == nil || d.duplicates[name] {
		return pdf.Ref{}
	}
	object, known := r.objects[*raw.Ref]
	if !known {
		if v, reason := r.resolve(raw, "stream"); reason == "" && v.Kind != "" {
			object = *v.ref
		}
		r.objects[*raw.Ref] = object
	}
	return object
}

// xobjects returns the XObject resources of a form, or of the page itself when
// form is zero. They are empty when they are not known.
func (r *passageReader) xobjects(c *pdf.ContentContext, form pdf.Ref) dict {
	named, known := r.resources[form]
	if !known {
		resources, _ := r.resourcesOf(c.Page, form)
		objects, _ := r.get(r.newDict(resources), "XObject", "dictionary")
		named = r.newDict(objects)
		r.resources[form] = named
	}
	return named
}

// resourcesOf returns the resources of a form, or of the page itself when form is
// zero. A form without any uses those of the page. A page can inherit them.
func (s *source) resourcesOf(page, form pdf.Ref) (value, string) {
	owner := form
	if form == (pdf.Ref{}) {
		owner = page
	}
	for range maxDepth {
		v, reason := s.resolve(reference(owner), "dictionary", "stream")
		if reason != "" {
			return value{}, reason
		}
		d := s.newDict(v)
		resources, reason := s.get(d, "Resources", "dictionary")
		if reason != "" || resources.Kind != "" {
			return resources, reason
		}
		if form != (pdf.Ref{}) {
			return s.resourcesOf(page, pdf.Ref{})
		}
		parent, reason := s.get(d, "Parent", "dictionary")
		if reason != "" || parent.ref == nil {
			return value{}, reason
		}
		owner = *parent.ref
	}
	return value{}, WhyDepthLimit
}

// image is a digest of the size and data of an image. It is zero and not known when
// the file does not prove what the data is. That there is an image is certain then,
// so only the identity of an element depends on it, not what it shows.
type image struct {
	sum   [sha256.Size]byte
	known bool
}

// image returns nil for something else and for an image that cannot be read.
func (r *passageReader) image(ref pdf.Ref) *image {
	found, known := r.images[ref]
	if !known {
		found = r.readImage(ref)
		r.images[ref] = found
	}
	return found
}

func (r *passageReader) readImage(ref pdf.Ref) *image {
	v, reason := r.resolve(reference(ref), "stream")
	if reason != "" || r.imageBytes >= maxImageBytes {
		return nil
	}
	d := r.newDict(v)
	subtype, reason := r.get(d, "Subtype", "name")
	if reason != "" || subtype.Name != "Image" {
		return nil
	}
	var numbers [3]int64 // no image can be read without them
	for i, key := range []string{"Width", "Height", "Length"} {
		number, reason := r.get(d, key, "integer")
		if reason != "" || number.Kind == "" {
			return nil
		}
		numbers[i] = *number.Integer
	}
	data, known, err := r.doc.ContentStreamBytes(r.ctx, ref)
	r.note(err)
	r.imageBytes += len(data)
	if !known && err == nil && r.undecodedFormat(v, d) {
		data, known, err = r.doc.SyntaxStoredStreamBytes(r.ctx, ref, &r.imageSteps)
		if r.note(err); !known {
			return &image{}
		}
	}
	if !known || err != nil {
		// It may have been decoded up to the limit of the reader.
		r.imageBytes += int(pdf.DefaultLimits().Bytes)
		return nil
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d %d ", numbers[0], numbers[1])
	h.Write(data)
	return &image{[sha256.Size]byte(h.Sum(nil)), true}
}

// undecodedFormat reports whether the data of an image is not known because it
// is in a format that the reader does not decode, and not for another reason.
func (r *passageReader) undecodedFormat(v value, d dict) bool {
	filter, reason := r.get(d, "Filter", "name", "array")
	if n := len(filter.Array); reason == "" && n > 0 { // the format is the last filter
		filter, reason = r.resolve(filter.Array[n-1], "name")
	}
	_, external := d.entries["F"]
	switch filter.Name {
	case "DCTDecode", "JPXDecode", "CCITTFaxDecode", "JBIG2Decode":
		return reason == "" && !external && !v.Duplicate
	}
	return false
}
