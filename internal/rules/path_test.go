package rules

import "testing"

func TestIsPathOrFileName(t *testing.T) {
	for value, want := range map[string]bool{
		`C:\tmp\invoice`: true, `c:\x`: true, `Z:\/`: true, `1:\x`: false, `C:/x`: false, `C: x`: false, `C:`: false,
		"file:///tmp/a.pdf": true, "file:/x": true, "file:////x": true, "file:x": false, "file:": false,
		`\\server\share`: true, `\\x`: true,
		"Report.pdf": true, ".pdf": true, "x.pdfx": true, "x.PDFX": true, "x.pdf1": true, "report.123": true,
		"x.pdf12": false, "report.pd": false, "report.": false, "x.pd f": false,
		"Annual Report.pdf": false, "a b.pdf": false, "a\u00a0b.pdf": false, "Annual Report 2026": false,
		"  report.pdf\r\n": true, "\u00a0report.pdf\u3000": true, "report.pdf\ufffd": true, "": false, " \t": false,
	} {
		if got := IsPathOrFileName(value); got != want {
			t.Errorf("IsPathOrFileName(%q) = %t, want %t", value, got, want)
		}
	}
}
