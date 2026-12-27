package pdf

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// CMapFile is what the data of a CMap stream declares, apart from its mappings. Nothing in
// it is executed: only the plain forms "/WMode 0 def" and "/Name usecmap" count. Whatever
// else could mean the same or undo it makes the answer unknown.
type CMapFile struct {
	// Begins says that there is a begincmap, without which the data is no CMap file.
	Begins bool
	// Complete says that the data was read up to where it defines the CMap, or to its end.
	// Otherwise there may be more than what is here. A begincmap without endcmap is not
	// complete either.
	Complete bool
	// Name is the CMapName, empty when nothing declares it. It is certain with NameKnown.
	Name      string
	NameKnown bool
	// WMode is nil when nothing declares it. It is certain with WModeKnown.
	WMode      *int64
	WModeKnown bool
	// Uses has the names in front of usecmap, each once, as long as nothing before them could
	// change what that means. They are all of them only with UsesKnown.
	Uses      []string
	UsesKnown bool
}

// maxUses is the most names that Uses keeps. A CMap can build on one other.
const maxUses = 8

// CMapFile reads the CMap in a stream. The steps are for the decoding and for each token.
// It is unknown when the data cannot be decoded, has more than 1 MiB, or needs more steps
// than are left. None are left in the last case.
func (d *Document) CMapFile(ctx context.Context, ref Ref, steps *ContentSteps) (*CMapFile, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil || v.Kind != "stream" {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	w.work = &contentWork{steps: steps}
	w.limits.Bytes = min(w.limits.Bytes, maxCMapBytes)
	data, known, err := w.contentStreamBytes(ref, v)
	if err != nil || !known || w.work.stopped != nil {
		return nil, false, err
	}
	file := scanCMapFile(data, func(depth int) bool {
		return depth <= w.limits.Depth && w.spend(1) == nil && ctx.Err() == nil
	})
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	return file, true, nil
}

// cmapWords are the operators of a CMap file (Adobe Technical Note 5014, section 7, and its
// examples). None of them can declare a WMode or refer to another CMap in a way that the
// scan does not see. Those of a block have begin or end in front.
var cmapWords = strings.Fields("findresource begin end dict dup def begincmap endcmap usecmap usefont CMapName currentdict defineresource pop true false null")
var cmapBlocks = strings.Fields("codespacerange bfchar bfrange cidchar cidrange notdefchar notdefrange rearrangedfont usematrix")

func isCMapWord(word string) bool {
	return slices.Contains(cmapWords, word) || isCMapBlockWord(word)
}

func isCMapBlockWord(word string) bool {
	block, begins := strings.CutPrefix(word, "begin")
	if !begins {
		block = strings.TrimPrefix(word, "end")
	}
	return block != word && slices.Contains(cmapBlocks, block)
}

// cmapToken is a name, an integer, a word, a string or something else, which has no kind.
type cmapToken struct {
	kind   byte
	text   string
	number int64
}

const (
	cmapName, cmapInteger, cmapWord, cmapString = 'n', 'i', 'w', 's'
)

// The word CMapName puts the declared name on the stack. In "/CMapName /WMode def CMapName 1
// def" that is a definition of WMode, so only this end of a CMap file may have the word.
var cmapEnding = []cmapToken{{kind: cmapWord, text: "currentdict"}, {kind: cmapName, text: "CMap"}, {kind: cmapWord, text: "defineresource"}}

// scanCMapFile reads the tokens up to where the CMap is defined, or to the end. A charge that
// is refused ends it early.
func scanCMapFile(data []byte, charge func(int) bool) *CMapFile {
	s := cmapScan{l: contentLexer{data: data, charge: charge}, mentioned: map[string]int{}}
	f := &s.file
	read := false // there is nothing more that could change the answers
	for !read {
		t, more, err := s.next()
		if err != nil {
			break
		}
		if !more {
			read = true
			break
		}
		read = s.token(t)
		s.before[0], s.before[1] = s.before[1], t
	}
	f.Complete = read && (s.closed || !f.Begins)
	known := read && !s.unsure()
	f.NameKnown = known && f.Complete && s.mentioned["CMapName"] == s.named
	f.WModeKnown = known && s.mentioned["WMode"] == s.defined && (f.WMode != nil || f.Complete)
	f.UsesKnown = known && f.Complete && !s.usesDoubt
	return f
}

type cmapScan struct {
	l      contentLexer
	file   CMapFile
	before [2]cmapToken
	// inside counts open brackets and braces: what is in there is data or a procedure. outer
	// is the first character of the outermost one.
	inside int
	outer  byte
	// mapping says that a block such as begincidchar is open. Its strings are codes and text.
	mapping bool
	// level counts the dictionaries begun since begincmap. The entries of the CMap itself
	// are at zero.
	level int
	// closed says that endcmap was read.
	closed bool
	// ending counts what was read of cmapEnding, from 1 on.
	ending int
	// foreign says that there is something that a CMap file may not have, such as an operator
	// of another kind or an own meaning for one of its operators. It could do anything, also
	// to what is declared elsewhere.
	foreign bool
	// mentioned counts WMode and CMapName where they are operands, and defined and named count
	// the plain definitions of them. operators counts the names of operators as operands.
	mentioned                 map[string]int
	defined, named, operators int
	usesDoubt                 bool
}

// unsure says that something so far can do anything, or give an operator another meaning.
func (s *cmapScan) unsure() bool { return s.foreign || s.operators > 0 }

// next returns the next token, or false at the end.
func (s *cmapScan) next() (cmapToken, bool, error) {
	l := &s.l
	start := l.pos
	if !l.space() || !l.charge(0) {
		return cmapToken{}, false, errors.New("cmap_work_limit")
	}
	s.foreign = s.foreign || unclearComment(l.data[start:l.pos])
	if l.pos == len(l.data) {
		return cmapToken{}, false, nil
	}
	b := l.data[l.pos]
	twice := l.pos+1 < len(l.data) && l.data[l.pos+1] == b
	bracket := 0
	switch {
	case b == '/' && twice: // PostScript puts the value of the name here
		l.pos += 2
		l.word()
		s.foreign = true
		return cmapToken{}, true, nil
	case b == '/': // "#" is a character like any other here
		l.pos++
		return cmapToken{kind: cmapName, text: l.word()}, true, nil
	case b == '[', b == '{', b == '<' && twice:
		bracket = 1
	case b == ']', b == '}', b == '>' && twice:
		bracket = -1
	case !contentOperand(b):
		word := l.word()
		if word == "" {
			return cmapToken{}, false, errors.New("cmap_token_invalid")
		}
		return cmapToken{kind: cmapWord, text: word}, true, nil
	}
	if bracket != 0 {
		l.pos++
		if b == '<' || b == '>' {
			l.pos++
		}
		if s.inside == 0 {
			s.outer = b
		}
		s.inside += bracket
		// A closing one without its opening one: nobody knows what is data or a procedure.
		if s.inside < 0 || s.inside == 0 && b != s.outer+2 { // as in [ ], { } and < >
			s.foreign = true
		}
		return cmapToken{}, true, nil
	}
	v, err := l.value(0)
	if err != nil {
		return cmapToken{}, false, err
	}
	switch v.Kind {
	case "integer":
		return cmapToken{kind: cmapInteger, number: *v.Integer}, true, nil
	case "string":
		return cmapToken{kind: cmapString, text: string(v.Bytes)}, true, nil
	}
	return cmapToken{}, true, nil
}

// unclearComment says that white space with comments has a comment with something after a form
// feed. A form feed ends a comment in PostScript, but not in PDF (ISO 32000-1, 7.2.3), so the
// lexer has passed over what may be a definition.
func unclearComment(space []byte) bool {
	comment, feed := false, false // feed says that the comment has a form feed
	for _, b := range space {
		switch b {
		case '\r', '\n':
			comment, feed = false, false
		case '\f':
			feed = comment
		case 0, '\t', ' ':
		default:
			if feed {
				return true
			}
			comment = comment || b == '%'
		}
	}
	return false
}

// token looks at one token and the two before it. It returns true when the CMap is defined, so
// that nothing after it counts.
func (s *cmapScan) token(t cmapToken) bool {
	f, key, value := &s.file, s.before[0], s.before[1]
	if s.ending > 0 {
		s.foreign = s.foreign || t != cmapEnding[s.ending-1]
		s.ending = (s.ending + 1) % (len(cmapEnding) + 1)
	}
	switch t.kind {
	case cmapName, cmapString:
		s.mention(t, 1)
		return false
	case cmapWord:
	default:
		return false
	}
	// Between << and >>, an entry can end with def. That defines it outside of the dictionary,
	// which harms nothing: mention sees the names that matter.
	entry := s.inside == 1 && s.outer == '<' && t.text == "def" && key.kind == cmapName && (value.kind == cmapString || value.kind == cmapInteger)
	if s.inside > 0 && !entry || !isCMapWord(t.text) {
		s.foreign = true
	}
	if block, begins := strings.CutPrefix(t.text, "begin"); slices.Contains(cmapBlocks, block) {
		s.mapping = begins
	} else if block, ends := strings.CutPrefix(t.text, "end"); ends && slices.Contains(cmapBlocks, block) {
		s.mapping = false
	} else if s.mapping && t.text == "def" {
		s.foreign = true
	}
	switch t.text {
	case "findresource": // another resource could have other operators
		if key != (cmapToken{kind: cmapName, text: "CIDInit"}) || value != (cmapToken{kind: cmapName, text: "ProcSet"}) {
			s.foreign = true
		}
	case "begincmap":
		if f.Begins {
			s.foreign = true
		}
		f.Begins, s.level = true, 0
	case "begin":
		s.level++
	case "end":
		s.level--
		if s.level < 0 && f.Begins && !s.closed { // the dictionary of the CMap itself ends
			s.foreign = true
		}
	case "endcmap":
		s.closed = f.Begins
	case "CMapName":
		s.ending = 1
	case "defineresource":
		return f.Begins && s.inside == 0 && key == cmapEnding[0] && value == cmapEnding[1]
	case "def":
		if f.Begins && !s.closed && s.inside == 0 && s.level == 0 && key.kind == cmapName {
			s.define(key.text, value)
		}
	case "usecmap":
		if s.inside != 0 || value.kind != cmapName || len(f.Uses) == maxUses || s.unsure() {
			s.usesDoubt = true
		} else if !slices.Contains(f.Uses, value.text) {
			f.Uses = append(f.Uses, value.text)
		}
	}
	return false
}

// mention counts an operand that could be the key of a definition. A string is as good as a
// name for def, but in a mapping it can be text that only looks like an operator.
func (s *cmapScan) mention(t cmapToken, n int) {
	switch {
	case t.text == "WMode", t.text == "CMapName":
		s.mentioned[t.text] += n
	case t.text == "usecmap", (t.kind == cmapName || !s.mapping) && isCMapWord(t.text):
		s.operators += n
	}
}

// define notes what an entry of the CMap itself declares. Of two that differ, neither counts.
func (s *cmapScan) define(key string, value cmapToken) {
	f := &s.file
	if key == "WMode" && value.kind == cmapInteger && (f.WMode == nil || *f.WMode == value.number) {
		f.WMode = &value.number
		s.defined++
	}
	if key == "CMapName" && value.kind == cmapName {
		s.mention(value, -1) // here it is the name of a CMap and nothing else
		if f.Name == "" || f.Name == value.text {
			f.Name = value.text
			s.named++
		}
	}
}
