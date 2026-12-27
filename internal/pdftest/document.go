package pdftest

import (
	"fmt"
	"slices"
	"strings"
)

// Page is a page of Document. The entries, such as Annots, are those of its
// dictionary, and the resources those of its Resources. With more content, Contents is
// an array of streams.
type Page struct {
	Entries, Resources, Content string
	MoreContent                 []string
}

// Element is a structure element of Document with its descendants. The entries, such
// as Alt, are written as they are. Without the last three fields it has no K, so that
// the entries can have one.
type Element struct {
	Role, Entries string
	Page          int   // the index of the page with its content
	Content       []int // marked content identifiers on that page
	Annotations   []int // object numbers, see Document
	Kids          []Element
}

// FirstDocumentObject is the number of the first of the other objects of Document.
const FirstDocumentObject = 8

// Document builds a tagged document that has what a complete document needs: a
// language, a title in the metadata, an outline, a tab order, and a parent tree for the
// pages, which are 300 by 400. The other objects have the numbers from
// FirstDocumentObject on. An annotation of an element needs a StructParent: the first one
// in the tree the number of pages, the next one that number plus one, and so on.
func Document(pages []Page, tags []Element, others ...string) []byte {
	return SerializeWithInfo(DocumentObjects(pages, tags, others...), 5)
}

// DocumentObjects returns the objects of Document. The document information is object 5.
func DocumentObjects(pages []Page, tags []Element, others ...string) []string {
	firstPage := FirstDocumentObject + len(others)
	pageNumber := func(i int) int { return firstPage + 2*i }
	tree := &structureTree{pageNumber: pageNumber, first: pageNumber(len(pages)), marked: make([][]int, len(pages))}
	root := tree.add(3, tags)

	var pageObjects, moreContent []string
	var kids, parents strings.Builder
	for i, p := range pages {
		contents := fmt.Sprintf("%d 0 R", pageNumber(i)+1)
		for _, content := range p.MoreContent {
			contents += fmt.Sprintf(" %d 0 R", tree.first+len(tree.objects)+len(moreContent))
			moreContent = append(moreContent, Stream("", content))
		}
		if len(p.MoreContent) > 0 {
			contents = "[" + contents + "]"
		}
		fmt.Fprintf(&kids, "%d 0 R ", pageNumber(i))
		pageObjects = append(pageObjects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Tabs /S /StructParents %d /Contents %s /Resources << %s >> %s >>", i, contents, p.Resources, p.Entries),
			Stream("", p.Content))
		fmt.Fprintf(&parents, "%d [", i)
		for _, owner := range tree.marked[i] {
			if owner == 0 {
				parents.WriteString("null ")
			} else {
				fmt.Fprintf(&parents, "%d 0 R ", owner)
			}
		}
		parents.WriteString("] ")
	}
	for i, owner := range tree.referring {
		fmt.Fprintf(&parents, "%d %d 0 R ", len(pages)+i, owner)
	}
	return slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 3 0 R /MarkInfo << /Marked true >> /Lang (en-US) /Metadata 4 0 R /Outlines 6 0 R /ViewerPreferences << /DisplayDocTitle true >> >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 300 400] >>", kids.String(), len(pages)),
		fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree << /Nums [%s] >> /ParentTreeNextKey %d >>", root, parents.String(), len(pages)+len(tree.referring)),
		Stream("/Type /Metadata /Subtype /XML", CatalogXMP),
		"<< /Title (Original test document) >>",
		"<< /Type /Outlines /First 7 0 R /Last 7 0 R /Count 1 >>",
		fmt.Sprintf("<< /Title (Start) /Parent 6 0 R /Dest [%d 0 R /Fit] >>", pageNumber(0)),
	}, others, pageObjects, tree.objects, moreContent)
}

// structureTree writes elements as objects numbered from first.
type structureTree struct {
	pageNumber func(int) int
	first      int
	objects    []string
	marked     [][]int // for each page, the element of each marked content identifier
	referring  []int   // the element of each annotation
}

// add writes the elements below the parent and returns the references to them.
func (t *structureTree) add(parent int, elements []Element) string {
	var references strings.Builder
	for _, e := range elements {
		number := t.first + len(t.objects)
		t.objects = append(t.objects, "") // keeps the number, for the descendants come first
		fmt.Fprintf(&references, "%d 0 R ", number)
		var kids strings.Builder
		for _, id := range e.Content {
			fmt.Fprintf(&kids, "%d ", id)
			for len(t.marked[e.Page]) <= id {
				t.marked[e.Page] = append(t.marked[e.Page], 0)
			}
			t.marked[e.Page][id] = number
		}
		for _, annotation := range e.Annotations {
			fmt.Fprintf(&kids, "<< /Type /OBJR /Obj %d 0 R >> ", annotation)
			t.referring = append(t.referring, number)
		}
		kids.WriteString(t.add(number, e.Kids))
		k := ""
		if kids.Len() > 0 {
			k = " /K [" + kids.String() + "]"
		}
		t.objects[number-t.first] = fmt.Sprintf("<< /Type /StructElem /S /%s /P %d 0 R /Pg %d 0 R %s%s >>", e.Role, parent, t.pageNumber(e.Page), e.Entries, k)
	}
	return references.String()
}

// ASCIIToUnicode is a CMap for the codes of one byte from 32 to 126.
const ASCIIToUnicode = "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
	"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
	"1 begincodespacerange\n<00> <FF>\nendcodespacerange\n1 beginbfrange\n<20> <7E> <0020>\nendbfrange\n" +
	"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"

// minimalSFNTBytes is a minimal syntactically valid TrueType/OpenType program
// containing head, hhea, hmtx, and maxp tables.
var minimalSFNTBytes = func() string {
	// Header (12) + 4 table records (64) = 76 bytes.
	// head: 76..129 (54 bytes, padded to 132)
	// hhea: 132..167 (36 bytes)
	// hmtx: 168..171 (4 bytes)
	// maxp: 172..177 (6 bytes)
	b := make([]byte, 178)
	// Version 1.0 (0x00010000), numTables = 4.
	b[1], b[5] = 1, 4
	putRecord := func(idx int, tag string, off, length uint32) {
		base := 12 + idx*16
		copy(b[base:base+4], tag)
		b[base+8], b[base+9], b[base+10], b[base+11] = byte(off>>24), byte(off>>16), byte(off>>8), byte(off)
		b[base+12], b[base+13], b[base+14], b[base+15] = byte(length>>24), byte(length>>16), byte(length>>8), byte(length)
	}
	putRecord(0, "head", 76, 54)
	putRecord(1, "hhea", 132, 36)
	putRecord(2, "hmtx", 168, 4)
	putRecord(3, "maxp", 172, 6)
	// head: unitsPerEm = 1000 (0x03E8) at head+18.
	b[76+18], b[76+19] = 0x03, 0xE8
	// hhea: numberOfHMetrics = 1 at hhea+34.
	b[132+35] = 1
	// hmtx: advanceWidth = 500 (0x01F4) at hmtx+0.
	b[168], b[169] = 0x01, 0xF4
	// maxp: version 1.0, numGlyphs = 1 at maxp+4.
	b[172+1], b[172+5] = 1, 1
	return string(b)
}()

// minimalCFFBytes is a minimal syntactically valid CFF v1.0 program with one
// font and one endchar charstring.
var minimalCFFBytes = string([]byte{
	1, 0, 4, 2, // header: major=1, minor=0, hdrSize=4, offSize=2
	0, 1, 1, 1, 5, 'T', 'e', 's', 't', // Name INDEX: "Test" (bytes 4..12)
	0, 1, 1, 1, 3, 139 + 24, 17, // Top DICT INDEX: offset 24 -> CharStrings (bytes 13..19)
	0, 0, // String INDEX (bytes 20..21)
	0, 0, // Global Subr INDEX (bytes 22..23)
	// Offset 24: CharStrings INDEX with 1 item: endchar (14)
	0, 1, 1, 1, 2, 14,
})

// minimalType1Bytes is a minimal syntactically valid Type 1 program with an
// eexec-encrypted Private dictionary containing one .notdef charstring.
var minimalType1Bytes = func() string {
	const header = "%!PS-AdobeFont-1.0: Test\n/FontMatrix [0.001 0 0 0.001 0 0] def\ncurrentfile eexec\n"
	plain := []byte{0, 0, 0, 0}
	plain = append(plain, "/lenIV -1 def\n/CharStrings 1 dict dup begin\n/.notdef 1 RD \x0e ND\nend\n"...)
	var out strings.Builder
	out.WriteString(header)
	var r uint16 = 55665
	for _, p := range plain {
		c := p ^ byte(r>>8)
		r = (uint16(c)+r)*52845 + 22719
		fmt.Fprintf(&out, "%02x", c)
	}
	out.WriteByte('\n')
	return out.String()
}()

// FontProgram returns a minimal valid SFNT (TrueType) font program stream.
func FontProgram() string {
	return Stream(fmt.Sprintf("/Length1 %d", len(minimalSFNTBytes)), minimalSFNTBytes)
}

// OpenTypeProgram returns a minimal valid FontFile3 OpenType font program stream.
func OpenTypeProgram() string {
	return Stream("/Subtype /OpenType", minimalSFNTBytes)
}

// CFFProgram returns a minimal valid FontFile3 CFF font program stream with the
// given Subtype (Type1C or CIDFontType0C).
func CFFProgram(subtype string) string {
	return Stream("/Subtype /"+subtype, minimalCFFBytes)
}

// Type1Program returns a minimal valid Type 1 FontFile stream.
func Type1Program() string {
	return Stream("", minimalType1Bytes)
}

// EmbeddedFont is a TrueType font for the codes from 32 to 126, all half as wide as the
// text is high. Its descriptor has the flags, and the program is another object. The
// entries, such as Encoding, follow.
func EmbeddedFont(flags, program int, entries string) string {
	return fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /Quay /FirstChar 32 /LastChar 126 /Widths [%s] "+
		"/FontDescriptor << /Type /FontDescriptor /FontName /Quay /Flags %d /FontBBox [0 -200 900 800] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 %d 0 R >> %s >>",
		strings.TrimSpace(strings.Repeat("500 ", 95)), flags, program, entries)
}

// EmbeddedCIDFont is a composite font for a character collection of Adobe, with a
// program as in EmbeddedFont. The entries, such as Encoding, are those of the Type 0 font.
func EmbeddedCIDFont(ordering string, supplement, program int, entries string) string {
	return fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /Quay /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Quay /CIDToGIDMap /Identity /DW 500 /W [80 [550 600] 865 880 900] "+
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (%s) /Supplement %d >> "+
		"/FontDescriptor << /Type /FontDescriptor /FontName /Quay /Flags 4 /FontBBox [0 -200 900 800] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 %d 0 R >> >>] %s >>",
		ordering, supplement, program, entries)
}

// KoreanText is a Document with a paragraph in an embedded composite font. The name is
// its CMap. Three strings are painted, the second one invisible.
func KoreanText(cmap string) []byte {
	return Document(
		[]Page{{Resources: "/Font << /F 8 0 R >>", Content: "/P << /MCID 0 >> BDC BT /F 12 Tf 20 300 Td <B0A1B0A2> Tj 3 Tr <B0A3> Tj 0 Tr <B0A4B0A5> Tj ET EMC\n"}},
		[]Element{{Role: "Document", Kids: []Element{{Role: "P", Content: []int{0}}}}},
		EmbeddedCIDFont("Korea1", 1, 9, "/Encoding /"+cmap), FontProgram())
}
