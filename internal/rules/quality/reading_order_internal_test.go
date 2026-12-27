package quality

import (
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// The work for pages that are read from the last to the first grows with their number.
func TestManyPagesInReverse(t *testing.T) {
	const many = 50_000
	pages := make([]facts.ReadingPage, many)
	geo := &facts.ContentGeometry{Pages: make([]*facts.PageGeometry, many)}
	for i := range pages {
		geo.Pages[i] = &facts.PageGeometry{Page: i + 1, VisibleBox: &facts.Rect{X1: 300, Y1: 400}}
		pages[i].Page = i + 1
		for j := range 2 {
			y := float64(250 - j*15)
			pages[i].Blocks = append(pages[i].Blocks, &facts.TextBlock{Page: i + 1, Element: &facts.Element{Type: "P"}, Order: 2*(many-1-i) + j, Box: facts.Rect{X0: 20, X1: 100, Y0: y, Y1: y + 10}, Size: 10, Letters: 8, Top: y, Bottom: y})
		}
	}
	start := time.Now()
	var res rule.Result
	if err := pagesReadInOrder(t.Context(), &res, geo, pages); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); res.Counts.Warned != many-1 || took > 3*time.Second {
		t.Errorf("%+v in %s", res.Counts, took)
	}
}
