package pdftest

import "strings"

// escapeFixtureNames changes only known names in authored dictionary prefixes.
// It is not a general PDF rewriter and must never receive stream payload bytes.
func escapeFixtureNames(s string) string {
	return strings.NewReplacer(
		"/Type", "/Ty#70e", "/Subtype", "/Subt#79pe", "/XML", "/X#4dL",
		"/XRefStm", "/X#52efStm", "/XRef", "/X#52ef", "/ObjStm", "/Obj#53tm",
		"/Filter", "/Filt#65r", "/FlateDecode", "/Flate#44ecode",
		"/Linearized", "/Lineari#7aed", "/Length", "/Lengt#68",
		"/L ", "/#4c ", "/H ", "/#48 ", "/O ", "/#4f ",
		"/E ", "/#45 ", "/N ", "/#4e ", "/T ", "/#54 ",
		"/W ", "/#57 ", "/Index", "/Inde#78", "/Size", "/Siz#65",
		"/Root", "/Roo#74", "/Info", "/Inf#6f", "/Prev", "/Pre#76",
		"/Pages", "/Pag#65s", "/Page", "/Pag#65", "/Title", "/Titl#65",
	).Replace(s)
}
