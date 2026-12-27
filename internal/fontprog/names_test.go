package fontprog

import "testing"

func TestStandardLatinNames(t *testing.T) {
	if len(latinNames) != 229 { // the characters of ISO 32000-1, Annex D.2
		t.Errorf("%d names", len(latinNames))
	}
	for name, want := range map[string]bool{
		"space": true, "A": true, "zcaron": true, "Euro": true, "Lslash": true, "fi": true, "minus": true,
		"": false, ".notdef": false, "exclamsmall": false, "ff": false, "Acyrillic": false, "alpha": false, "Semibold": false, "euro": false,
	} {
		if IsStandardLatin(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	for code, name := range standardEncoding {
		if name != NotdefName && !IsStandardLatin(name) {
			t.Errorf("%d: %s", code, name)
		}
	}
}
