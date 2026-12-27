package pdf

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// fontSteps reads the fonts of the only page twice and returns the steps of the second read.
// One step less must stop it.
func fontSteps(t *testing.T, content, glyph string) int {
	t.Helper()
	names := strings.Repeat("/g ", 256)
	doc, err := Read(t.Context(), pdftest.Serialize([]string{
		"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Contents 4 0 R /Resources << /Font << /T 5 0 R /F << /Type /Font /Subtype /Type1 /BaseFont /A >> >> >> >>",
		pdftest.Stream("", content),
		"<< /Type /Font /Subtype /Type3 /Encoding << /Differences [0 " + names + "] >> /CharProcs << /g 6 0 R >> >>",
		pdftest.Stream("", glyph),
	}))
	if err != nil {
		t.Fatal(err)
	}
	steps := &ContentSteps{Left: 1 << 26}
	read := func(left int) (used int, stopped bool) {
		steps.Left = left
		facts, err := doc.PageFonts(t.Context(), doc.Pages, nil, steps, nil)
		if err != nil {
			t.Fatal(err)
		}
		return left - steps.Left, facts.Stopped
	}
	if _, stopped := read(1 << 26); stopped {
		t.Fatal("too few steps")
	}
	used, _ := read(1 << 26)
	if _, stopped := read(used); stopped {
		t.Errorf("stops with %d steps", used)
	}
	if _, stopped := read(used - 1); !stopped {
		t.Errorf("does not stop with %d steps", used-1)
	}
	return used
}

// A glyph that need not be read again costs steps for each font, code and mode on a page.
func TestStepsOfKnownGlyphs(t *testing.T) {
	var codes strings.Builder
	for code := range 256 {
		codes.WriteString(string("0123456789abcdef"[code>>4]) + string("0123456789abcdef"[code&15]))
	}
	text := func(codes string) string {
		content := "BT /T 9 Tf "
		for _, mode := range []string{"0", "1", "2", "4", "5", "6", "7"} {
			content += mode + " Tr <" + codes + "> Tj "
		}
		return content + "ET"
	}
	const box = "9 0 0 0 9 9 d1 0 0 9 9 re f"
	one, all := fontSteps(t, text(strings.Repeat("41", 256)), box), fontSteps(t, text(codes.String()), box)
	if want := 7 * 255 * stepsPerGlyph; all-one != want {
		t.Errorf("%d more glyphs cost %d steps, want %d", 7*255, all-one, want)
	}
}

// The search for text after an image costs steps for each byte.
func TestStepsOfSearchAfterImage(t *testing.T) {
	const size = 1 << 20
	after := strings.Repeat(" 0 0 m n", size/8)
	plain := fontSteps(t, "foo ID x EI"+after, "")
	image := fontSteps(t, "BI /W 8 /H 1 /IM true /F /CCF ID x EI"+after, "")
	if image-plain < size/contentBytesPerStep {
		t.Errorf("the search in %d bytes costs %d steps", size, image-plain)
	}
}
