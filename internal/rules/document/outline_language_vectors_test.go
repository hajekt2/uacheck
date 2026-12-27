package document

import "testing"

func TestOutlineLanguagePDFs(t *testing.T) {
	for _, c := range documentCases[struct {
		ID, Catalog string
		Objects     []string
		Expected    documentAnswer
	}](t, "outline-language", 35) {
		t.Run(c.ID, func(t *testing.T) {
			c.Expected.check(t, runOutlineRule(t, outlinePDF(c.Catalog, c.Objects...)))
		})
	}
}
