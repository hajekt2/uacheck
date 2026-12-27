package facts

import (
	"testing"

	"ua1.dev/uacheck/internal/pdf"
)

// Each set of codes of a font takes the first page that was missed of all drawings that show
// the font, in whatever order these pages come, and apart for text that may not be painted.
func TestMissedPagesLeaveTextOpen(t *testing.T) {
	replaced := func() pdf.ShownText {
		return pdf.ShownText{Codes: map[pdf.CharCode]pdf.FirstPages{{Value: 1, Width: 1}: {pdf.Replaced: 1}, {Value: 2, Width: 1}: {pdf.NotReplaced: 2}}}
	}
	unread := replaced()
	unread.Unread.Add(pdf.Replaced, 1)
	both := &Font{shown: shownText{certain: replaced(), perhaps: replaced()}}
	one := &Font{shown: shownText{certain: unread, perhaps: replaced()}}
	whole := &Font{shown: shownText{certain: replaced(), perhaps: replaced()}}
	r := fontReader{shared: []sharedDrawing{
		{fonts: []*Font{both, one}, appearance: true},
		{fonts: []*Font{both}},
		{fonts: []*Font{both, one}, appearance: true},
		{fonts: []*Font{both}},
		{fonts: []*Font{whole}, appearance: true}, // nothing of it is missed
	}}
	for i, pages := range [][]int{{9, 7}, {8}, {6, 3, 5}, {5, 11}} {
		for _, page := range pages {
			r.shared[i].miss(page)
		}
	}
	r.leaveMissedOpen()
	for name, tt := range map[string]struct {
		shown        pdf.ShownText
		open, unread int
	}{
		"shown":                       {both.shown.certain, 3, 0},
		"perhaps shown":               {both.shown.perhaps, 5, 0},
		"with text that was not read": {one.shown.certain, 3, 3},
		"perhaps none missed":         {one.shown.perhaps, 0, 0},
		"none missed":                 {whole.shown.certain, 0, 0},
	} {
		for code, pages := range tt.shown.Codes {
			want := pdf.FirstPages{pdf.Replaced: 1}
			if code.Value == 2 {
				want = pdf.FirstPages{pdf.NotReplaced: 2}
			}
			want[pdf.ReplacementUnknown] = tt.open
			if pages != want {
				t.Errorf("%s, code %d: %v, want %v", name, code.Value, pages, want)
			}
		}
		if got := tt.shown.Unread[pdf.ReplacementUnknown]; got != tt.unread {
			t.Errorf("%s: unread text open on page %d, want %d", name, got, tt.unread)
		}
	}
}
