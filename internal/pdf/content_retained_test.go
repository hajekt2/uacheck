package pdf

import (
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// Values held for one operator are bounded by the work ceiling, not only by bytes:
// 2 MiB of operands is about one million values and must stop long before it is held.
func TestContentRetainedValuesAreBounded(t *testing.T) {
	for name, content := range map[string]string{
		"flat operands": "/P << /MCID 0 >> BDC " + strings.Repeat("0 ", 1<<20) + "BT (a) Tj ET EMC",
		"one array":     "/P << /MCID 0 >> BDC BT [" + strings.Repeat("0 ", 1<<20) + "] TJ ET EMC",
	} {
		d, err := Read(t.Context(), pdftest.Serialize(chargeObjects(content)))
		if err != nil {
			t.Fatal(err)
		}
		s, _ := d.StructureSyntax(t.Context())
		f, err := d.ContentSyntaxWithLimits(t.Context(), s, ContentLimits{Depth: 64, Events: 10000, Work: 100000, Bytes: 4 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if f.Complete {
			t.Fatalf("%s: %d values were held for one operator and the observation completed", name, 1<<20)
		}
	}
}
