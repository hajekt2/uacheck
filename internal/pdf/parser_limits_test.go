package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// Resource limits of the object loader. pdfcpu's relaxed
// object loader used to discard these objects and return a successful context.
// uacheck must reject a failed object read even when the walker never visits
// that object, not turn it into a generic unsupported kid in a partial document.
func TestParserResourceLimits(t *testing.T) {
	for _, depth := range []int{65, 2000} {
		t.Run(fmt.Sprintf("depth-%d", depth), func(t *testing.T) {
			objects := pdftest.FormObjects(false)
			objects[5] = "<< /Type /StructElem /S /Document /P 5 0 R /K " + strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth) + " >>"
			assertParserLimitRejected(t, objects)
		})
	}
	for _, unused := range []bool{false, true} {
		name := "reachable object"
		if unused {
			name = "unreachable object"
		}
		t.Run(name, func(t *testing.T) {
			objects := pdftest.FormObjects(false)
			oversized := "<< /Type /StructElem /S /Custom /P 6 0 R /Pg 3 0 R /Alt (" + strings.Repeat("a", (4<<20)+100) + ") /K 0 >>"
			if unused {
				objects = append(objects, oversized)
			} else {
				objects[10] = oversized
			}
			assertParserLimitRejected(t, objects)
		})
	}
}

func assertParserLimitRejected(t *testing.T, objects []string) {
	t.Helper()
	data := pdftest.Serialize(objects)
	if int64(len(data)) >= DefaultLimits().Bytes {
		t.Fatal("fixture must be below the input byte limit")
	}
	doc, err := Read(context.Background(), data)
	if err == nil || doc != nil {
		t.Fatal("parser resource-limit failure returned a successful partial model")
	}
	// Retain the parser's cause rather than failing for an unrelated catalog field.
	if !strings.Contains(err.Error(), "limit") && !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("unexpected rejection: %v", err)
	}
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("expected ErrLimit, got %v", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "corrupt") {
		t.Fatalf("limit error must not call valid file corrupt: %v", err)
	}
	t.Logf("rejected failed object read: %v", err)
}

// Exceeding the object/xref limit must return ErrLimit and never call a valid
// large file "corrupt xref subsection".
func TestObjectLimitReportsErrLimitNotCorrupt(t *testing.T) {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	}
	for range 60 {
		objects = append(objects, "<< /A 1 >>")
	}
	data := pdftest.Serialize(objects)
	limits := DefaultLimits()
	limits.Objects = 50
	doc, err := ReadWithLimits(t.Context(), data, limits)
	if err == nil || doc != nil {
		t.Fatalf("expected limit error, got doc=%v err=%v", doc, err)
	}
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("expected ErrLimit, got %v", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "corrupt") {
		t.Fatalf("object limit error called valid file corrupt: %v", err)
	}
}

// DefaultLimits must read valid documents with more than 100,000 objects
// (e.g. 110,000+ objects) cleanly while keeping the default object limit at
// 300,000 so worker memory stays bounded.
func TestDefaultLimitsReadOver100kObjects(t *testing.T) {
	if got := DefaultLimits().Objects; got != 300000 {
		t.Fatalf("DefaultLimits().Objects = %d, want 300000", got)
	}
	const extra = 105_000
	objects := make([]string, 0, 3+extra)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	)
	for range extra {
		objects = append(objects, "null")
	}
	data := pdftest.Serialize(objects)
	doc, err := Read(t.Context(), data)
	if err != nil {
		t.Fatalf("Read failed on %d-object PDF: %v", len(objects), err)
	}
	if len(doc.Pages) != 1 || len(doc.Objects) < extra {
		t.Fatalf("pages=%d objects=%d", len(doc.Pages), len(doc.Objects))
	}
}

// Attacker-controlled bytes echoed by parser syntax errors (such as a missing
// trailer line containing "limit exceeded") must NOT spoof ErrLimit.
func TestObjectLimitSpoofedTrailerNotErrLimit(t *testing.T) {
	data := pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /A 1 >>",
		"<< /B 2 >>",
		"<< /C 3 >>",
	})
	spoofed := bytes.Replace(data, []byte("trailer"), []byte("oops limit exceeded here"), 1)
	if bytes.Equal(data, spoofed) {
		t.Fatal("failed to replace trailer")
	}
	doc, err := Read(t.Context(), spoofed)
	if err == nil || doc != nil {
		t.Fatalf("expected parse error, got doc=%v err=%v", doc, err)
	}
	if errors.Is(err, ErrLimit) {
		t.Fatalf("spoofed trailer text must not be classified as ErrLimit: %v", err)
	}
}

// A valid PDF using a cross-reference stream and object stream whose object
// count exceeds Limits.Objects must report ErrLimit, not fall through to a
// missing-root damaged error.
func TestXRefStreamObjectLimitReportsErrLimit(t *testing.T) {
	// Build a minimal PDF 1.5 with Catalog/Pages/Page inside object stream 4
	// and a cross-reference stream (object 5) declaring /Size 60.
	const nObjs = 59
	var prolog, body strings.Builder
	entries := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
	}
	for i := 6; i <= nObjs; i++ {
		entries = append(entries, "null")
	}
	objNums := []int{1, 2, 3}
	for i := 6; i <= nObjs; i++ {
		objNums = append(objNums, i)
	}
	for idx, s := range entries {
		fmt.Fprintf(&prolog, "%d %d ", objNums[idx], body.Len())
		body.WriteString(s)
		body.WriteByte('\n')
	}
	objStmData := prolog.String() + body.String()

	var pdfBuf bytes.Buffer
	pdfBuf.WriteString("%PDF-1.5\n")
	objStmOff := pdfBuf.Len()
	fmt.Fprintf(&pdfBuf, "4 0 obj\n<< /Type /ObjStm /N %d /First %d /Length %d >>\nstream\n%sendstream\nendobj\n",
		len(entries), prolog.Len(), len(objStmData), objStmData)

	// XRef stream entries: W [1 4 2] (7 bytes each), objects 0..59 (Size = 60).
	xrefOff := pdfBuf.Len()
	var xdata bytes.Buffer
	putEntry := func(typ byte, f2 uint32, f3 uint16) {
		xdata.Write([]byte{
			typ,
			byte(f2 >> 24), byte(f2 >> 16), byte(f2 >> 8), byte(f2),
			byte(f3 >> 8), byte(f3),
		})
	}
	putEntry(0, 0, 65535) // 0: free
	for i := 1; i <= nObjs; i++ {
		switch i {
		case 1, 2, 3:
			putEntry(2, 4, uint16(i-1))
		case 4:
			putEntry(1, uint32(objStmOff), 0)
		case 5:
			putEntry(1, uint32(xrefOff), 0)
		default:
			putEntry(2, 4, uint16(3+(i-6)))
		}
	}
	fmt.Fprintf(&pdfBuf, "5 0 obj\n<< /Type /XRef /Size %d /Root 1 0 R /W [1 4 2] /Length %d >>\nstream\n",
		nObjs+1, xdata.Len())
	pdfBuf.Write(xdata.Bytes())
	fmt.Fprintf(&pdfBuf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefOff)
	data := pdfBuf.Bytes()

	// Confirm the PDF reads cleanly when Limits.Objects permits 60 objects.
	okLimits := DefaultLimits()
	okLimits.Objects = 100
	if doc, err := ReadWithLimits(t.Context(), data, okLimits); err != nil || len(doc.Pages) != 1 {
		t.Fatalf("valid xref-stream PDF failed within limit: doc=%v err=%v", doc, err)
	}

	// Lower Limits.Objects below /Size: must fail with ErrLimit, not missing root.
	tight := DefaultLimits()
	tight.Objects = 50
	doc, err := ReadWithLimits(t.Context(), data, tight)
	if err == nil || doc != nil {
		t.Fatalf("expected ErrLimit for over-limit xref stream, got doc=%v err=%v", doc, err)
	}
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("expected ErrLimit for over-limit xref stream, got %v", err)
	}
}

// Multi-revision incremental xref-stream PDFs whose per-stream entries stay
// within Limits.Objects (even when summed across revisions they exceed it)
// must be accepted cleanly rather than refused as ErrLimit.
func TestXRefStreamMultiRevisionWithinPerSectionLimit(t *testing.T) {
	// Revision 1: 35 objects (0..34, Size=35), Catalog/Pages/Page + 30 nulls + XRef 34.
	// Revision 2: incremental full XRef stream 35 (0..35, Size=36, /Prev rev1).
	// Sum of entries across both revisions is 35+36 = 71 > limit 50, while each
	// individual xref stream section has <= 36 <= 50 entries.
	var pdfBuf bytes.Buffer
	pdfBuf.WriteString("%PDF-1.5\n")
	offs := make([]int, 36)
	writeObj := func(num int, body string) {
		offs[num] = pdfBuf.Len()
		fmt.Fprintf(&pdfBuf, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Count 1 /Kids [3 0 R] >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>")
	for i := 4; i <= 33; i++ {
		writeObj(i, "null")
	}
	putEntry := func(b *bytes.Buffer, typ byte, f2 uint32, f3 uint16) {
		b.Write([]byte{
			typ,
			byte(f2 >> 24), byte(f2 >> 16), byte(f2 >> 8), byte(f2),
			byte(f3 >> 8), byte(f3),
		})
	}

	// Revision 1 xref stream (object 34, Size 35).
	xref1Off := pdfBuf.Len()
	offs[34] = xref1Off
	var x1 bytes.Buffer
	putEntry(&x1, 0, 0, 65535)
	for i := 1; i <= 34; i++ {
		putEntry(&x1, 1, uint32(offs[i]), 0)
	}
	fmt.Fprintf(&pdfBuf, "34 0 obj\n<< /Type /XRef /Size 35 /Root 1 0 R /W [1 4 2] /Length %d >>\nstream\n", x1.Len())
	pdfBuf.Write(x1.Bytes())
	fmt.Fprintf(&pdfBuf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xref1Off)

	// Revision 2 xref stream (object 35, Size 36, /Prev xref1Off).
	xref2Off := pdfBuf.Len()
	offs[35] = xref2Off
	var x2 bytes.Buffer
	putEntry(&x2, 0, 0, 65535)
	for i := 1; i <= 35; i++ {
		putEntry(&x2, 1, uint32(offs[i]), 0)
	}
	fmt.Fprintf(&pdfBuf, "35 0 obj\n<< /Type /XRef /Size 36 /Prev %d /Root 1 0 R /W [1 4 2] /Length %d >>\nstream\n", xref1Off, x2.Len())
	pdfBuf.Write(x2.Bytes())
	fmt.Fprintf(&pdfBuf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xref2Off)

	limits := DefaultLimits()
	limits.Objects = 50
	doc, err := ReadWithLimits(t.Context(), pdfBuf.Bytes(), limits)
	if err != nil {
		t.Fatalf("multi-revision xref-stream PDF refused: %v", err)
	}
	if len(doc.Pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(doc.Pages))
	}
}
