package document

import (
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

func TestNoReferenceXObjectsPDFs(t *testing.T) {
	for _, c := range documentCases[struct {
		ID       string
		Objects  []string
		Page     int
		Repeat   bool
		Expected documentAnswer
	}](t, "content-reference-xobjects", 16) {
		t.Run(c.ID, func(t *testing.T) {
			data := pdftest.Serialize(c.Objects)
			got := runNoRefXObjects(t, data)
			c.Expected.check(t, got)
			for _, f := range got.Findings {
				if f.Location.Page != c.Page || (c.Page == 0 && f.Location.On != rule.OnDocument) {
					t.Errorf("location = %+v, want page %d", f.Location, c.Page)
				}
			}
			if c.Repeat {
				c.Expected.check(t, runNoRefXObjects(t, data))
			}
		})
	}
}
