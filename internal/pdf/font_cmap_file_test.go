package pdf

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/pdftest"
)

// cmapText is a CMap file with these definitions, and more text after endcmap.
func cmapText(definitions, after string) string {
	return "%!PS-Adobe-3.0 Resource-CMap\r%%Title: (/WMode 5 def /Other usecmap)\r/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo 3 dict dup begin /Registry (Adobe) def /Ordering (Identity) def /Supplement 0 def end def\n/CMapName /Sample def /CMapVersion 1.002 def\n" +
		definitions + "\n1 begincodespacerange <0000> <FFFF> endcodespacerange\n1 begincidrange <0000> <00FF> 0 endcidrange\n" +
		"endcmap\n" + after + "\nCMapName currentdict /CMap defineresource pop end end\n"
}

func TestScanCMapFile(t *testing.T) {
	const none, unknown = "none", "unknown"
	for _, tt := range []struct {
		name, data  string
		wmode, uses string
	}{
		{"neither", cmapText("", ""), none, none},
		{"horizontal", cmapText("/WMode 0 def", ""), "0", none},
		{"vertical", cmapText("/WMode 1 def", "\n%%EOF"), "1", none},
		{"another number", cmapText("/WMode -7 def", ""), "-7", none},
		{"same number twice", cmapText("/WMode 1 def /WMode 1 def", ""), "1", none},
		{"two numbers", cmapText("/WMode 1 def /WMode 0 def", ""), unknown, none},
		{"no integer", cmapText("/WMode 1.0 def", ""), unknown, none},
		{"without a slash", cmapText("WMode 0 def", ""), unknown, unknown},
		{"calculated", cmapText("/WMode 1 dup pop def", ""), unknown, none},
		{"in a procedure", cmapText("{ /WMode 1 def /H usecmap } pop", ""), unknown, unknown},
		{"in a dictionary", cmapText("/Other << /WMode 1 >> def", ""), unknown, none},
		{"in another dictionary", cmapText("/Other 3 dict dup begin /WMode 1 def end def", ""), unknown, none},
		{"both", cmapText("/WMode 1 def /Other 3 dict dup begin /WMode 0 def end def", ""), unknown, none},
		{"in a string", cmapText("/Notice (/WMode 1 def /H usecmap \\) \\() def", ""), none, none},
		{"in a comment", cmapText("% /WMode 1 def /H usecmap", ""), none, none},
		{"name as a value", cmapText("/Other /WMode def", ""), unknown, none},
		{"after the end", cmapText("", "/WMode 1 def"), unknown, none},
		{"before the beginning", "/WMode 1 def " + cmapText("", ""), unknown, none},
		{"other words after the end", cmapText("/WMode 1 def", "foo bar"), unknown, unknown},
		{"mistake after the end", cmapText("/WMode 1 def", ")"), unknown, unknown},
		{"anything after the CMap is defined", cmapText("/WMode 1 def", "") + "/WMode 0 def (WMode) cvn 0 def /Other usecmap )", "1", none},
		{"another resource after the end", cmapText("/WMode 1 def", "currentdict /Font defineresource") + "/WMode 0 def", "1", none},
		{"another resource, not the CMap", strings.Replace(cmapText("/WMode 1 def", "/WMode 0 def"), "/CMap defineresource", "/Font defineresource", 1), unknown, unknown},

		// These define another WMode than the plain definition does.
		{"plain and calculated name", cmapText("/WMode 0 def (WMode) cvn 1 def", ""), unknown, unknown},
		{"calculated and plain name", cmapText("(WMode) cvn 1 def /WMode 0 def", ""), unknown, unknown},
		{"calculated name after the end", cmapText("/WMode 0 def", "(WMode) cvn 1 def"), unknown, unknown},
		{"string for a name", cmapText("/WMode 0 def (W\\115ode) 1 def", ""), unknown, none},
		{"hexadecimal string for a name", cmapText("/WMode 0 def <574D6F6465> 1 def", ""), unknown, none},
		{"value of CMapName for a name", cmapText("/CMapName /WMode def /WMode 0 def CMapName 1 def", ""), unknown, unknown},
		{"value of another entry for a name", cmapText("/WMode 0 def /pop /WMode def pop 1 def", ""), unknown, unknown},
		{"another dictionary", cmapText("/WMode 0 def end 1 dict begin", ""), unknown, unknown},
		{"another meaning of def", cmapText("/WMode 0 def /def null def /WMode 0 def", ""), unknown, unknown},

		// The value of CMapName is a name and nothing else.
		{"named like the entry", cmapText("/CMapName /WMode def /WMode 0 def", ""), "0", none},
		{"named like the entry, which is not there", cmapText("/CMapName /WMode def", ""), none, none},
		{"named like the operator", cmapText("/CMapName /usecmap def", ""), none, none},
		{"named like the operator, other CMap", cmapText("/CMapName /usecmap def /H usecmap", ""), none, "H"},
		{"named like def", cmapText("/CMapName /def def /WMode 1 def", ""), "1", none},

		{"other CMap", cmapText("/H usecmap /WMode 1 def", ""), "1", "H"},
		{"same CMap twice", cmapText("/H usecmap /H usecmap", ""), none, "H"},
		{"two CMaps", cmapText("/H usecmap /Other-H usecmap", ""), none, "H Other-H"},
		{"number sign in the name", cmapText("/A#42 usecmap", ""), none, "A#42"},
		{"value of a name", cmapText("//H usecmap", ""), unknown, unknown},
		{"string", cmapText("(H) usecmap", ""), none, unknown},
		{"no name", cmapText("usecmap", ""), none, unknown},
		{"name of the operator", cmapText("/H /usecmap def", ""), unknown, unknown},
		{"known and unknown", cmapText("/H usecmap (V) usecmap", ""), none, "H unknown"},

		// Another meaning of the operator, or another operand, leaves no reference that is
		// certain. One before that stays.
		{"operator redefined", cmapText("/usecmap /pop load def /Other usecmap", ""), unknown, unknown},
		{"operator redefined with known words", cmapText("/usecmap null def /Other usecmap", ""), unknown, unknown},
		{"operator redefined by a string", cmapText("(usecmap) null def /Other usecmap", ""), unknown, unknown},
		{"operator redefined after it", cmapText("/H usecmap /usecmap /pop load def /Other usecmap", ""), unknown, "H unknown"},
		{"operator redefined with the value of CMapName", cmapText("/CMapName /usecmap def CMapName null def /Other usecmap", ""), unknown, unknown},
		{"another meaning of def before it", cmapText("/def null def /Other usecmap", ""), unknown, unknown},
		{"unknown operator before it", cmapText("foo /Other usecmap", ""), unknown, unknown},
		{"other operand", cmapText("/Other /H exch pop usecmap", ""), unknown, unknown},
		{"operators of another resource", cmapText("/Private /ProcSet findresource begin /Other usecmap", ""), unknown, unknown},
		{"put together", cmapText("/Other 7 string dup 0 (use) putinterval dup 3 (cmap) putinterval cvn cvx exec", ""), unknown, unknown},

		// An entry that ends with def between << and >> is defined, but not in that dictionary.
		{"def in a dictionary", cmapText("/CIDSystemInfo << /Registry (A) def /Ordering (B) def /Supplement 0 def >> def /WMode 1 def /H usecmap", ""), "1", "H"},
		{"def of the WMode in a dictionary", cmapText("/CIDSystemInfo << /WMode 1 def >> def", ""), unknown, none},
		{"def of an operator in a dictionary", cmapText("/CIDSystemInfo << /usecmap 1 def >> def /Other usecmap", ""), unknown, unknown},
		{"def without a value in a dictionary", cmapText("/CIDSystemInfo << (B) def >> def", ""), unknown, unknown},
		{"def in a procedure", cmapText("{ /Registry (A) def } pop", ""), unknown, unknown},
		{"def in an array", cmapText("[ /Registry (A) def ] pop", ""), unknown, unknown},
		{"def in a procedure in a dictionary", cmapText("<< /A { /Registry (A) def } >> pop", ""), unknown, unknown},
		{"other operator in a dictionary", cmapText("/CIDSystemInfo << /Registry (A) pop >> def", ""), unknown, unknown},

		// A form feed ends a comment in PostScript only.
		{"form feed in a comment", cmapText("% x\f/WMode 1 def\n", ""), unknown, unknown},
		{"form feed in a comment, carriage return", cmapText("% x\f/H usecmap\r", ""), unknown, unknown},
		{"form feed in a later comment", cmapText("% x\n % y \f /H usecmap\n", ""), unknown, unknown},
		{"form feed in a comment after both", cmapText("/WMode 1 def /H usecmap % x\ffoo\n", ""), unknown, "H unknown"},
		{"form feed at the end of a comment", cmapText("/WMode 1 def % x\f \f\n/H usecmap", ""), "1", "H"},
		{"form feed for a space", cmapText("\f/WMode\f1\fdef\f% /WMode 0 def\n", ""), "1", none},
		{"form feed in a string", cmapText("/Notice (% x\f/WMode 1 def) def", ""), none, none},
		{"form feed in a comment after the CMap", cmapText("/WMode 1 def", "") + "% x\f/WMode 0 def", "1", none},

		// A string is a key too. In a mapping it is a code or text.
		{"def redefined by a string", cmapText("(def) {} def /WMode 1 def /H usecmap", ""), unknown, unknown},
		{"def redefined by a hexadecimal string", cmapText("<646566> {} def /WMode 1 def", ""), unknown, unknown},
		{"operator redefined by a string after it", cmapText("/H usecmap (usecmap) {} def /Other usecmap", ""), unknown, "H unknown"},
		{"mapping with text like operators", cmapText("/WMode 1 def /H usecmap 2 beginbfchar <656E64> (def) (pop) <646566> endbfchar 1 begincidrange (end) (end) 1 endcidrange", ""), "1", "H"},
		{"string after a mapping", cmapText("1 beginbfchar <41> (def) endbfchar (def) {} def /WMode 1 def", ""), unknown, unknown},
		{"definition in a mapping", cmapText("1 beginbfchar (def) {} def /WMode 1 def endbfchar", ""), unknown, unknown},

		{"closing bracket first", cmapText("/WMode 1 def ] { /Other usecmap } [", ""), unknown, unknown},
		{"closing dictionary first", cmapText("/WMode 1 def >> { /Other usecmap } <<", ""), unknown, unknown},
		{"closing bracket after both", cmapText("/WMode 1 def /H usecmap ] [", ""), unknown, "H unknown"},
		{"closing bracket of another kind", cmapText("{ ] /WMode 1 def /Other usecmap [ }", ""), unknown, unknown},
		{"brackets in order", cmapText("/A [ 1 2 ] def /B << /C [ 1 ] >> def /D { } def /WMode 1 def /H usecmap", ""), "1", "H"},

		{"operator of its own", cmapText("/WMode 1 def /H usecmap foo", ""), unknown, "H unknown"},
		{"operator of its own, neither", cmapText("foo", ""), unknown, unknown},
		{"block of its own", cmapText("beginfoo endfoo", ""), unknown, unknown},
		{"begun twice", cmapText("begincmap", ""), unknown, unknown},
		{"no end", strings.Replace(cmapText("/WMode 1 def /H usecmap", ""), "endcmap", "", 1), "1", "H unknown"},
		{"no end, neither", strings.Replace(cmapText("", ""), "endcmap", "", 1), unknown, unknown},
		{"mistake after it", cmapText("/WMode 1 def /H usecmap )", ""), unknown, "H unknown"},
		{"mistake before it", cmapText(") /WMode 1 def /H usecmap", ""), unknown, unknown},
	} {
		f := scanCMapFile([]byte(tt.data), func(int) bool { return true })
		wmode := none
		if !f.WModeKnown {
			wmode = unknown
		} else if f.WMode != nil {
			wmode = strconv.FormatInt(*f.WMode, 10)
		}
		uses := slices.Clone(f.Uses)
		if !f.UsesKnown {
			uses = append(uses, unknown)
		} else if len(uses) == 0 {
			uses = append(uses, none)
		}
		if !f.Begins || f.Name != "Sample" && tt.name != "mistake before it" && !strings.Contains(tt.data, "/CMapName /") || wmode != tt.wmode || strings.Join(uses, " ") != tt.uses {
			t.Errorf("%s: WMode %s, uses %q: %+v", tt.name, wmode, uses, f)
		}
	}
}

// The lexer of page content keeps to PDF, where a form feed does not end a comment.
func TestCommentWithFormFeed(t *testing.T) {
	l := contentLexer{data: []byte("% x\fBT\nET"), charge: func(int) bool { return true }}
	if !l.space() || l.word() != "ET" {
		t.Errorf("the comment ends at %d", l.pos)
	}
}

func TestUnclearComment(t *testing.T) {
	for space, want := range map[string]bool{
		"": false, "\f \f": false, "\f%x\n": false, "%x\n\f": false, "%x\r\f %y": false,
		"%x\f": false, "%x\f\f \t\x00\f": false, "%x\f\n%y": false, "%x\f\r\n \f": false,
		"%x\fy": true, "%\f\f\fy": true, "%x\f \t\x00y\n": true, "%x\f%y": true, "\f%x\n%y\fz": true, "%x\r%y\fz\r": true, "%x%\fy": true,
	} {
		if got := unclearComment([]byte(space)); got != want {
			t.Errorf("%q: %v", space, got)
		}
	}
	// A CMap can have very many comments.
	many := []byte(strings.Repeat("%\n", 1<<16) + "% x\f/WMode 1 def\n")
	if n := testing.AllocsPerRun(5, func() { unclearComment(many) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// A name that something may change, or that is given twice, is not certain.
func TestScanCMapName(t *testing.T) {
	for data, want := range map[string]string{
		"begincmap /CMapName /A def endcmap":                                                  "A",
		"begincmap /CMapName /CMapName def endcmap CMapName currentdict /CMap defineresource": "CMapName",
		"begincmap /CMapName /A def /CMapName /A def endcmap":                                 "A",
		"begincmap endcmap": "",
		"begincmap /CMapName /A def /CMapName /B def endcmap":    "unknown",
		"begincmap /CMapName (A) def endcmap":                    "unknown",
		"begincmap /CMapName /A def (CMapName) /B def endcmap":   "unknown",
		"begincmap /CMapName /A def /CMapName dup cvs endcmap":   "unknown",
		"begincmap /CMapName /A def":                             "unknown",
		"/CMapName /A def begincmap /CMapName /A def endcmap":    "unknown",
		"begincmap 1 dict begin /CMapName /A def end endcmap":    "unknown",
		"begincmap /CMapName /A def endcmap (CMapName) /B def )": "unknown",
	} {
		f := scanCMapFile([]byte(data), func(int) bool { return true })
		got := f.Name
		if !f.NameKnown {
			got = "unknown"
		}
		if got != want {
			t.Errorf("%s: %q, want %q", data, got, want)
		}
	}
}

// Without begincmap the data is no CMap file. That is certain only when all of it was read.
func TestScanOtherData(t *testing.T) {
	for data, complete := range map[string]bool{
		"": true, " \n% begincmap": true, "BT /F 9 Tf (begincmap) Tj ET": true, "/begincmap": true,
		")": false, "<GG> begincmap": false, "(begincmap": false, "\x00\x01\x02 {": true,
	} {
		if f := scanCMapFile([]byte(data), func(int) bool { return true }); f.Begins || f.Complete != complete {
			t.Errorf("%q: %+v", data, f)
		}
	}
}

// What is read before the steps end counts, and what follows is unknown.
func TestScanCMapFileSteps(t *testing.T) {
	data := []byte(cmapText("/WMode 1 def /H usecmap", ""))
	last := 0
	for steps := range 200 {
		left := steps
		f := scanCMapFile(data, func(int) bool { left--; return left >= 0 })
		found := len(f.Uses)
		if f.WMode != nil {
			found++
		}
		if found < last || f.WModeKnown != f.Complete || f.UsesKnown != f.Complete || f.Complete && found != 2 {
			t.Fatalf("%d steps: %+v after %d", steps, f, last)
		}
		last = found
	}
	if last != 2 {
		t.Error("200 steps are not enough")
	}
}

func TestCMapFileOfADocument(t *testing.T) {
	for _, tt := range []struct {
		name, object string
		steps        int
		known        bool
	}{
		{"stream", pdftest.Stream("", cmapText("/WMode 1 def", "")), 1000, true},
		{"hexadecimal", pdftest.Stream("/Filter /ASCIIHexDecode", "626567696e636d6170 2f574d6f6465 20 3120646566>"), 1000, true},
		{"no steps to decode it", pdftest.Stream("", cmapText("", "")), 1, false},
		{"filter for images", pdftest.Stream("/Filter /DCTDecode", ""), 1000, false},
		{"damaged data", pdftest.Stream("/Filter /FlateDecode", "abc"), 1000, false},
		{"in another file", pdftest.Stream("/F (other)", ""), 1000, false},
		{"largest", pdftest.Stream("", cmapText("/WMode 1 def", "")+strings.Repeat(" ", maxCMapBytes-len(cmapText("/WMode 1 def", "")))), 1 << 20, true},
		{"too large", pdftest.Stream("", cmapText("/WMode 1 def", "")+strings.Repeat(" ", maxCMapBytes)), 1 << 20, false},
		{"no stream", "<< >>", 1000, false},
	} {
		doc, err := Read(t.Context(), pdftest.Serialize([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R >>", tt.object}))
		if err != nil {
			t.Fatal(err)
		}
		steps := ContentSteps{Left: tt.steps}
		f, known, err := doc.CMapFile(t.Context(), Ref{Object: 4}, &steps)
		if known != tt.known || known && (err != nil || f.WMode == nil || *f.WMode != 1) || tt.name == "no steps to decode it" && steps.Left != 0 {
			t.Errorf("%s: %v %v %+v, %d steps left", tt.name, known, err, f, steps.Left)
		}
	}
}
