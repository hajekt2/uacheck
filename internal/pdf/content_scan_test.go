package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"strings"
	"testing"
)

type scannedOperation struct {
	op       string
	operands []string
}

func scanAll(t *testing.T, data string, budget *int) ([]scannedOperation, error) {
	t.Helper()
	s := NewContentScanner([]byte(data), budget)
	var out []scannedOperation
	for {
		op, operands, ok, err := s.Next()
		if err != nil {
			return out, err
		}
		if !ok {
			return out, nil
		}
		kinds := make([]string, len(operands))
		for i, v := range operands {
			kinds[i] = v.Kind
		}
		out = append(out, scannedOperation{op: op, operands: kinds})
	}
}

func TestContentScannerSplitsOperatorsAndOperands(t *testing.T) {
	got, err := scanAll(t, "q /P <</MCID 3>> BDC (a) Tj [ (b) 1 ] TJ 1 0 0 1.5 -2 .5 cm true null EMC\n% note\nQ", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []scannedOperation{
		{"q", nil},
		{"BDC", []string{"name", "dictionary"}},
		{"Tj", []string{"string"}},
		{"TJ", []string{"array"}},
		{"cm", []string{"integer", "integer", "integer", "real", "integer", "real"}},
		{"EMC", []string{"boolean", "null"}},
		{"Q", nil},
	}
	if len(got) != len(want) {
		t.Fatalf("operations = %+v", got)
	}
	for i := range want {
		if got[i].op != want[i].op || len(got[i].operands) != len(want[i].operands) {
			t.Fatalf("operation %d = %+v, want %+v", i, got[i], want[i])
		}
		for j := range want[i].operands {
			if got[i].operands[j] != want[i].operands[j] {
				t.Fatalf("operation %d operand %d = %s", i, j, got[i].operands[j])
			}
		}
	}
}

func TestContentScannerKeepsUnknownOperatorSpelling(t *testing.T) {
	got, err := scanAll(t, "1 2 XX T* b* '", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].op != "XX" || got[1].op != "T*" || got[2].op != "b*" || got[3].op != "'" {
		t.Fatalf("operations = %+v", got)
	}
}

func TestContentScannerRefusesDamagedContent(t *testing.T) {
	for name, data := range map[string]string{
		"trailing operands": "1 2",
		"truncated string":  "(abc Tj",
		"truncated array":   "[1 2 TJ",
		"stray delimiter":   "1 ] Tj",
		"invalid keyword":   "1 +x cm",
		"duplicate key":     "/P <</A 1 /A 2>> BDC",
	} {
		if _, err := scanAll(t, data, nil); err == nil {
			t.Fatalf("%s: damaged content scanned without an error", name)
		}
	}
}

func TestContentScannerStopsAtItsBudget(t *testing.T) {
	budget := 3
	_, err := scanAll(t, "q q q q q q q q", &budget)
	if !errors.Is(err, ErrContentBudget) {
		t.Fatalf("err = %v, want the budget error", err)
	}
	budget = 1000
	if _, err := scanAll(t, "q q q", &budget); err != nil || budget >= 1000 {
		t.Fatalf("a sufficient budget must be spent, not refused: %d %v", budget, err)
	}
}

// TestContentScannerInlineImageData checks how a caller reads an inline image:
// the scanner stops at the ID operator, InlineImageData reads the data extent
// with the content observer's rules, and the scan then returns the end operator.
func TestContentScannerInlineImageData(t *testing.T) {
	s := NewContentScanner([]byte("BI /W 1 /H 1 /BPC 8 /CS /G ID \x00 EI\nq\n"), nil)
	if op, _, ok, err := s.Next(); err != nil || !ok || op != "BI" {
		t.Fatalf("BI = %q ok=%v err=%v", op, ok, err)
	}
	op, operands, ok, err := s.Next()
	if err != nil || !ok || op != "ID" || len(operands) != 8 {
		t.Fatalf("ID = %q %d ok=%v err=%v", op, len(operands), ok, err)
	}
	dict := map[string]SyntaxValue{}
	for i := 0; i+1 < len(operands); i += 2 {
		dict[operands[i].Name] = operands[i+1]
	}
	data, err := s.InlineImageData(dict)
	if err != nil || string(data) != "\x00" {
		t.Fatalf("data = %q err=%v", data, err)
	}
	if op, _, ok, err := s.Next(); err != nil || !ok || op != "EI" {
		t.Fatalf("EI = %q ok=%v err=%v", op, ok, err)
	}
	if op, _, ok, err := s.Next(); err != nil || !ok || op != "q" {
		t.Fatalf("q = %q ok=%v err=%v", op, ok, err)
	}
	if _, _, ok, err := s.Next(); err != nil || ok {
		t.Fatalf("end: ok=%v err=%v", ok, err)
	}

	// The geometry has no BitsPerComponent and no filter fixes the extent, so
	// the data cannot be delimited.
	s = NewContentScanner([]byte("BI /W 1 /H 1 ID \x00 EI\n"), nil)
	if _, _, _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
	op, operands, _, err = s.Next()
	if err != nil || op != "ID" {
		t.Fatalf("ID = %q err=%v", op, err)
	}
	dict = map[string]SyntaxValue{}
	for i := 0; i+1 < len(operands); i += 2 {
		dict[operands[i].Name] = operands[i+1]
	}
	if _, err := s.InlineImageData(dict); err == nil {
		t.Fatal("an unread geometry must not be claimed")
	}

	// The data must end at the EI operator.
	s = NewContentScanner([]byte("BI /W 1 /H 1 /BPC 8 /CS /G ID \x00 XX\n"), nil)
	if _, _, _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
	op, operands, _, err = s.Next()
	if err != nil || op != "ID" {
		t.Fatalf("ID = %q err=%v", op, err)
	}
	dict = map[string]SyntaxValue{}
	for i := 0; i+1 < len(operands); i += 2 {
		dict[operands[i].Name] = operands[i+1]
	}
	if _, err := s.InlineImageData(dict); err == nil {
		t.Fatal("data not followed by EI must not be claimed")
	}
}

// flatePayload returns a Flate stream that decodes to size bytes.
func flatePayload(t *testing.T, size int) string {
	t.Helper()
	var zipped bytes.Buffer
	z := zlib.NewWriter(&zipped)
	if _, err := z.Write([]byte(strings.Repeat("a", size))); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return zipped.String()
}

// TestContentScannerInlineImageDecodeBudget pins the shared decoded allowance:
// a Flate image charges the bytes it decoded, so the images of one holder do not
// each start from the full byte limit.
func TestContentScannerInlineImageDecodeBudget(t *testing.T) {
	zipped := flatePayload(t, 4096)
	s := NewContentScanner([]byte("BI /W 1 /H 1 /BPC 8 /CS /G /F /Fl ID "+zipped+" EI\n"), nil)
	if _, _, _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
	op, operands, _, err := s.Next()
	if err != nil || op != "ID" {
		t.Fatalf("ID = %q err=%v", op, err)
	}
	dict := map[string]SyntaxValue{}
	for i := 0; i+1 < len(operands); i += 2 {
		dict[operands[i].Name] = operands[i+1]
	}
	if _, err := s.InlineImageData(dict); err != nil {
		t.Fatal(err)
	}
	if want := DefaultLimits().Bytes - 4096; s.decoded != want {
		t.Fatalf("decoded allowance = %d, want %d", s.decoded, want)
	}
}

// TestContentScannerInlineImageDecodeBudgetTwoImages pins the second half of the
// shared allowance: one holder's images share one decoded-byte bound, so the
// second image does not start from a fresh one. The scanner's allowance is set
// to exactly one image's decoded bytes, so the first image is claimed and the
// second is not.
func TestContentScannerInlineImageDecodeBudgetTwoImages(t *testing.T) {
	payload := flatePayload(t, 4096)
	image := "BI /W 1 /H 1 /BPC 8 /CS /G /F /Fl ID " + payload + " EI\n"
	s := NewContentScanner([]byte(image+image), nil)
	s.decoded = 4096
	for i := 0; i < 2; i++ {
		if op, _, ok, err := s.Next(); err != nil || !ok || op != "BI" {
			t.Fatalf("image %d: BI = %q ok=%v err=%v", i+1, op, ok, err)
		}
		op, operands, _, err := s.Next()
		if err != nil || op != "ID" {
			t.Fatalf("image %d: ID = %q err=%v", i+1, op, err)
		}
		dict := map[string]SyntaxValue{}
		for j := 0; j+1 < len(operands); j += 2 {
			dict[operands[j].Name] = operands[j+1]
		}
		data, err := s.InlineImageData(dict)
		switch i {
		case 0:
			if err != nil || len(data) != len(payload) {
				t.Fatalf("first image: %d bytes, err=%v", len(data), err)
			}
			if s.decoded != 0 {
				t.Fatalf("decoded allowance after the first image = %d, want 0", s.decoded)
			}
		case 1:
			if err == nil || err.Error() != "inline_decode_limit" {
				t.Fatalf("second image spent the allowance again: err=%v", err)
			}
			// A failed claim leaves the scan on the ID operator.
			return
		}
		if op, _, ok, err := s.Next(); err != nil || !ok || op != "EI" {
			t.Fatalf("image %d: EI = %q ok=%v err=%v", i+1, op, ok, err)
		}
	}
}

func TestContentScannerCountsNestedValues(t *testing.T) {
	budget := 100
	s := NewContentScanner([]byte("[1 [2 3]] 0 d n"), &budget)
	for _, want := range []int{6, 0} { // two arrays and four numbers
		if _, _, ok, err := s.Next(); !ok || err != nil || s.Values() != want {
			t.Errorf("got %d values, want %d, err %v", s.Values(), want, err)
		}
	}
}

func TestContentScannerSharedDecodeBudgetAcrossScanners(t *testing.T) {
	payload := flatePayload(t, 4096)
	image := "BI /W 1 /H 1 /BPC 8 /CS /G /F /Fl ID " + payload + " EI\n"
	remaining := int64(4096)

	for i := 0; i < 2; i++ {
		s := NewContentScanner([]byte(image), nil)
		s.SetDecodeBudget(&remaining)
		if op, _, ok, err := s.Next(); err != nil || !ok || op != "BI" {
			t.Fatalf("scan %d: BI = %q ok=%v err=%v", i+1, op, ok, err)
		}
		op, operands, _, err := s.Next()
		if err != nil || op != "ID" {
			t.Fatalf("scan %d: ID = %q err=%v", i+1, op, err)
		}
		dict := map[string]SyntaxValue{}
		for j := 0; j+1 < len(operands); j += 2 {
			dict[operands[j].Name] = operands[j+1]
		}
		_, err = s.InlineImageData(dict)
		if i == 0 {
			if err != nil || remaining != 0 {
				t.Fatalf("first scan: err=%v remaining=%d, want nil and 0", err, remaining)
			}
		} else {
			if err == nil || !errors.Is(err, ErrContentBudget) || err.Error() != "inline_decode_limit" {
				t.Fatalf("second scan: err=%v, want inline_decode_limit matching ErrContentBudget", err)
			}
		}
	}
}

func TestContentScannerSkipInlineImageData(t *testing.T) {
	raw := strings.Repeat("\x00", 16)
	s := NewContentScanner([]byte("BI /W 4 /H 4 /BPC 8 /CS /G ID "+raw+" EI\nq\n"), nil)
	if op, _, ok, err := s.Next(); err != nil || !ok || op != "BI" {
		t.Fatalf("BI = %q ok=%v err=%v", op, ok, err)
	}
	op, operands, _, err := s.Next()
	if err != nil || op != "ID" {
		t.Fatalf("ID = %q err=%v", op, err)
	}
	dict := map[string]SyntaxValue{}
	for j := 0; j+1 < len(operands); j += 2 {
		dict[operands[j].Name] = operands[j+1]
	}
	n, err := s.SkipInlineImageData(dict)
	if err != nil || n != 16 {
		t.Fatalf("SkipInlineImageData = (%d, %v), want (16, nil)", n, err)
	}
	if op, _, ok, err := s.Next(); err != nil || !ok || op != "EI" {
		t.Fatalf("EI = %q ok=%v err=%v", op, ok, err)
	}
	if op, _, ok, err := s.Next(); err != nil || !ok || op != "q" {
		t.Fatalf("q = %q ok=%v err=%v", op, ok, err)
	}
}
