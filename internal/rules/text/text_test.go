package text

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/pdftest"
	"ua1.dev/uacheck/internal/rule"
)

type sample struct{ name, kids, want string }

// run judges the kids of the structure tree root, and open makes their document. Object 5
// is the page. On it, item 0 is text, 1 is a space, 2 is an area and 3 is more text. Object
// 7 is an RB, 8 an RT, 9 an RP, 10 a WP, 11 a WT, 12 a Ruby with both parts and 14 an
// annotation. Object 13 cannot be read.
func run(t *testing.T, judge ruleFunc, kids string) rule.Result {
	t.Helper()
	return apply(t, judge, open(t, kids))
}

func open(t *testing.T, kids string) *facts.Document {
	t.Helper()
	doc, err := facts.Open(t.Context(), pdftest.Tagged("/RoleMap << /Bad 7 /Furigana /Ruby /Kanji /Base /Base /RB /Kana /RT /Quote /RT /Remark /Span /Loop /Pool /Pool /Loop >> /ClassMap << /Block << /O /Layout /Placement /Block >> >> /K ["+kids+"]",
		[]string{"/P << /MCID 0 >> BDC BT /F 9 Tf (umi) Tj ET EMC /P << /MCID 1 >> BDC BT /F 9 Tf ( ) Tj ET EMC /P << /MCID 2 >> BDC 0 0 9 9 re f EMC /P << /MCID 3 >> BDC BT /F 9 Tf (sea) Tj ET EMC"},
		"<< /S /RB >>", "<< /S /RT >>", "<< /S /RP >>", "<< /S /WP >>", "<< /S /WT >>", "<< /S /Ruby /K [<< /S /RB >> << /S /RT >>] >>", "13 0 R", "<< /Type /Annot /Subtype /Link /Rect [0 0 9 9] >>"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func apply(t *testing.T, judge ruleFunc, doc *facts.Document) rule.Result {
	t.Helper()
	result, err := judge(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range result.Findings { // as the engine does
		result.Findings[i].RuleID = result.RuleID
	}
	if err := result.Complete(t.Context()); err != nil {
		t.Fatal(err)
	}
	return result
}

// summary has the outcome, the code of each finding and the path of its place.
func summary(result rule.Result) string {
	got := string(result.Outcome)
	for _, f := range result.Findings {
		got += " " + f.Code + "@" + strings.ReplaceAll(f.Location.StructPath, "[1]", "")
	}
	return got
}

func check(t *testing.T, judge ruleFunc, samples []sample) {
	t.Helper()
	for _, tt := range samples {
		if got := summary(run(t, judge, tt.kids)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func element(name string, kids ...string) string {
	name, entries, _ := strings.Cut(name, " ")
	return "<< /S /" + name + " " + entries + " /K [" + strings.Join(kids, "") + "] >> "
}

func p(kids ...string) string     { return element("P", kids...) }
func group(kids ...string) string { return element("NonStruct", kids...) }

// rubyOf and warichuOf build one in a paragraph.
func rubyOf(kids ...string) string    { return p(element("Ruby", kids...)) }
func warichuOf(kids ...string) string { return p(element("Warichu", kids...)) }

var (
	rb, rt, rp = element("RB"), element("RT"), element("RP")
	wp, wt     = element("WP"), element("WT")
	span       = element("Span")
	bad        = element("Bad")
	lost       = "13 0 R "
)

// Each sequence has the results of the rules for Ruby, RB, RT and RP. Paths begin at the
// Ruby, and one mistake has one finding.
func TestRubyParts(t *testing.T) {
	const none = "not_applicable"
	for _, tt := range []struct{ name, kids, ruby, rb, rt, rp string }{
		{"without punctuation", rb + rt, "pass", "pass", "pass", none},
		{"with punctuation", rb + rp + rt + rp, "pass", "pass", "pass", "pass"},
		{"grouped", group(rb) + group(rp, group(rt), rp), "pass", "pass", "pass", "pass"},
		{"mapped", element("Kanji") + element("Kana"), "pass", "pass", "pass", none},
		{"standard type mapped to another", rb + element("Quote"), "pass", "pass", "pass", none},
		{"private child", rb + element("Private", rt, span) + rt, "pass", "pass", "pass", none},

		{"empty", "", "fail no-base-and-annotation-text@", none, none, none},
		{"only a private child", element("Private", rb, rt), "fail no-base-and-annotation-text@", none, none, none},
		{"no annotation text", rb, "fail no-annotation-text@", "pass", none, none},
		{"no base text", rt, "fail no-base-text@", none, "pass", none},
		{"no base text but punctuation", rp + rt + rp, "fail no-base-text@", none, "pass", "pass"},
		{"no annotation text but punctuation", rb + rp + rp, "fail no-annotation-text@", "pass", none, "undecided nothing-to-surround@"},
		// Another element can be one of the two parts, but not both.
		{"only another element", span, "fail no-base-and-annotation-text@ child-not-allowed@/Span", none, none, none},
		{"only another element in a group", group(span), "fail no-base-and-annotation-text@ child-not-allowed@/NonStruct/Span", none, none, none},
		{"only another element between punctuation", rp + span + rp, "fail no-base-and-annotation-text@ child-not-allowed@/Span", none, none, "undecided nothing-to-surround@"},
		{"two other elements", span + group(span), "fail child-not-allowed@/Span child-not-allowed@/NonStruct/Span", none, none, none},
		{"another element and a child of unknown type", span + bad, "fail child-not-allowed@/Span wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided wrong-type@/Bad"},
		{"another element and a lost child and no part", span + lost, "fail child-not-allowed@/Span object-unreadable@", "undecided object-unreadable@", "undecided object-unreadable@", "undecided object-unreadable@"},
		{"another element for the annotation text", rb + rp + span + rp, "fail child-not-allowed@/Span", "pass", none, "undecided nothing-to-surround@"},
		{"another element for the base text", span + rt, "fail child-not-allowed@/Span", none, "pass", none},

		{"annotation text first", rt + rb, "pass", "fail base-text-not-first@/RB", "pass", none},
		{"punctuated annotation text first", rp + rt + rp + rb, "pass", "fail base-text-not-first@/RB", "pass", "pass"},
		{"two base texts", rb + rb + rt, "pass", "fail second-base-text@/RB[2]", "pass", none},
		{"two annotation texts", rb + rt + rt, "pass", "pass", "fail second-annotation-text@/RT[2]", none},
		{"two in the punctuation", rb + rp + rt + rt + rp, "pass", "pass", "fail second-annotation-text@/RT[2]", "pass"},
		{"two punctuated annotation texts", rb + rp + rt + rp + rp + rt + rp, "pass", "pass", "fail second-annotation-text@/RT[2]", "fail too-much-punctuation@/RP[3] too-much-punctuation@/RP[4]"},
		{"three punctuation around two annotation texts", rb + rp + rt + rp + rt + rp, "pass", "pass", "fail second-annotation-text@/RT[2]", "fail too-much-punctuation@/RP[3]"},
		{"the same without the second annotation text", rb + rp + rt + rp + rp, "pass", "pass", "pass", "fail not-beside-annotation-text@/RP[3]"},
		{"the same in groups", group(rb, rp) + group(rt, group(rp, rt)) + group(rp), "pass", "pass", "fail second-annotation-text@/NonStruct[2]/NonStruct/RT", "fail too-much-punctuation@/NonStruct[3]/RP"},
		{"two rubies in one", rb + rt + rb + rt, "pass", "fail second-base-text@/RB[2]", "fail second-annotation-text@/RT[2]", none},

		{"no closing punctuation", rb + rp + rt, "pass", "pass", "pass", "fail punctuation-not-paired@/RP"},
		{"no opening punctuation", rb + rt + rp, "pass", "pass", "pass", "fail punctuation-not-paired@/RP"},
		{"both after the text", rb + rt + rp + rp, "pass", "pass", "pass", "fail not-beside-annotation-text@/RP[2]"},
		{"both before the text", rb + rp + rp + rt, "pass", "pass", "pass", "fail not-beside-annotation-text@/RP"},
		{"punctuation before the base text", rp + rb + rt + rp, "pass", "pass", "pass", "fail punctuation-before-base-text@/RP"},
		{"punctuation before the base text, no annotation text", rp + rb, "fail no-annotation-text@", "pass", none, "fail punctuation-before-base-text@/RP"},
		{"too much punctuation, no annotation text", rb + rp + rp + rp, "fail no-annotation-text@", "pass", none, "fail nothing-to-surround@ too-much-punctuation@/RP[3]"},
		{"second base text in the punctuation", rb + rp + rb + rt + rp, "pass", "fail second-base-text@/RB[2]", "pass", "pass"},
		{"too much punctuation", rb + rp + rp + rt + rp, "pass", "pass", "pass", "fail not-beside-annotation-text@/RP"},

		{"another element", rb + rt + span, "fail child-not-allowed@/Span", "pass", "pass", none},
		{"several others", rb + group(span, element("Mine")) + rt + element("Loop"), "fail child-not-allowed@/NonStruct/Span child-not-allowed@/NonStruct/Mine child-not-allowed@/Loop", "pass", "pass", none},
		{"another between the punctuation", rb + rp + span + rt + rp, "fail child-not-allowed@/Span", "pass", "pass", "pass"},
		{"parts in another element", span + element("Div", rb, rt), "fail child-not-allowed@/Span child-not-allowed@/Div", "fail not-in-ruby@/Div/RB", "fail not-in-ruby@/Div/RT", none},
		{"elements with rules of their own", rb + element("L") + element("TR") + element("Caption") + wt + rt, "pass", "pass", "pass", none},
		{"one of these for the annotation text", rb + element("L"), "fail no-annotation-text@", "pass", none, none},

		{"lost child", rb + rt + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided object-unreadable@"},
		{"lost part", rb + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided object-unreadable@", "undecided object-unreadable@"},
		{"lost child in a group", rb + group(rt, lost), "undecided object-unreadable@/NonStruct", "undecided children-unknown@ object-unreadable@/NonStruct", "undecided children-unknown@ object-unreadable@/NonStruct", "undecided object-unreadable@/NonStruct"},
		{"child of unknown type", rb + bad, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided wrong-type@/Bad"},
		{"wrong in spite of a lost child", rt + rb + rb + rt + lost, "undecided object-unreadable@",
			"fail children-unknown@ base-text-not-first@/RB second-base-text@/RB[2] object-unreadable@",
			"fail children-unknown@ second-annotation-text@/RT[2] object-unreadable@", "undecided object-unreadable@"},
		{"another and a lost child", rb + span + lost, "fail child-not-allowed@/Span object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided object-unreadable@", "undecided object-unreadable@"},
		{"punctuation and a lost child", rb + rp + rt + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided children-unknown@ object-unreadable@"},

		// What is not known cannot make these right.
		{"punctuation before the base text and a child of unknown type", rp + rb + rt + rp + bad, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad",
			"fail children-unknown@ punctuation-before-base-text@/RP wrong-type@/Bad"},
		{"the same in groups", group(rp+group(rb)) + group(rt+rp, group(bad)), "undecided wrong-type@/NonStruct[2]/NonStruct/Bad", "undecided children-unknown@ wrong-type@/NonStruct[2]/NonStruct/Bad", "undecided children-unknown@ wrong-type@/NonStruct[2]/NonStruct/Bad",
			"fail children-unknown@ punctuation-before-base-text@/NonStruct/RP wrong-type@/NonStruct[2]/NonStruct/Bad"},
		{"the same and a lost child", rp + rb + rt + rp + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided children-unknown@ object-unreadable@",
			"fail children-unknown@ punctuation-before-base-text@/RP object-unreadable@"},
		{"too much punctuation and a lost child", rb + rp + rp + rt + rp + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided children-unknown@ object-unreadable@",
			"fail children-unknown@ not-beside-annotation-text@/RP object-unreadable@"},
		{"too much punctuation and a lost annotation text", rb + rp + rp + rp + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided object-unreadable@",
			"fail children-unknown@ too-much-punctuation@/RP[3] object-unreadable@"},
		{"punctuation without a place for the text", rb + rp + rp + bad, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided wrong-type@/Bad",
			"fail children-unknown@ punctuation-not-separated@/RP[2] wrong-type@/Bad"},
		{"unpaired punctuation and an unknown child elsewhere", rb + bad + rp + rt, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad",
			"fail children-unknown@ punctuation-not-paired@/RP wrong-type@/Bad"},
		{"no place for the base text", rt + bad, "fail no-base-text@ wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided wrong-type@/Bad"},
		{"no place for the annotation text", bad + rb, "fail no-annotation-text@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided wrong-type@/Bad"},

		{"three punctuation and a child of unknown type", rb + rp + rt + rp + rt + rp + bad, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad",
			"fail children-unknown@ second-annotation-text@/RT[2] wrong-type@/Bad", "fail children-unknown@ too-much-punctuation@/RP[3] wrong-type@/Bad"},
		{"three punctuation and a lost child", rb + rp + rt + rp + rt + rp + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@",
			"fail children-unknown@ second-annotation-text@/RT[2] object-unreadable@", "fail children-unknown@ too-much-punctuation@/RP[3] object-unreadable@"},

		// It may make these right.
		{"unknown text between the punctuation", rb + rp + bad + rp, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"unknown opening punctuation", rb + bad + rt + rp, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"lost text in a group", rb + group(rp, lost) + rp, "undecided object-unreadable@/NonStruct", "undecided children-unknown@ object-unreadable@/NonStruct", "undecided object-unreadable@/NonStruct", "undecided children-unknown@ object-unreadable@/NonStruct"},
		{"lost child in a group elsewhere", group(lost) + rb + rp + rp, "fail no-annotation-text@ object-unreadable@/NonStruct", "undecided children-unknown@ object-unreadable@/NonStruct", "undecided object-unreadable@/NonStruct", "undecided children-unknown@ object-unreadable@/NonStruct"},

		{"base text twice", "7 0 R 7 0 R " + rt, "pass", "undecided children-unknown@", "undecided children-unknown@", none},
		{"punctuation twice", rb + "9 0 R " + rt + "9 0 R", "pass", "undecided children-unknown@", "undecided children-unknown@", "undecided children-unknown@"},
		{"no annotation text, base text twice", "7 0 R 7 0 R", "fail no-annotation-text@", "undecided children-unknown@", none, none},
	} {
		for _, r := range []struct {
			name  string
			judge ruleFunc
			want  string
		}{{"Ruby", Ruby, tt.ruby}, {"RB", BaseText, tt.rb}, {"RT", AnnotationText, tt.rt}, {"RP", RubyPunctuation, tt.rp}} {
			if got := strings.ReplaceAll(summary(run(t, r.judge, rubyOf(tt.kids))), "@/P/Ruby", "@"); got != r.want {
				t.Errorf("%s, rule for %s: got %q, want %q", tt.name, r.name, got, r.want)
			}
		}
	}
}

func TestWarichuParts(t *testing.T) {
	const none = "not_applicable"
	for _, tt := range []struct{ name, kids, warichu, wt, wp string }{
		{"group", wp + wt + wp, "pass", "pass", "pass"},
		{"grouped", group(wp, group(wt)) + wp, "pass", "pass", "pass"},
		{"empty", "", "pass", none, none},
		{"private child", wp + element("Private", span) + wt + wp, "pass", "pass", "pass"},

		{"no punctuation", wt, "pass", "fail not-between-punctuation@/WT", none},
		{"no closing punctuation", wp + wt, "pass", "fail not-between-punctuation@/WT", "pass"},
		{"no opening punctuation", wt + wp, "pass", "fail not-between-punctuation@/WT", "pass"},
		{"no text", wp + wp, "fail no-warichu-text@", none, "undecided nothing-to-surround@"},
		{"another element for the text", wp + p() + wp, "fail no-warichu-text@", none, "undecided nothing-to-surround@"},
		{"two texts", wp + wt + wt + wp, "pass", "fail second-warichu-text@/WT[2]", "pass"},
		{"too much punctuation", wp + wp + wt + wp, "pass", "pass", "fail not-beside-warichu-text@/WP"},
		{"second group", wp + wt + wp + wp + wt + wp, "pass", "undecided second-group@/WT[2]", "pass"},
		{"second group that shares punctuation", wp + wt + wp + wt + wp, "pass", "undecided second-group@/WT[2]", "pass"},
		{"second group without its end", wp + wt + wp + wt, "pass", "fail not-between-punctuation@/WT[2]", "pass"},

		{"another element beside the group", wp + wt + wp + span, "undecided child-may-not-suit@/Span", "pass", "pass"},
		{"only another element", span, "undecided child-may-not-suit@/Span", none, none},
		{"elements with rules of their own", element("L") + element("Ruby") + rb, "pass", none, none},

		{"lost child", wp + wt + lost, "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@", "undecided children-unknown@ object-unreadable@"},
		{"lost text", wp + lost + wp, "undecided object-unreadable@", "undecided object-unreadable@", "undecided children-unknown@ object-unreadable@"},
		{"text of unknown type", wp + bad + wp, "undecided wrong-type@/Bad", "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"too much punctuation and an unknown child", wp + wp + wt + wp + bad, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "fail children-unknown@ not-beside-warichu-text@/WP wrong-type@/Bad"},
		{"no opening punctuation and an unknown child", wt + wp + bad, "undecided wrong-type@/Bad", "fail children-unknown@ not-between-punctuation@/WT wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"two texts and an unknown child", wp + wt + wt + wp + bad, "undecided wrong-type@/Bad", "fail children-unknown@ second-warichu-text@/WT[2] wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"unknown child between two texts", wp + wt + bad + wt + wp, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"unknown closing punctuation", wp + wt + bad, "undecided wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad", "undecided children-unknown@ wrong-type@/Bad"},
		{"punctuation twice", "10 0 R " + wt + "10 0 R", "pass", "undecided children-unknown@", "undecided children-unknown@"},
	} {
		for _, r := range []struct {
			name  string
			judge ruleFunc
			want  string
		}{{"Warichu", Warichu, tt.warichu}, {"WT", WarichuText, tt.wt}, {"WP", WarichuPunctuation, tt.wp}} {
			if got := strings.ReplaceAll(summary(run(t, r.judge, warichuOf(tt.kids))), "@/P/Warichu", "@"); got != r.want {
				t.Errorf("%s, rule for %s: got %q, want %q", tt.name, r.name, got, r.want)
			}
		}
	}
}

// A Ruby or Warichu fails exactly when nothing that uacheck does not know could make it
// right. Every short sequence is compared with all that are right, where an element of
// unknown type (?) can be any parts.
func TestWhatIsCertain(t *testing.T) {
	var groups []string // each WT is between two WP, and each WP is beside a WT
	for n := range 12 {
		for bits := range 1 << n {
			word := []byte("." + strings.Repeat("P", n) + ".")
			right := true
			for i := range n {
				word[i+1] = "PT"[bits>>i&1]
			}
			for i := 1; i <= n; i++ {
				before, after := word[i-1], word[i+1]
				right = right && (word[i] == 'T' && before == 'P' && after == 'P' || word[i] == 'P' && (before == 'T' || after == 'T'))
			}
			if right {
				groups = append(groups, string(word[1:n+1]))
			}
		}
	}
	for _, tt := range []struct {
		name  string
		parts map[rune]string
		right []string
		rules []ruleFunc
	}{
		{"Ruby", map[rune]string{'B': rb, 'T': rt, 'P': rp, '?': bad}, []string{"BT", "BPTP"}, []ruleFunc{Ruby, BaseText, AnnotationText, RubyPunctuation}},
		{"Warichu", map[rune]string{'T': wt, 'P': wp, '?': bad}, groups, []ruleFunc{Warichu, WarichuText, WarichuPunctuation}},
	} {
		words := []string{""}
		for length := 0; length <= 5; length++ {
			var longer []string
			for _, word := range words {
				pattern := regexp.MustCompile("^" + strings.ReplaceAll(word, "?", ".*") + "$")
				possible := slices.ContainsFunc(tt.right, pattern.MatchString)
				var kids []string
				for _, part := range word {
					kids = append(kids, tt.parts[part])
				}
				half := len(kids) / 2
				for _, layout := range []string{strings.Join(kids, ""), group(kids[:half]...) + group(group(kids[half:]...))} {
					doc, failed, undecided := open(t, p(element(tt.name, layout))), false, false
					for _, judge := range tt.rules {
						outcome := apply(t, judge, doc).Outcome
						failed, undecided = failed || outcome == rule.OutcomeFail, undecided || outcome == rule.OutcomeUndecided
					}
					if failed == possible {
						t.Errorf("%s %q: failed %v, but it can be right: %v", tt.name, word, failed, possible)
					}
					// A Ruby has two RP at most, whatever else is in it.
					if excess := strings.Count(word, "P") - 2; tt.name == "Ruby" {
						if got := apply(t, RubyPunctuation, doc).Counts.Failed; got < excess {
							t.Errorf("%q: %d of %d excess RP failed", word, got, excess)
						}
					}
					if strings.Contains(word, "?") && !failed && !undecided {
						t.Errorf("%s %q passed", tt.name, word)
					}
				}
				for part := range tt.parts {
					longer = append(longer, word+string(part))
				}
			}
			words = longer
		}
	}
}

// A part outside its assembly fails wherever it is.
func TestPartOutside(t *testing.T) {
	for _, tt := range []struct {
		judge            ruleFunc
		name, other, ref string
		code             string
	}{
		{BaseText, "RB", "Warichu", "7 0 R", "not-in-ruby"},
		{AnnotationText, "RT", "Warichu", "8 0 R", "not-in-ruby"},
		{RubyPunctuation, "RP", "Warichu", "9 0 R", "not-in-ruby"},
		{WarichuPunctuation, "WP", "Ruby", "10 0 R", "not-in-warichu"},
		{WarichuText, "WT", "Ruby", "11 0 R", "not-in-warichu"},
	} {
		e := element(tt.name)
		check(t, tt.judge, []sample{
			{"top", e, "fail " + tt.code + "@/" + tt.name},
			{"grouped at the top", group(e), "fail " + tt.code + "@/NonStruct/" + tt.name},
			{"paragraph", p(e), "fail " + tt.code + "@/P/" + tt.name},
			{"no standard type", element("Mine", e), "fail " + tt.code + "@/Mine/" + tt.name},
			{"other assembly", p(element(tt.other, e)), "fail " + tt.code + "@/P/" + tt.other + "/" + tt.name},
			{"outside and a lost element", p(e, lost), "fail " + tt.code + "@/P/" + tt.name + " object-unreadable@/P"},
			{"private", element("Private", e), "not_applicable"},
			{"below an unknown type", element("Bad", e), "undecided wrong-type@/Bad"},
			{"two parents", p(tt.ref) + p(tt.ref), "fail " + tt.code + "@/P/" + tt.name + " kid-shared@/P/" + tt.name},
			{"none", p(), "not_applicable"},
		})
	}
	check(t, BaseText, []sample{
		{"in two rubies", rubyOf("7 0 R", rt) + rubyOf("7 0 R", rt), "undecided kid-shared@/P/Ruby/RB"},
	})
}

// Ruby and Warichu suit the same parents.
func TestPlacement(t *testing.T) {
	for _, tt := range []struct {
		judge      ruleFunc
		name, kids string
	}{{Ruby, "Ruby", rb + rt}, {Warichu, "Warichu", wp + wt + wp}} {
		in := func(parent, entries string) string { return element(parent, element(tt.name+" "+entries, tt.kids)) }
		at := func(parent string) string { return "@/" + parent + "/" + tt.name }
		placed := func(value string) string { return "/A << /O /Layout /Placement " + value + " >>" }
		check(t, tt.judge, []sample{
			{"top", element(tt.name, tt.kids), "warn element-at-top-level@/" + tt.name},
			{"grouped at the top", group(element(tt.name, tt.kids)), "warn element-at-top-level@/NonStruct/" + tt.name},
			{"in Warichu", p(in("Warichu", "")), "undecided parent-may-not-suit@/P/Warichu/" + tt.name},
			{"grouped in a row", element("TR", group(element(tt.name, tt.kids))), "fail parent-not-suitable@/TR/NonStruct/" + tt.name},
			{"in a row with unknown Placement", in("TR", placed("7")), "fail parent-not-suitable" + at("TR")},
			{"in private", element("Private", in("TR", "")), "not_applicable"},
			{"none", p(), "not_applicable"},
			{"below an unknown type", element("Bad", in("TR", "")), "undecided wrong-type@/Bad"},
			{"by its class", in("Sect", "/C /Block"), "pass"},
			{"its own Placement wins over the class", in("Sect", "/C /Block "+placed("/Inline")), "warn inline-among-blocks" + at("Sect")},
			{"in a deep heading", in("H7", placed("/Block")), "warn block-in-line" + at("H7")},
			{"in a mapped element", in("Remark", placed("/Block")), "warn block-in-line" + at("Remark")},
		})
		for _, parent := range []string{"Table", "THead", "TBody", "TFoot", "TR", "L", "TOC"} {
			check(t, tt.judge, []sample{{parent, in(parent, placed("/Block")), "fail parent-not-suitable" + at(parent)}})
		}
		for _, parent := range []string{"Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "Index"} {
			check(t, tt.judge, []sample{
				{parent, in(parent, ""), "warn inline-among-blocks" + at(parent)},
				{parent + " inline", in(parent, placed("/Inline")), "warn inline-among-blocks" + at(parent)},
			})
		}
		for _, parent := range []string{"P", "H", "H1", "Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot"} {
			check(t, tt.judge, []sample{
				{parent, in(parent, "") + in(parent, placed("/Inline")), "pass"},
				{parent + " block", in(parent, placed("/Block")), "warn block-in-line" + at(parent)},
			})
		}
		for _, parent := range []string{"Sect", "P"} {
			for _, floating := range []string{"/Before", "/Start", "/End"} {
				check(t, tt.judge, []sample{{parent + floating, in(parent, placed(floating)), "pass"}})
			}
			for _, unknown := range []string{"/A 13 0 R", placed("/Mine"), placed("1"), placed("13 0 R")} {
				check(t, tt.judge, []sample{{parent + unknown, in(parent, unknown), "undecided placement-unknown" + at(parent)}})
			}
		}
		// An inline element that is a block itself may hold blocks. A paragraph or heading
		// has a line of text in any case.
		for _, parent := range []string{"Span", "Note", "Quote", "Remark"} {
			around := func(entries, own string) string {
				return element(parent+" "+entries, element(tt.name+" "+own, tt.kids))
			}
			for _, value := range []string{"/Block", "/Before", "/Start", "/End"} {
				check(t, tt.judge, []sample{
					{parent + value, around(placed(value), "") + around(placed(value), placed("/Block")) + around(placed(value), placed("/End")) + around(placed(value), placed("/Mine")), "pass"},
				})
			}
			for _, unknown := range []string{"/A 13 0 R", placed("/Mine"), placed("1")} {
				check(t, tt.judge, []sample{
					{parent + unknown + " with a block", around(unknown, placed("/Block")), "undecided parent-placement-unknown" + at(parent)},
					{parent + unknown + " with another", around(unknown, "") + around(unknown, placed("/Start")), "pass"},
					{parent + unknown + " with an unknown", around(unknown, placed("/Mine")), "undecided placement-unknown" + at(parent)},
				})
			}
			check(t, tt.judge, []sample{
				{parent + " by its class", around("/C /Block", placed("/Block")), "pass"},
				{parent + " inline", around(placed("/Inline"), placed("/Block")), "warn block-in-line" + at(parent)},
			})
		}
		for _, parent := range []string{"P", "H", "H2", "H7"} {
			for _, value := range []string{"/Block", "/Start", "/Inline", "/Mine"} {
				check(t, tt.judge, []sample{{parent + value, element(parent+" "+placed(value), element(tt.name+" "+placed("/Block"), tt.kids)), "warn block-in-line" + at(parent)}})
			}
		}
		// Where both are right, the Placement does not matter.
		for _, parent := range []string{"TD", "LI", "LBody", "TOCI", "Figure", "Mine"} {
			check(t, tt.judge, []sample{{parent, in(parent, "") + in(parent, placed("/Mine")), "pass"}})
		}
	}
	check(t, Warichu, []sample{
		{"in Ruby", p(element("Ruby", element("Warichu"))), "fail parent-not-suitable@/P/Ruby/Warichu"},
		{"in the parts of Ruby", rubyOf(element("RB", element("Warichu")), element("RT", element("Warichu"))), "pass"},
	})
	check(t, Ruby, []sample{
		{"in Ruby", rubyOf(rb, rt, "12 0 R"), "fail parent-not-suitable@/P/Ruby/Ruby"},
		{"in two places", p("12 0 R") + p("12 0 R"), "undecided kid-shared@/P/Ruby"},
		{"wrong place and wrong parts", element("TR", element("Ruby", rb)), "fail parent-not-suitable@/TR/Ruby no-annotation-text@/TR/Ruby"},
		{"in a line and without a part", element("Sect", element("Ruby", rt)), "fail inline-among-blocks@/Sect/Ruby no-base-text@/Sect/Ruby"},
	})
}

func TestContent(t *testing.T) {
	const page = " /Pg 5 0 R"
	note := "<< /Type /OBJR /Obj 14 0 R /Pg 5 0 R >> "
	check(t, Ruby, []sample{
		{"in the parts", rubyOf(element("RB"+page, "0"), element("RT"+page, "3")), "pass"},
		{"text", p(element("Ruby"+page, "0", rb, rt)), "fail content-outside-parts@/P/Ruby"},
		{"annotation", rubyOf(rb, rt, note), "fail content-outside-parts@/P/Ruby"},
		{"drawing", p(element("Ruby"+page, rb, rt, "2")), "undecided drawing-outside-parts@/P/Ruby"},
		{"blank", p(element("Ruby"+page, rb, "1 ", rt)), "pass"},
		{"text on no page", rubyOf(rb, rt, "0"), "undecided content-not-read@/P/Ruby"},
		{"damaged reference", rubyOf(rb, rt, "-1"), "undecided content-not-read@/P/Ruby"},
		{"damaged reference in a group", rubyOf(rb, group(rt, "(x)")), "undecided content-not-read@/P/Ruby/NonStruct"},
		{"text in a group", rubyOf(rb, element("NonStruct"+page, "0", rt)), "fail content-outside-parts@/P/Ruby/NonStruct"},
		{"text in a private element", rubyOf(rb, element("Private"+page, "0"), rt), "pass"},
		// The text may be the part that is missing, so there is one finding.
		{"only text", p(element("Ruby"+page, "0")), "fail no-base-and-annotation-text@/P/Ruby"},
		{"text for the base text", p(element("Ruby"+page, "0", rt)), "fail no-base-text@/P/Ruby"},
		{"missing part and unread content", rubyOf(rb, "0"), "fail no-annotation-text@/P/Ruby content-not-read@/P/Ruby"},
		{"text and a lost child", p(element("Ruby"+page, "0", rb, rt, lost)), "fail content-outside-parts@/P/Ruby object-unreadable@/P/Ruby"},
		{"another element and text", p(element("Ruby"+page, rb, rt, span, "0")), "fail content-outside-parts@/P/Ruby child-not-allowed@/P/Ruby/Span"},
		// No finding says that a part is missing here, so the text keeps its own.
		{"another element for a part and text", p(element("Ruby"+page, rb, span, "0")), "fail content-outside-parts@/P/Ruby child-not-allowed@/P/Ruby/Span"},
		{"only another element and text", p(element("Ruby"+page, span, "0")), "fail no-base-and-annotation-text@/P/Ruby child-not-allowed@/P/Ruby/Span"},
		{"only another element and unread content", rubyOf(span, "-1"), "fail no-base-and-annotation-text@/P/Ruby content-not-read@/P/Ruby child-not-allowed@/P/Ruby/Span"},
		{"another element for a part and drawing", p(element("Ruby"+page, rb, span, "2")), "fail drawing-outside-parts@/P/Ruby child-not-allowed@/P/Ruby/Span"},
		{"missing part and drawing", p(element("Ruby"+page, rb, "2")), "fail no-annotation-text@/P/Ruby"},
	})
	check(t, Warichu, []sample{
		{"only text", p(element("Warichu"+page, "0")), "pass"},
		{"only unread content", warichuOf("0"), "pass"},
		{"text beside the group", p(element("Warichu"+page, "0", wp, wt, wp)), "undecided content-outside-parts@/P/Warichu"},
		{"drawing beside the group", p(element("Warichu"+page, "2", wp, wt, wp)), "undecided content-outside-parts@/P/Warichu"},
		{"blank beside the group", p(element("Warichu"+page, "1", wp, wt, wp)), "pass"},
		{"unread beside the group", warichuOf(wp, wt, wp, "0"), "undecided content-not-read@/P/Warichu"},
		{"text for the WT", p(element("Warichu"+page, wp, "0", wp)), "fail no-warichu-text@/P/Warichu"},
	})
}

// One element counts once, and what is in it is judged apart.
func TestCounts(t *testing.T) {
	for _, tt := range []struct {
		name  string
		judge ruleFunc
		kids  string
		want  rule.Counts
	}{
		{"ruby in the wrong place without a part", Ruby, element("TR", element("Ruby", rb)), rule.Counts{Failed: 1}},
		{"ruby with another element for a part", Ruby, rubyOf(rb, span), rule.Counts{Failed: 1}},
		{"ruby with a lost part", Ruby, rubyOf(rb, lost), rule.Counts{}},
		{"ruby with text", Ruby, p(element("Ruby /Pg 5 0 R", rb, rt, "0")), rule.Counts{Failed: 1}},
		{"ruby with only another element", Ruby, rubyOf(span), rule.Counts{Failed: 2}},
		{"ruby with another element for a part and text", Ruby, p(element("Ruby /Pg 5 0 R", rb, span, "0")), rule.Counts{Failed: 2}},
		{"one punctuation too many", RubyPunctuation, rubyOf(rb, rp, rt, rp, rt, rp), rule.Counts{Passed: 2, Failed: 1}},
		{"two of three base texts", BaseText, rubyOf(rb, rb, rb, rt), rule.Counts{Passed: 1, Failed: 2}},
		{"paired punctuation", RubyPunctuation, rubyOf(rb, rp, rt, rp), rule.Counts{Passed: 2}},
		{"punctuation without a text", RubyPunctuation, rubyOf(rb, rp, rp), rule.Counts{}},
		{"misplaced punctuation", RubyPunctuation, rubyOf(rb, rp, rp, rt), rule.Counts{Failed: 1}},
		{"warichu text in two groups", WarichuText, warichuOf(wp, wt, wp, wp, wt, wp), rule.Counts{Passed: 1}},
		{"warichu in the wrong place without a text", Warichu, element("TR", element("Warichu", wp)), rule.Counts{Failed: 1}},
	} {
		if got := run(t, tt.judge, tt.kids).Counts; got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// A finding leads to the element that is wrong, or to the content that is. Its ID stays the
// same when something else is added to the page.
func TestLocation(t *testing.T) {
	const base = "<< /S /RB /Pg 5 0 R /K 0 >> "
	for _, tt := range []struct {
		name, want string
		judge      ruleFunc
		kids       string
	}{
		{"part", "second-base-text /P[1]/Ruby[1]/RB[2] page 1 [3] sea", BaseText, rubyOf(rb, "<< /S /RB /Pg 5 0 R /K 3 >>", rt)},
		{"missing part", "no-annotation-text /P[1]/Ruby[1] page 1 [] umi", Ruby, rubyOf(base)},
		{"other element", "child-not-allowed /P[1]/Ruby[1]/Span[1] page 1 [3] sea", Ruby, rubyOf(base, "<< /S /Span /Pg 5 0 R /K 3 >>")},
		{"content", "content-outside-parts /P[1]/Ruby[1] page 1 [3] sea", Ruby, p(element("Ruby /Pg 5 0 R", base, rt, "1 3"))},
		{"excess punctuation", "too-much-punctuation /P[1]/Ruby[1]/RP[3] page 1 [3] sea", RubyPunctuation, rubyOf(base, rp, rt, rp, rt, "<< /S /RP /Pg 5 0 R /K 3 >>")},
	} {
		var ids []string
		for _, more := range []string{"", element("Sect", rubyOf(rb, rt))} {
			result := run(t, tt.judge, tt.kids+more)
			if len(result.Findings) != 1 {
				t.Fatalf("%s: got %+v", tt.name, result.Findings)
			}
			f := result.Findings[0]
			l := f.Location
			if got := fmt.Sprintf("%s %s page %d %v %s", f.Code, l.StructPath, l.Page, l.MCIDs, l.Text); got != tt.want {
				t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
			}
			ids = append(ids, f.ID)
		}
		if ids[0] == "" || ids[0] != ids[1] {
			t.Errorf("%s: the ID changed: %q", tt.name, ids)
		}
	}
}

// Another element for a part and text beside the parts are two mistakes: a new tag for the
// element leaves the text where it is.
func TestContentBesideAnotherElement(t *testing.T) {
	const page = "Ruby /Pg 5 0 R"
	result := run(t, Ruby, p(element(page, rb, span, "3")))
	var got []string
	for _, f := range result.Findings {
		l := f.Location
		got = append(got, fmt.Sprintf("%s %s page %d %v %s", f.Code, l.StructPath, l.Page, l.MCIDs, l.Text))
	}
	if want := []string{"content-outside-parts /P[1]/Ruby[1] page 1 [3] sea", "child-not-allowed /P[1]/Ruby[1]/Span[1] page 0 [] "}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	check(t, Ruby, []sample{
		{"new tag", p(element(page, rb, rt, "3")), "fail content-outside-parts@/P/Ruby"},
		{"text in its part", p(element(page, rb, element("RT /Pg 5 0 R", "3"))), "pass"},
	})
}

func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	page := func(kids string) *facts.Document {
		doc, err := facts.Open(t.Context(), pdftest.Tagged("/K "+kids, []string{"/P << /MCID 0 >> BDC EMC"}))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	doc := page(rubyOf(rb, rt))
	for _, judge := range []ruleFunc{Ruby, BaseText, AnnotationText, RubyPunctuation, Warichu, WarichuText, WarichuPunctuation} {
		if _, err := judge(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	}
	// The tree is read, but the content is not yet.
	for _, tt := range []struct {
		judge ruleFunc
		kids  string
	}{{Ruby, p(element("Ruby /Pg 5 0 R", rb, rt, "0"))}, {Warichu, p(element("Warichu /Pg 5 0 R", wp, wt, wp, "0"))}} {
		doc := page(tt.kids)
		if _, err := doc.Tree(t.Context()); err != nil {
			t.Fatal(err)
		}
		if result, err := tt.judge(ctx, doc); !errors.Is(err, context.Canceled) {
			t.Errorf("got %+v, %v", result, err)
		}
	}
}
