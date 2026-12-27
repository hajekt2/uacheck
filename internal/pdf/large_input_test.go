package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

func documentWith(t *testing.T, objects ...string) *Document {
	t.Helper()
	all := append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	}, objects...)
	doc, err := Read(t.Context(), pdftest.Serialize(all))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// The ordinary budget of one object ends after about 33,000 references in one
// array. These are the long lists of large documents.
func TestSyntaxObjectReadsLongLists(t *testing.T) {
	nums := strings.Builder{}
	for i := range 5000 {
		fmt.Fprintf(&nums, "%d [%s] ", i, strings.Repeat("3 0 R ", 10))
	}
	for name, tc := range map[string]struct {
		object string
		length func(SyntaxValue) int
		want   int
	}{
		"kids": {"<< /K [" + strings.Repeat("3 0 R ", 45000) + "] >>",
			func(v SyntaxValue) int { return len(v.Dict["K"].Array) }, 45000},
		"parent tree": {"<< /Nums [" + nums.String() + "] >>",
			func(v SyntaxValue) int { return len(v.Dict["Nums"].Array) }, 10000},
		"glyph widths": {"<< /W [0 [" + strings.Repeat("500 ", 65536) + "]] >>",
			func(v SyntaxValue) int { return len(v.Dict["W"].Array[1].Array) }, 65536},
	} {
		t.Run(name, func(t *testing.T) {
			v, err := documentWith(t, tc.object).SyntaxObject(t.Context(), Ref{Object: 4})
			if err != nil || tc.length(v) != tc.want {
				t.Fatalf("list not read in full: %v", err)
			}
		})
	}
}

// Dense objects stop with the named reason. However many of them a file holds, they
// keep a bounded amount of memory, and an ordinary object is still read.
func TestSyntaxObjectBoundsHostileLists(t *testing.T) {
	live := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	for name, tc := range map[string]struct{ count, values, refusedFrom int }{
		"largest accepted size": {2, (4<<20 - 4096) / 2, 0},
		"many objects":          {40, 100000, 10},
	} {
		t.Run(name, func(t *testing.T) {
			dense := "[" + strings.Repeat("0 ", tc.values) + "]"
			doc := documentWith(t, append(slices.Repeat([]string{dense}, tc.count), "<< /K [3 0 R] >>")...)
			before := live()
			for i := range tc.count {
				ref := Ref{Object: 4 + i}
				_, err := doc.SyntaxObject(t.Context(), ref)
				if err != nil {
					if !strings.Contains(err.Error(), "PDF traversal node limit exceeded") {
						t.Fatal(err)
					}
					if kept := doc.syntaxCache.values[ref]; kept.err == nil || kept.value.Array != nil {
						t.Fatalf("object %d: the failure keeps a partial value", ref.Object)
					}
				} else if i >= tc.refusedFrom {
					t.Fatalf("object %d: hostile list accepted", ref.Object)
				}
			}
			if after := live(); after > before+200<<20 {
				t.Fatalf("hostile lists keep %d MiB", (after-before)>>20)
			}
			v, err := doc.SyntaxObject(t.Context(), Ref{Object: 4 + tc.count})
			if err != nil || len(v.Dict["K"].Array) != 1 {
				t.Fatalf("ordinary object refused after hostile ones: %v", err)
			}
			runtime.KeepAlive(doc)
		})
	}
}

// Every string of an encrypted object is paired with its decrypted value. An object
// for which the budget ends before that is a failure, never a value with holes.
func TestSyntaxObjectEncryptedStringsNeedTheWholeBudget(t *testing.T) {
	target := func(values int) string { return "<< /A [" + strings.Repeat("0 ", values) + "] /Z (en) >>" }
	filler := "<< /B [" + strings.Repeat("3 0 R ", 145000) + "] >>"
	for _, tc := range []struct {
		name    string
		objects []string
		refused bool
	}{
		{"enough budget", []string{target(40000)}, false},
		{"one large object", []string{target(60000)}, true},
		{"after another large object", []string{target(40000), filler}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := cryptMetadataFixture("<< /CFM /V2 /Length 16 >>", "/StmF /Identity /StrF /Identity", tc.objects...)
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			if len(tc.objects) > 1 {
				if _, err := doc.SyntaxObject(t.Context(), Ref{Object: 19}); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 { // the second call answers from the cache
				v, err := doc.SyntaxObject(t.Context(), Ref{Object: 18})
				if tc.refused {
					if err == nil || !strings.Contains(err.Error(), "PDF traversal node limit exceeded") || v.Kind != "unverified" {
						t.Fatalf("kind=%s err=%v, want a budget failure", v.Kind, err)
					}
				} else if err != nil || len(v.Dict["A"].Array) != 40000 || string(v.Dict["Z"].Bytes) != "en" {
					t.Fatalf("object not read in full: %v", err)
				}
			}
		})
	}
}

func TestSyntaxStoredStreamBytes(t *testing.T) {
	const jpeg = "\xff\xd8\xff\xe0 stored image bytes \xff\xd9"
	image := "/Type /XObject /Subtype /Image /Width 1 /Height 1 "
	objects := []string{
		pdftest.Stream(image+"/Filter /DCTDecode", jpeg),
		pdftest.Stream(image+"/Filter /JPXDecode", jpeg),
		pdftest.Stream(image+"/Filter [/ASCIIHexDecode /DCTDecode]", "FFD8>"),
		pdftest.Stream(image+"/Filter /DCTDecode /SMask 99 0 R", jpeg),
		pdftest.Stream(image+"/Filter /DCTDecode /FFilter null /FDecodeParms null", jpeg+"2"), // the encryption writer merges equal ones
		pdftest.Stream(image+"/Filter /DCTDecode /F (other.jpg)", jpeg),
	}
	want := []string{jpeg, jpeg, "FFD8>", jpeg, jpeg + "2"}
	plain := pdftest.Serialize(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /A 4 0 R /B 5 0 R /C 6 0 R /D 7 0 R /E 8 0 R /F 9 0 R >> >> >>",
	}, objects...))
	for name, encrypt := range map[string]func(context.Context, []byte, string, string) ([]byte, error){
		"plain": func(_ context.Context, data []byte, _, _ string) ([]byte, error) { return data, nil },
		"RC4":   pdftest.EncryptWithRC4Passwords,
		"AES":   pdftest.EncryptWithAESPasswords,
	} {
		t.Run(name, func(t *testing.T) {
			data, err := encrypt(t.Context(), plain, "", "owner")
			if err != nil {
				t.Fatal(err)
			}
			if name != "plain" && bytes.Contains(data, []byte(jpeg)) {
				t.Fatal("fixture is not encrypted")
			}
			doc, err := Read(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			for i := range objects {
				got, known, err := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4 + i}, nil)
				if i >= len(want) {
					if err != nil || known || got != nil {
						t.Fatalf("object %d: bytes=%q known=%v err=%v, want unknown", 4+i, got, known, err)
					}
					continue
				}
				if err != nil || !known || string(got) != want[i] {
					t.Fatalf("object %d: bytes=%q known=%v err=%v", 4+i, got, known, err)
				}
			}
			if got, known, err := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 3}, nil); err != nil || known || got != nil {
				t.Fatal("an object without stream data returned bytes")
			}
			doc.reader.limits.Bytes = int64(len(jpeg)) - 1
			if got, known, _ := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, nil); known || got != nil {
				t.Fatal("stored bytes beyond the byte limit returned")
			}
		})
	}
}

// The last byte of a block changes the last one of the next block, which is the length
// of the padding here. The parser then returns too many bytes or too few.
func TestSyntaxStoredStreamBytesWithDamagedPadding(t *testing.T) {
	jpeg := "\xff\xd8" + strings.Repeat("x", 59) + "\xff\xd9"
	plain := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /A 4 0 R >> >> >>",
		pdftest.Stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /Filter /DCTDecode", jpeg),
	})
	data, err := pdftest.EncryptWithAESPasswords(t.Context(), plain, "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	read := func(steps *ContentSteps) ([]byte, bool) {
		doc, err := Read(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		got, known, err := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, steps)
		if err != nil {
			t.Fatal(err)
		}
		return got, known
	}
	if got, known := read(nil); !known || string(got) != jpeg {
		t.Fatalf("bytes=%q known=%v", got, known)
	}
	// The encrypted bytes are random and can end like a line, so the end is counted.
	_, rest, found := bytes.Cut(data, []byte("/DCTDecode"))
	_, rest, begun := bytes.Cut(rest, []byte("stream\n"))
	const size = 16 + 64 // the first block of AES and the padded JPEG
	if !found || !begun || len(rest) < size || !bytes.HasPrefix(rest[size:], []byte("\nendstream")) {
		t.Fatalf("no stream of %d bytes", size)
	}
	padding := &rest[size-17]
	for change := 1; change < 256; change++ {
		*padding ^= byte(change)
		if got, known := read(nil); known || got != nil {
			t.Errorf("change %d: %d bytes returned", change, len(got))
		}
		*padding ^= byte(change)
	}
}

// Too few steps leave the bytes unknown.
func TestSyntaxStoredStreamBytesCountTheirWork(t *testing.T) {
	const size = 1 << 20
	doc := documentWith(t, pdftest.Stream("/Type /XObject /Subtype /Image /Filter /DCTDecode", strings.Repeat("x", size)))
	steps := ContentSteps{Left: 1 << 30}
	if got, known, err := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, &steps); err != nil || !known || len(got) != size {
		t.Fatalf("%d bytes, known=%v err=%v", len(got), known, err)
	}
	need := 1<<30 - steps.Left
	if need < size/bytesPerStep {
		t.Fatalf("%d steps for %d bytes", need, size)
	}
	for _, left := range []int{0, need - 1} {
		steps := ContentSteps{Left: left}
		if got, known, _ := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, &steps); known || got != nil || steps.Left != 0 {
			t.Errorf("%d of %d steps: known=%v, %d left", left, need, known, steps.Left)
		}
	}
	if _, known, _ := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, &ContentSteps{Left: need}); !known {
		t.Error("enough steps, but no bytes")
	}
}

// Bytes that the source does not prove to be the stored ones are unknown.
func TestSyntaxStoredStreamBytesNeedProof(t *testing.T) {
	const jpeg = "\xff\xd8\xff\xe0 stored image bytes\xff\xd9"
	stream := func(entries string) string {
		return "<< /Type /XObject /Subtype /Image " + entries + " >>\nstream\n" + jpeg + "\nendstream"
	}
	length := fmt.Sprintf(" /Length %d", len(jpeg))
	for name, object := range map[string]string{
		"length too short":         stream("/Filter /DCTDecode /Length 4"),
		"length zero":              stream("/Filter /DCTDecode /Length 0"),
		"length into next object":  stream("/Filter /DCTDecode /Length 50"),
		"length past the file":     stream("/Filter /DCTDecode /Length 99999"),
		"external file":            stream("/Filter /DCTDecode /F (other.jpg)" + length),
		"external file, then null": stream("/Filter /DCTDecode /F (other.jpg) /F null" + length),
		"external file filter":     stream("/Filter /DCTDecode /FFilter /DCTDecode" + length),
		"file filter not proven":   stream("/Filter /DCTDecode /FFilter 5 0 R" + length),
		"second filter":            stream("/Filter /Crypt /Filter /DCTDecode" + length),
		"own crypt filter":         stream("/Filter [/Crypt /DCTDecode]" + length),
	} {
		t.Run(name, func(t *testing.T) {
			doc := documentWith(t, object, "<< /Next (object) >>")
			if got, known, _ := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, nil); known || got != nil {
				t.Fatalf("unproven bytes returned: %q", got)
			}
		})
	}
	// The parser skips decryption for /Type /Metadata here, and it follows the stale
	// reference to that name although object 18 has generation zero.
	for name, tc := range map[string]struct {
		kind  string
		known bool
	}{"direct type": {"/XObject", true}, "stale type": {"18 1 R", false}} {
		t.Run("encrypted, "+name, func(t *testing.T) {
			image := "<< /Type " + tc.kind + " /Subtype /Image /Filter /DCTDecode" + length + " >>\nstream\n" + jpeg + "\nendstream"
			doc, err := Read(t.Context(), cryptMetadataFixture("<< /CFM /V2 /Length 16 >>", "/StmF /TestCF /StrF /Identity", "/Metadata", image))
			if err != nil {
				t.Fatal(err)
			}
			got, known, _ := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 19}, nil)
			if known != tc.known || string(got) == jpeg {
				t.Fatalf("known=%v bytes=%q", known, got)
			}
		})
	}
}

// The end of the stored bytes is proven by the rule of the no-repair proof: only one
// line ending may stand before endstream. Page content accepts more than that.
func TestSyntaxStoredStreamBytesEndLikeTheNoRepairProof(t *testing.T) {
	const payload = "q Q"
	for name, tc := range map[string]struct {
		between string
		exact   bool
	}{
		"nothing":            {"", true},
		"LF":                 {"\n", true},
		"CR":                 {"\r", true},
		"CRLF":               {"\r\n", true},
		"two line endings":   {"\n\n", false},
		"LF CR":              {"\n\r", false},
		"space":              {" ", false},
		"spaces and LF":      {"  \n", false},
		"LF and space":       {"\n ", false},
		"comment":            {"% more data\n", false},
		"comment after a LF": {"\n% more data\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			stream := fmt.Sprintf("<< /Length %d >>\nstream\n%s%sendstream", len(payload), payload, tc.between)
			doc := documentWith(t, stream)
			got, known, err := doc.SyntaxStoredStreamBytes(t.Context(), Ref{Object: 4}, nil)
			if err != nil || known != tc.exact || known && string(got) != payload || !known && got != nil {
				t.Fatalf("bytes=%q known=%v err=%v, want known=%v", got, known, err, tc.exact)
			}
			content, known, err := doc.ContentStreamBytes(t.Context(), Ref{Object: 4})
			if err != nil || !known || string(content) != payload {
				t.Fatalf("page content changed: bytes=%q known=%v err=%v", content, known, err)
			}
			if err := doc.VerifyNoRepair(t.Context()); err != nil || doc.Facts.Recovery.NoRepairReadVerified != tc.exact {
				t.Fatalf("the no-repair proof disagrees: err=%v recovery=%+v", err, doc.Facts.Recovery)
			}
		})
	}
}

// Limits near the largest integer mean no practical bound, not a negative one.
func TestLargestExplicitLimits(t *testing.T) {
	limits := DefaultLimits()
	limits.Nodes = math.MaxInt
	doc, err := ReadWithLimits(t.Context(), pdftest.Serialize(fontObjects("BT /F1 12 Tf (A) Tj ET", simpleFont())), limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("one object", func(t *testing.T) {
		if v, err := doc.SyntaxObject(t.Context(), Ref{Object: 5}); err != nil || v.Kind != "dictionary" {
			t.Fatalf("kind=%s err=%v", v.Kind, err)
		}
	})
	t.Run("font maps", func(t *testing.T) {
		structure, err := doc.StructureSyntaxWithLimits(t.Context(), GraphLimits{Depth: 64, Nodes: 10000, Work: 100000})
		if err != nil {
			t.Fatal(err)
		}
		f, err := doc.ContentSyntaxWithLimits(t.Context(), structure, ContentLimits{Depth: 64, Events: 1000, Work: math.MaxInt, Bytes: limits.Bytes})
		if err != nil || f.Fonts.Resources[0].ToUnicode.State != "parsed" || f.Fonts.Pages[0].MappedCodes != 1 {
			t.Fatalf("map not read: %v", err)
		}
	})
}

// largeCMap maps the first rows two-byte codes to text, 256 codes in each range.
func largeCMap(rows int) string {
	b := strings.Builder{}
	b.WriteString("begincmap 1 begincodespacerange <0000> <ffff> endcodespacerange\n")
	for low := 0; low < rows; low += 256 {
		fmt.Fprintf(&b, "1 beginbfrange <%04x> <%04x> <%02x00> endbfrange\n", low, min(low+256, rows)-1, low>>8&0x3f)
	}
	b.WriteString("endcmap")
	return b.String()
}

func TestFontMapsHaveSeparateBudgets(t *testing.T) {
	read := func(t *testing.T, body string) *FontFacts {
		t.Helper()
		o := fontObjects("BT /F1 12 Tf (A) Tj /F2 12 Tf (B) Tj ET", simpleFont())
		o[6] = pdftest.Stream("", body)
		o[5] = strings.Replace(o[5], " >>", " /ToUnicode 13 0 R >>", 1)
		o = append(o, pdftest.Stream("", cmapBody("1 beginbfchar <42> <0042> endbfchar")))
		return readContent(t, o).Fonts
	}
	for _, rows := range []int{50000, maxCMapMappings} {
		t.Run(fmt.Sprint(rows), func(t *testing.T) {
			f := read(t, largeCMap(rows))
			if !f.Complete || f.Resources[0].ToUnicode.Mappings != rows || f.Pages[0].MappedCodes != 2 {
				t.Fatal(f.Resources[0].ToUnicode, f.Pages, f.Diagnostics)
			}
		})
	}
	t.Run("one row too many", func(t *testing.T) {
		f := read(t, strings.Replace(largeCMap(maxCMapMappings), "endcmap", "1 beginbfchar <41> <0041> endbfchar endcmap", 1))
		large, other := f.Resources[0], f.Resources[1]
		if large.ToUnicode.State != "refused" || !slices.Equal(large.ToUnicode.Diagnostics, []string{"cmap_mapping_limit"}) {
			t.Fatal(large.ToUnicode)
		}
		if other.ToUnicode.State != "parsed" || other.MappedCodes != 1 {
			t.Fatal("the refused map took the text of another font", other, f.Diagnostics)
		}
	})
}

// Many fonts that share one large map must not multiply its cost without end.
func TestFontMapsShareABoundedTotal(t *testing.T) {
	const fonts = 300
	o := fontObjects("BT /F1 12 Tf (A) Tj /X299 12 Tf (B) Tj ET", simpleFont())
	o[6] = pdftest.Stream("", largeCMap(maxCMapMappings))
	resources := strings.Builder{}
	for i := range fonts {
		fmt.Fprintf(&resources, "/X%03d << /Type /Font /Subtype /TrueType /BaseFont /Other /ToUnicode 7 0 R >> ", i)
	}
	o[1] = strings.Replace(o[1], "/F2 6 0 R", "/F2 6 0 R "+resources.String(), 1)
	f := readContent(t, o)
	parsed, stopped := 0, 0
	for _, r := range f.Fonts.Resources {
		switch {
		case r.ToUnicode.State == "parsed":
			parsed++
		case r.ToUnicode.State == "unavailable" && slices.Equal(r.ToUnicode.Diagnostics, []string{"cmap_total_work_limit"}):
			stopped++
		}
	}
	if parsed < 10 || parsed > 20 || parsed+stopped != fonts+1 || f.Fonts.Complete {
		t.Fatalf("%d maps read, %d stopped, complete=%v", parsed, stopped, f.Fonts.Complete)
	}
	if !f.Parsed || f.Fonts.Pages[0].Codes != 2 || f.Fonts.Pages[0].MappedCodes != 1 {
		t.Fatal("text codes lost with the maps", f.Fonts.Pages)
	}
}

// A map stops at the reader's nesting depth, whatever work it has left. Without that
// a small file ends the process, because the parser recurses once for each level.
func TestFontMapsRespectTheDepthLimit(t *testing.T) {
	deflate := func(body string) string {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return pdftest.Stream("/Filter /FlateDecode", b.String()+"\n")
	}
	type0 := "<< /Type /Font /Subtype /Type0 /BaseFont /Owned /Encoding /Identity-H /DescendantFonts [11 0 R] /ToUnicode 7 0 R >>"
	for name, tc := range map[string]struct {
		font, body string
		depth      int
	}{
		"brackets":                {simpleFont(), "begincmap " + strings.Repeat("[", 900000), 0},
		"brackets, two bytes":     {type0, "begincmap " + strings.Repeat("[", 900000), 0},
		"definition":              {type0, "begincmap /K " + strings.Repeat("[", 900000), 0},
		"dictionaries":            {simpleFont(), "begincmap " + strings.Repeat("<</K", 200000), 0},
		"lower limit of a caller": {simpleFont(), "begincmap /K " + strings.Repeat("[", 100) + strings.Repeat("]", 100) + " def endcmap", 8},
	} {
		t.Run(name, func(t *testing.T) {
			o := fontObjects("BT /F1 12 Tf (A) Tj /F2 12 Tf (B) Tj ET", tc.font)
			o[6] = deflate(tc.body)
			o[5] = strings.Replace(o[5], " >>", " /ToUnicode 13 0 R >>", 1)
			o = append(o, pdftest.Stream("", cmapBody("1 beginbfchar <42> <0042> endbfchar")))
			doc, err := Read(t.Context(), pdftest.Serialize(o))
			if err != nil {
				t.Fatal(err)
			}
			limits := ContentLimits{Depth: 64, Events: 1000, Work: 100000, Bytes: 64 << 20}
			if tc.depth > 0 {
				limits.Depth = tc.depth
			}
			f, err := doc.ContentSyntaxWithLimits(t.Context(), nil, limits)
			if err != nil {
				t.Fatal(err)
			}
			deep, other := f.Fonts.Resources[0], f.Fonts.Resources[1]
			if deep.ToUnicode.State != "refused" || !slices.Equal(deep.ToUnicode.Diagnostics, []string{"cmap_depth_limit"}) {
				t.Fatal(deep.ToUnicode)
			}
			if other.ToUnicode.State != "parsed" || other.MappedCodes != 1 {
				t.Fatal("the deep map took the text of another font", other)
			}
			if m, known, err := doc.UnicodeMap(t.Context(), Ref{Object: 7}, &ContentSteps{Left: 1 << 24}); err != nil || !known || m.Complete || m.Lookup(CharCode{65, 1}) == CodeMapped {
				t.Fatal("a refused map answered", m, known, err)
			}
		})
	}
}

func TestContentScannerRespectsTheDepthLimit(t *testing.T) {
	depth := DefaultLimits().Depth
	for _, open := range []string{"[", "<</K", "("} {
		if _, _, _, err := NewContentScanner([]byte(strings.Repeat(open, 90000)), nil).Next(); !errors.Is(err, ErrContentBudget) {
			t.Fatalf("%s: err = %v, want the budget error", open, err)
		}
	}
	nested := strings.Repeat("[", depth) + strings.Repeat("]", depth) + " TJ"
	if op, operands, ok, err := NewContentScanner([]byte(nested), nil).Next(); err != nil || !ok || op != "TJ" || len(operands) != 1 {
		t.Fatalf("operand within the limit refused: %v", err)
	}
}
