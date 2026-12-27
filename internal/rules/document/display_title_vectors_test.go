package document

import "testing"

func TestDisplayTitlePDFs(t *testing.T) {
	for _, c := range documentCases[struct {
		ID, Catalog string
		Objects     []string
		Damaged     bool
		Expected    string
	}](t, "display-doc-title", 14) {
		t.Run(c.ID, func(t *testing.T) {
			data := file(c.Catalog, c.Objects...)
			if c.Damaged {
				data = needsRepair(data)
			}
			if got := answer(t, open(t, data), DisplayTitle); got != c.Expected {
				t.Errorf("answer = %q, want %q", got, c.Expected)
			}
		})
	}
}
