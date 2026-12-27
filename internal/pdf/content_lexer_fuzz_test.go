package pdf

import "testing"

func FuzzContentLexer(f *testing.F) {
	for _, seed := range []string{"BT /F1 12 Tf [(x) -12 <0001>] TJ ET", "/P << /MCID 0 /Lang (en) >> BDC EMC", "[true false null 0 .5 /A#23B]", "(a\\\n(b)) % comment\nq Q", "<< /X [<<<00>] >>", "/A#xx"} {
		f.Add([]byte(seed), uint16(0))
	}
	f.Fuzz(func(t *testing.T, data []byte, split uint16) {
		if len(data) > 65536 {
			return
		}
		work := 0
		l := contentLexer{data: data, charge: func(depth int) bool { work++; return work <= 4096 && depth <= 16 }}
		if len(data) > 0 {
			at := int(split) % len(data)
			l.ends = []int{at, len(data)}
		}
		for step := 0; step < 8192; step++ {
			if !l.space() || l.pos >= len(data) {
				return
			}
			// Match the content parser's per-token charge as well as the
			// lexer's scan charges. Small words otherwise avoid this budget.
			if !l.charge(0) {
				return
			}
			before := l.pos
			if contentOperand(data[l.pos]) {
				if _, err := l.value(0); err != nil {
					return
				}
			} else {
				word := l.word()
				if word == "true" || word == "false" || word == "null" {
					l.pos = before
					if _, err := l.value(0); err != nil {
						return
					}
				}
			}
			if work > 4096 {
				return
			}
			// Invalid standalone delimiters must be rejected by the caller. They do
			// not form a word, and retrying them would not make progress.
			if l.pos == before {
				return
			}
			if l.pos < before || l.pos > len(data) {
				t.Fatal("invalid tokenizer position")
			}
		}
		t.Fatal("tokenizer exceeded bounded token count")
	})
}
