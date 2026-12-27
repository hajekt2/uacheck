package annotations

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

const (
	soundCT  = " /CT (video/mp4) "
	soundAlt = " /Alt [(en) (Fog signal)] "
	fileData = " /D << /Type /Filespec /F (a.mp4) >> "
)

func clip(entries string) string { return "<< /Type /MediaClip /S /MCD " + entries + " >>" }

func rendition(clip string) string { return "<< /Type /Rendition /S /MR /C " + clip + " >>" }

func play(rendition string) string {
	return "<< /S /Rendition /OP 0 /R " + rendition + " >>"
}

func screen(clip string) string {
	return "<< /Type /Annot /Subtype /Screen /Rect [10 10 50 50] /A " + play(rendition(clip)) + " >>"
}

func TestMediaClipContentType(t *testing.T) {
	const noType = "undecided content-type-empty"
	for _, tt := range []struct{ name, want, entries string }{
		{"string", "pass", fileData + soundCT},
		{"empty string", noType, fileData + "/CT ()"},
		{"spaces", noType, fileData + "/CT (  )"},
		{"tab and line feed", noType, fileData + "/CT <090A>"},
		{"only a byte order mark", noType, fileData + "/CT <FEFF>"},
		{"byte order mark and a space", noType, fileData + "/CT <FEFF0020>"},
		{"zero bytes", noType, fileData + "/CT <0000>"},
		{"empty string in another object", noType, fileData + "/CT 11 0 R"},
		{"form as data and an empty type", noType, "/D 9 0 R /CT ()"},
		{"zero byte after a type", "pass", fileData + "/CT <766964656F2F6D703400>"},
		{"some other text", "pass", fileData + "/CT (x)"},
		{"string in another object", "pass", fileData + "/CT 8 0 R"},
		{"missing", "fail content-type-missing", fileData},
		{"null", "fail content-type-missing", fileData + "/CT null"},
		{"undefined object", "fail content-type-missing", fileData + "/CT 99 0 R"},
		{"name", "fail content-type-invalid", fileData + "/CT /video#2Fmp4"},
		{"number", "fail content-type-invalid", fileData + "/CT 5"},
		{"twice", "undecided " + facts.WhyDuplicateKey, fileData + soundCT + soundCT},
		{"damaged object", "undecided " + facts.WhyUnreadable, fileData + "/CT 10 0 R"},
		{"form as data", "undecided clip-is-form-xobject", "/D 9 0 R"},
		{"form as data, with a type", "pass", "/D 9 0 R" + soundCT},
		{"unreadable data", "undecided clip-data-unknown " + facts.WhyUnreadable, "/D 10 0 R"}, // the data can also lead to more clips,
	} {
		check(t, tt.name, MediaClipContentType, tt.want, "", "7 0 R", screen(clip(tt.entries)), "(audio/mpeg)",
			pdftest.Stream("/Type /XObject /Subtype /Form /BBox [0 0 9 9]", ""), "10 0 R", "( )")
	}
}

func TestMediaClipAltText(t *testing.T) {
	const missing, invalid, empty, partly = "fail alt-text-missing", "fail alt-text-invalid", "fail alt-text-empty", "undecided alt-text-partly-empty"
	for _, tt := range []struct{ name, want, entries string }{
		{"text", "pass", soundAlt},
		{"default text", "pass", "/Alt [() (Fog signal)]"},
		{"two languages", "pass", "/Alt [(en) (Fog signal) (nb) (Signal)]"},
		{"strings in other objects", "pass", "/Alt 8 0 R"},
		{"missing", missing, ""},
		{"null", missing, "/Alt null"},
		{"string", invalid, "/Alt (Fog signal)"},
		{"text without a language", invalid, "/Alt [(Fog signal)]"},
		{"three strings", invalid, "/Alt [(en) (Fog signal) (nb)]"},
		{"name as text", invalid, "/Alt [(en) /Signal]"},
		{"name as language", invalid, "/Alt [/en (Fog signal)]"},
		{"null as text", invalid, "/Alt [(en) null]"},
		{"empty array", empty, "/Alt []"},
		{"empty text", empty, "/Alt [(en) ()]"},
		{"spaces", empty, "/Alt [(en) (  )]"},
		{"only a byte order mark", empty, "/Alt [(en) <FEFF>]"},
		{"some are empty", partly, "/Alt [(en) (Fog signal) (nb) ()]"},
		{"twice", "undecided " + facts.WhyDuplicateKey, soundAlt + soundAlt},
		{"damaged object", "undecided " + facts.WhyUnreadable, "/Alt 10 0 R"},
		{"damaged text", "undecided " + facts.WhyUnreadable, "/Alt [(en) 10 0 R]"},
		{"damaged text and a wrong pair", invalid, "/Alt [(en) 10 0 R (nb) 5]"},
	} {
		check(t, tt.name, MediaClipAltText, tt.want, "", "7 0 R", screen(clip(fileData+soundCT+tt.entries)), "[(en) 9 0 R]", "(Fog signal)", "10 0 R")
	}
}

// Every way to a clip counts once, however many lead to it, and what is no clip data does not.
func TestMediaClipsOfADocument(t *testing.T) {
	bad := clip(fileData)
	for _, tt := range []struct {
		name, want, page string
		objects          []string // from 5
	}{
		{"no annotations", "not_applicable", "", nil},
		{"rendition without a clip", "not_applicable", "/Annots [5 0 R]", []string{"<< /Subtype /Screen /A << /S /Rendition /R << /S /MR >> >> >>"}},
		{"action of a page", "fail 1", "/AA << /O " + play(rendition(bad)) + " >>", nil},
		{"next action", "fail 1", "/Annots [5 0 R]", []string{"<< /Subtype /Link /A << /S /URI /URI (a) /Next " + play(rendition(bad)) + " >> >>"}},
		{"trigger of an annotation", "fail 1", "/Annots [5 0 R]", []string{"<< /Subtype /Screen /AA << /PV " + play(rendition(bad)) + " >> >>"}},
		{"selector rendition", "fail 2", "/Annots [5 0 R]", []string{"<< /Subtype /Screen /A " + play("<< /S /SR /R ["+rendition(bad)+rendition(bad)+"] >>") + " >>"}},
		{"section of a clip", "fail 1", "/Annots [5 0 R]", []string{screen("<< /S /MCS /D " + bad + " >>")}},
		{"clip that two annotations share", "fail 1", "/Annots [5 0 R 6 0 R]", []string{screen("7 0 R"), screen("7 0 R"), bad}},
		{"clips that are the same", "fail 2", "/Annots [5 0 R 6 0 R]", []string{screen(bad), screen(bad)}},
		{"section that leads to itself", "not_applicable", "/Annots [5 0 R]", []string{screen("6 0 R"), "<< /S /MCS /D 6 0 R >>"}},
	} {
		for _, run := range []ruleFunc{MediaClipContentType, MediaClipAltText} {
			doc, err := facts.Open(t.Context(), pdftest.Annotated("", []string{tt.page}, tt.objects...))
			if err != nil {
				t.Fatal(err)
			}
			r, err := run(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			got := string(r.Outcome)
			ids := map[string]bool{}
			for i := range r.Findings {
				r.Findings[i].RuleID = r.RuleID
			}
			if err := r.Complete(t.Context()); err != nil {
				t.Errorf("%s: %v", tt.name, err)
			}
			for _, f := range r.Findings {
				ids[f.ID] = true
			}
			if len(ids) != len(r.Findings) {
				t.Errorf("%s: two findings with one ID", tt.name)
			}
			if got != "not_applicable" {
				got = fmt.Sprint(got, " ", r.Counts.Failed)
			}
			if got != tt.want {
				t.Errorf("%s, %s: got %q, want %q", tt.name, r.RuleID, got, tt.want)
			}
		}
	}
}

func TestMediaClipFindings(t *testing.T) {
	doc, err := facts.Open(t.Context(), pdftest.Annotated("", []string{"", "/Annots [6 0 R]"},
		"<< /Type /Annot /Subtype /Screen /Rect [10 10 50 50] /A "+play(rendition("7 0 R"))+" >>", clip("/N (Private name)"+fileData+"/CT 5 /Alt [() ()]")))
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []ruleFunc{MediaClipContentType, MediaClipAltText} {
		r, err := run(t.Context(), doc)
		if err != nil || len(r.Findings) != 1 {
			t.Fatalf("%+v, %v", r, err)
		}
		r.Findings[0].RuleID = r.RuleID
		if err := r.Complete(t.Context()); err != nil {
			t.Fatal(err)
		}
		f := r.Findings[0]
		if f.Location.On != rule.OnAnnotation || f.Location.Page != 2 || f.Location.Object != "6 0 R" || f.Facts["clip_object"] != "7 0 R" || strings.Contains(fmt.Sprintf("%+v", f), "Private name") {
			t.Errorf("%+v", f)
		}
	}
}

// A clip that the document leads to has no page, also when an annotation led to another one before.
func TestMediaClipOfTheDocument(t *testing.T) {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /Names << /Renditions << /Names [(b) " + rendition(clip(fileData+"/N (b)")) + "] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 99 99] >>",
		"<< /Type /Page /Parent 2 0 R /Annots [4 0 R] >>",
		screen(clip(fileData + "/N (a)")),
	}
	doc, err := facts.Open(t.Context(), pdftest.Serialize(objects))
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []ruleFunc{MediaClipContentType, MediaClipAltText} {
		r, err := run(t.Context(), doc)
		if err != nil || len(r.Findings) != 2 {
			t.Fatalf("%+v, %v", r, err)
		}
		for i := range r.Findings {
			r.Findings[i].RuleID = r.RuleID
		}
		if err := r.Complete(t.Context()); err != nil {
			t.Fatal(err)
		}
		if l := r.Findings[0].Location; l.On != rule.OnAnnotation || l.Page != 1 || l.Object != "4 0 R" {
			t.Errorf("%s of the annotation: %+v", r.RuleID, l)
		}
		if l := r.Findings[1].Location; l.On != rule.OnDocument || l.Page != 0 || l.Object == "4 0 R" {
			t.Errorf("%s of the document: %+v", r.RuleID, l)
		}
	}
}

// Many clips share one long Alt array, which is read once, and one that is read again for each
// clip stops at the limit.
func TestMediaClipLimits(t *testing.T) {
	const clips = 150
	long := "[" + strings.Repeat("(en) (Fog signal) ", 1000) + "]"
	for _, tt := range []struct {
		name, alt string
		want      rule.Outcome
	}{{"shared", "/Alt 5 0 R", rule.OutcomePass}, {"direct", "/Alt " + long, rule.OutcomeUndecided}} {
		objects := []string{long}
		var annots strings.Builder
		for i := range clips {
			fmt.Fprintf(&annots, "%d 0 R ", 6+i)
			objects = append(objects, screen(clip(fileData+tt.alt)))
		}
		doc, err := facts.Open(t.Context(), pdftest.Annotated("", []string{"/Annots [" + annots.String() + "]"}, objects...))
		if err != nil {
			t.Fatal(err)
		}
		r, err := MediaClipAltText(t.Context(), doc)
		if err != nil || r.Outcome != tt.want {
			t.Errorf("%s: %s %+v, %v", tt.name, r.Outcome, r.Counts, err)
		}
		if tt.want == rule.OutcomeUndecided && (r.Counts.Passed == 0 || r.Findings[0].Code != facts.WhyNodeLimit) {
			t.Errorf("%s: %+v", tt.name, r.Counts)
		}
	}
}

type stopping struct {
	context.Context
	left int
}

func (c *stopping) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// stopAnywhere stops the rule at each of its questions to the context, and then asks again.
func stopAnywhere(t *testing.T, run ruleFunc, data []byte, want rule.Counts) {
	t.Helper()
	for left := 0; ; left++ {
		doc, err := facts.Open(t.Context(), data)
		if err != nil {
			t.Fatal(err)
		}
		_, err = run(&stopping{t.Context(), left}, doc)
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if r, again := run(t.Context(), doc); again != nil || r.Counts != want {
			t.Fatalf("after %d questions: %+v, %v", left, r, again)
		}
		if err == nil {
			if left < 5 {
				t.Errorf("only %d questions", left)
			}
			return
		}
	}
}

func TestMediaClipStop(t *testing.T) {
	data := pdftest.Annotated("", []string{"/Annots [5 0 R 6 0 R]"}, screen(clip(fileData)), screen(clip(fileData+soundCT+soundAlt)))
	for _, run := range []ruleFunc{MediaClipContentType, MediaClipAltText} {
		stopAnywhere(t, run, data, rule.Counts{Passed: 1, Failed: 1})
	}
}
