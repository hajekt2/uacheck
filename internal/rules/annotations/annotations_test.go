package annotations

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type ruleFunc = func(context.Context, *facts.Document) (rule.Result, error)

// check runs a rule on a file with one page, object 4, that shows the annotations. The
// other objects are numbered from 7.
func check(t *testing.T, name string, run ruleFunc, want, kids, annots string, objects ...string) {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Annotated("/RoleMap << /Bad 7 /Feld /Form >> /K ["+kids+"]",
		[]string{"/CropBox [0 0 250 250] /Annots [" + annots + "]", "", ""}, objects...))
	if err != nil {
		t.Fatal(err)
	}
	result, err := run(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(result.Outcome)
	for i, f := range result.Findings {
		got += " " + f.Code
		result.Findings[i].RuleID = result.RuleID
	}
	if got != want {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

// in returns an element that lists object 7 or, when it is given, another one.
func in(name, entries string, object ...string) string {
	n := "7"
	if len(object) > 0 {
		n = object[0]
	}
	return "<< /S /" + name + " " + entries + " /K << /Type /OBJR /Obj " + n + " 0 R >> >> "
}

func TestFormFieldDescription(t *testing.T) {
	const missing, empty, unknown = "fail description-missing", "fail description-empty", "undecided description-unknown"
	const alt = "/Alt (Your name)"
	widget := func(entries string) string { return "<< /Subtype /Widget " + entries + " >>" }
	for _, tt := range []struct{ name, want, kids, widget string }{
		{"TU", "pass", "", "/T (a) /TU (A)"},
		{"nothing", missing, in("Form", ""), "/T (a)"},
		{"not in the tree", missing, "", "/T (a)"},
		{"empty TU", empty, in("Form", ""), "/T (a) /TU ()"},
		{"white space", empty, in("Form", "/Alt ( )"), "/T (a) /TU <FEFF00A0>"},
		{"empty Alt", missing, in("Form", "/Alt ()"), "/T (a)"},
		{"Alt", "pass", in("Form", alt), "/T (a)"},
		{"Alt beside empty TU", "pass", in("Form", alt), "/T (a) /TU ()"},
		{"Alt of another type of element", "pass", in("P", alt), "/T (a)"},
		{"Alt further out", missing, "<< /S /Form " + alt + " /K " + in("Span", "") + ">>", "/T (a)"},
		{"Alt around a group", "pass", "<< /S /Form " + alt + " /K " + in("NonStruct", "") + ">>", "/T (a)"},
		{"Alt of an element that does not list it", missing, "<< /S /Form " + alt + " >>", "/T (a) /StructParent 0"},
		{"ActualText", missing, in("Form", "/ActualText (Your name)"), "/T (a)"},
		{"group that two elements list", unknown, "<< /S /Form " + alt + " /K 9 0 R >> << /S /P /K 9 0 R >>", "/T (a)"},
		{"hidden", "not_applicable", in("Form", ""), "/T (a) /F 2"},
		{"outside", "not_applicable", in("Form", ""), "/T (a) /Rect [300 10 310 20]"},
		{"perhaps hidden", "undecided visibility-unknown", in("Form", ""), "/T (a) /F /Hidden"},
		{"perhaps hidden, with TU", "pass", in("Form", ""), "/T (a) /TU (A) /F /Hidden"},
		{"no kids", missing, in("Form", ""), "/T (a) /Kids []"},
		{"undecodable TU", unknown, in("Form", ""), "/T (a) /TU <9F>"},
		{"undecodable TU beside Alt", "pass", in("Form", alt), "/T (a) /TU <9F>"},
		{"undecodable Alt", unknown, in("Form", "/Alt <9F>"), "/T (a)"},
		{"incomplete tree", unknown, "<< /Type /Lost >>", "/T (a)"},
		{"private", unknown, "<< /S /Private /K << /S /Sect /K " + in("Form", alt) + " >> >>", "/T (a)"},
		{"two elements, one with Alt", unknown, in("Form", alt) + in("P", ""), "/T (a)"},
		{"in Private", unknown, in("Private", alt), "/T (a)"},
		{"in Private, without Alt", unknown, in("Private", ""), "/T (a)"},
		{"in Private, with TU", "pass", in("Private", ""), "/T (a) /TU (A)"},
		{"in an element of unknown type", unknown, in("Bad", alt), "/T (a)"},
		{"in a group inside Private", unknown, "<< /S /Private " + alt + " /K " + in("NonStruct", "") + ">>", "/T (a)"},
		{"outside the media box, inside the crop box", "not_applicable", in("Form", ""), "/T (a) /Rect [210 10 220 20]"},
		{"field not known", unknown, in("Form", ""), ""},
	} {
		check(t, tt.name, FormFieldDescription, tt.want, tt.kids, "7 0 R", widget(tt.widget), "null", in("NonStruct", ""))
	}
	const kid = "/Parent 9 0 R"
	both := in("Form", alt) + in("Form", alt, "8")
	for _, tt := range []struct{ name, want, kids, first, second, field string }{
		{"TU of the field", "pass", "", kid, kid, "/TU (A)"},
		{"no description", missing, "", kid, kid, ""},
		{"Alt for both", "pass", both, kid, kid, ""},
		{"Alt for the first", missing, in("Form", alt), kid, kid, ""},
		{"Alt for the second", missing, in("Form", alt, "8"), kid, kid, ""},
		{"Alt for the only visible one", "pass", in("Form", alt), kid, kid + " /F 2", ""},
		{"no visible one", "not_applicable", "", kid + " /F 2", kid + " /F 2", ""},
		{"unknown and missing", missing, in("Form", "/Alt <9F>"), kid, kid, ""},
		{"missing and unknown", missing, in("Form", "/Alt <9F>", "8"), kid, kid, ""},
		{"known and unknown", unknown, in("Form", alt) + in("Form", "/Alt <9F>", "8"), kid, kid, ""},
		{"two fields", missing + " description-missing", "", "/T (b) " + kid, "/T (c) " + kid, "/TU (A)"},
	} {
		check(t, tt.name, FormFieldDescription, tt.want, tt.kids, "7 0 R 8 0 R", widget(tt.first), widget(tt.second), "<< /T (a) "+tt.field+" >>")
	}
	const shared, list = "<< /S /Form " + alt + " /K 8 0 R >> << /S /P /K 8 0 R >>", "[<< /Type /OBJR /Obj 7 0 R >>]"
	check(t, "shared kids", FormFieldDescription, unknown, shared, "7 0 R", widget("/T (a)"), list)
	check(t, "shared kids, with TU", FormFieldDescription, "pass", shared, "7 0 R", widget("/T (a) /TU (A)"), list)
	check(t, "a failure beside shared kids", FormFieldDescription, "fail description-unknown description-missing", shared, "7 0 R 9 0 R", widget("/T (a)"), list, widget("/T (b)"))
	between := func(field string) []string {
		return []string{widget("/Parent 8 0 R"), "<< " + field + " /Parent 9 0 R /Kids [7 0 R] >>", "<< /T (a) /TU (A) /Kids [8 0 R] >>"}
	}
	check(t, "field without a name, below one with TU", FormFieldDescription, unknown, in("Form", "")+"] /Fields [9 0 R", "7 0 R", between("")...)
	check(t, "field without a name, empty TU", FormFieldDescription, unknown, in("Form", "")+"] /Fields [9 0 R", "7 0 R", between("/TU ()")...)
	check(t, "field without a name, own TU", FormFieldDescription, "pass", in("Form", "")+"] /Fields [9 0 R", "7 0 R", between("/TU (B)")...)
	check(t, "field without a name, Alt", FormFieldDescription, "pass", in("Form", alt)+"] /Fields [9 0 R", "7 0 R", between("")...)
	check(t, "field without a name", FormFieldDescription, missing, in("Form", "")+"] /Fields [7 0 R", "7 0 R", widget(""))
	check(t, "no widget", FormFieldDescription, "not_applicable", "", "<< /Subtype /Link >>")
	check(t, "direct widget and a failure", FormFieldDescription, missing+" description-missing", "", widget("/T (b)")+" 7 0 R", widget("/T (a)"))
	check(t, "unreadable annotation", FormFieldDescription, "undecided wrong-type", "", "9")
	check(t, "unreadable annotation and a failure", FormFieldDescription, "fail wrong-type description-missing", "", "9 7 0 R", widget("/T (a)"))
}

func TestTagged(t *testing.T) {
	const missing, other, unlisted, element = "fail annotation-not-in-structure", "fail annotation-in-other-element", "undecided structure-incomplete", "undecided element-unknown"
	link := func(entries string) string { return "<< /Subtype /Link " + entries + " >>" }
	for _, tt := range []struct{ name, want, kids, annotation string }{
		{"in Link", "pass", in("Link", ""), link("")},
		{"in no element", missing, "", link("")},
		{"only StructParent", missing, "<< /S /Link >>", link("/StructParent 0")},
		{"in another element", other, in("P", ""), link("")},
		{"in an element inside Link", other, "<< /S /Link /K " + in("Span", "") + ">>", link("")},
		{"in a group inside Link", "pass", "<< /S /Link /K " + in("NonStruct", "") + ">>", link("")},
		{"in two Link elements", "pass", in("Link", "") + in("Link", ""), link("")},
		{"in two elements, one of them Link", element, in("Link", "") + in("P", ""), link("")},
		{"in an unmapped type", element, in("Bad", ""), link("")},
		{"in an element inside Private", element, "<< /S /Private /K " + in("Link", "") + " >>", link("")},
		{"in Private", element, in("Private", ""), link("")},
		{"shared kids", element, "<< /S /Link /K 8 0 R >> << /S /P /K 8 0 R >>", link("")},
		{"shared kids, the other way round", element, "<< /S /P /K 8 0 R >> << /S /Link /K 8 0 R >>", link("")},
		{"outside the media box, inside the crop box", "not_applicable", "", link("/Rect [210 10 220 20]")},
		{"incomplete tree", unlisted, "<< /Type /Lost >>", link("")},
		{"incomplete tree, in Link", "pass", "<< /Type /Lost >> " + in("Link", ""), link("")},
		{"hidden", "not_applicable", "", link("/F 2")},
		{"outside", "not_applicable", "", link("/Rect [300 10 310 20]")},
		{"perhaps hidden", "undecided visibility-unknown", "", link("/F /Hidden")},
		{"perhaps hidden, in Link", "pass", in("Link", ""), link("/F /Hidden")},
		{"another subtype", "not_applicable", "", "<< /Subtype /Text >>"},
		{"no subtype", "undecided type-missing", "", "<< /Contents (a) >>"},
	} {
		check(t, tt.name, TaggedLink, tt.want, tt.kids, "7 0 R", tt.annotation, "[<< /Type /OBJR /Obj 7 0 R >>]")
	}
	check(t, "unreadable annotation and a failure", TaggedLink, "fail wrong-type annotation-not-in-structure", "", "9 7 0 R", link(""))
	check(t, "written in the page", TaggedLink, missing, "", link(""))

	for _, tt := range []struct {
		subtype, element string
		run              ruleFunc
	}{
		{"Link", "Link", TaggedLink}, {"Widget", "Form", TaggedForm}, {"Text", "Annot", TaggedAnnot}, {"Unknown", "Annot", TaggedAnnot},
	} {
		check(t, tt.subtype, tt.run, "pass", in(tt.element, ""), "7 0 R", "<< /Subtype /"+tt.subtype+" >>")
		check(t, tt.subtype, tt.run, other, in("P", ""), "7 0 R", "<< /Subtype /"+tt.subtype+" >>")
	}
	check(t, "mapped type", TaggedForm, "pass", in("Feld", ""), "7 0 R", "<< /Subtype /Widget >>")
	for _, subtype := range []string{"Link", "Widget", "Popup", "TrapNet", "PrinterMark"} {
		check(t, subtype, TaggedAnnot, "not_applicable", "", "7 0 R", "<< /Subtype /"+subtype+" >>")
	}
}

// A field with many widgets and an element with many of them have their texts read once.
func TestLongTextsAreReadOnce(t *testing.T) {
	const n = 4000
	long := "(" + strings.Repeat(" ", 1<<20) + ")"
	var kids, annots strings.Builder
	var widgets []string
	for i := range n {
		fmt.Fprintf(&kids, "<< /Type /OBJR /Obj %d 0 R >> ", 8+i)
		fmt.Fprintf(&annots, "%d 0 R ", 8+i)
		widgets = append(widgets, "<< /Subtype /Widget /Parent 7 0 R >>")
	}
	start := time.Now()
	check(t, "long texts", FormFieldDescription, "fail description-empty", "<< /S /Form /Alt "+long+" /K ["+kids.String()+"] >>", annots.String(), append([]string{"<< /T (a) /TU " + long + " >>"}, widgets...)...)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
}

// Fields that share their kids can make the form endless. Only the rule that needs the
// form says so, and a failure stands.
func TestFormLimit(t *testing.T) {
	const n = 800
	kids := "[" + strings.Repeat("null ", n) + "]"
	fields := "] /Fields [7 0 R"
	objects := []string{"<< /Subtype /Widget /T (a) >>", kids}
	for i := range n {
		fields += fmt.Sprintf(" %d 0 R", 9+i)
		objects = append(objects, "<< /Kids 8 0 R >>")
	}
	check(t, "limit", FormFieldDescription, "fail node-limit description-missing", in("Form", "")+fields, "7 0 R", objects...)
	objects[0] = "<< /Subtype /Widget /T (a) /TU (A) >>"
	check(t, "limit, but not of this rule", TaggedForm, "pass", in("Form", "")+fields, "7 0 R", objects...)
	check(t, "limit without a failure", FormFieldDescription, "undecided node-limit", in("Form", "")+fields, "7 0 R", objects...)
}
