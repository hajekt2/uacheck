package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAddStructure(t *testing.T) {
	structure := Structure{
		Tree: TreePresent, Headings: 2, HeadingLevels: map[string]int{"H1": 1, "H7+": 1}, Links: 3,
		Outline: []Heading{{"H1", "Annual report", 1}, {"H8", "", 0}},
	}
	for name, tt := range map[string]struct {
		opts Options
		want string
	}{
		"short":     {Options{}, `"bookmarks":0}`},
		"all rules": {Options{Rules: true}, `"bookmarks":0,"outline":[{"level":"H1","text":"Annual report","page":1},{"level":"H8"}]}`},
		"no text":   {Options{Rules: true, NoText: true}, `"bookmarks":0,"outline":[{"level":"H1","page":1},{"level":"H8"}],"no_text":true}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := build(t, "a.pdf", tt.opts, clean(t)...)
			f.AddStructure(structure)
			if err := CheckSchema(t, "#", f); err != nil {
				t.Error(err)
			}
			want := `"structure":{"tree":"present","headings":2,"heading_levels":{"H1":1,"H7+":1},"tables":0,"figures":0,"lists":0,"links":3,` + tt.want
			if out := encode(t, f); !strings.Contains(out, want) {
				t.Errorf("got %s\nwant %s", out, want)
			}
		})
	}
	if structure.Outline[0].Text == "" {
		t.Error("the structure of the caller was changed")
	}

	// A document without headings has an empty list, which is not the same as none.
	f := build(t, "a.pdf", Options{Rules: true}, clean(t)...)
	f.AddStructure(Structure{Tree: TreeAbsent})
	if out := encode(t, f); !strings.Contains(out, `"outline":[]`) {
		t.Error(out)
	}
	// A report without the structure is valid and can be read.
	f = build(t, "a.pdf", Options{Rules: true}, clean(t)...)
	if err := CheckSchema(t, "#", f); err != nil || strings.Contains(encode(t, f), `"structure":{`) {
		t.Errorf("%v: %s", err, encode(t, f))
	}
	var read File
	if err := json.Unmarshal([]byte(encode(t, f)), &read); err != nil || read.Structure != nil {
		t.Errorf("%v %+v", err, read.Structure)
	}
}
