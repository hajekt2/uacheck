package pdf

import (
	"fmt"
	"math"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Physical object syntax and selected-header identity only. This retained
// reader does not decide accessibility, applicability or validation outcomes.
type objectRawSyntaxError struct{ message string }

func (e objectRawSyntaxError) Error() string { return e.message }

func rawSyntaxError(message string) error { return objectRawSyntaxError{message: message} }

type objectRawNode struct {
	data []byte
	kind byte
	ref  *Ref
}

// rawPDFNameIs compares physical syntax using the same ISO 32000 name decoder
// as readerTopLevelEntry and pdfcpu's parser. Parsed types.Name values, dictionary
// keys and filter names are already decoded and must not be decoded again:
// /X#2352ef denotes X#52ef, not XRef. Invalid or non-name tokens never match.
func rawPDFNameIs(node objectRawNode, want string) bool {
	if node.kind != '/' || len(node.data) == 0 {
		return false
	}
	name, err := types.DecodeName(string(node.data[1:]))
	return err == nil && name == want
}

type objectRawProof struct {
	w      *walker
	cache  map[Ref]objectRawNode
	budget func(int) error
}

func (p *objectRawProof) objectStreamProlog(objectNumber int, osd types.ObjectStreamDict, offset int64) ([]byte, error) {
	decode := func() ([]byte, error) {
		return osd.DecodeLengthWithLimit(offset, p.w.limits.Bytes)
	}
	if p.w.doc == nil || p.w.doc.objectStreamPrologCache == nil {
		return decode()
	}
	cache := p.w.doc.objectStreamPrologCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if prolog, ok := cache.values[objectNumber]; ok && int64(len(prolog)) <= p.w.limits.Bytes {
		return prolog, nil
	}
	prolog, err := decode()
	if err == nil {
		cache.values[objectNumber] = prolog
	}
	return prolog, err
}

// inProlog reports whether the prolog of an object stream, which has count objects, names
// the object at the index. That takes all numbers up to there.
func (p *objectRawProof) inProlog(stream int, prolog []byte, count, index, object int) (bool, error) {
	if p.budget == nil && p.w.doc != nil && int64(len(prolog)) < min(p.w.limits.Bytes, maxObjectScan) {
		slots := p.w.doc.objectStreamPrologCache.slotsOf(p.w, stream, prolog, count)
		if index < len(slots) && p.w.pay(slots[index].cost) {
			return slots[index].object == object, nil
		}
	}
	lex := objectRawLexer{w: p.w, budget: p.budget, data: prolog}
	for i := 0; ; i++ {
		number, err := lex.word()
		if err != nil {
			return false, err
		}
		if _, err := lex.word(); err != nil {
			return false, err
		}
		if i == index {
			parsed, err := strconv.Atoi(number)
			return err == nil && parsed == object, nil
		}
	}
}

// slotsOf reads a prolog once for all objects in the stream, because each reader proves
// each of them. It takes nothing from the walker: who uses an entry pays for it.
func (c *objectStreamPrologCache) slotsOf(w *walker, stream int, prolog []byte, count int) []prologSlot {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if slots, ok := c.slots[stream]; ok {
		return slots
	}
	free := walker{ctx: w.ctx, limits: w.limits, work: &contentWork{steps: &ContentSteps{Left: math.MaxInt}}}
	free.limits.Nodes = math.MaxInt
	m := free.measure()
	lex := objectRawLexer{w: &free, data: prolog}
	slots := make([]prologSlot, 0, min(count, len(prolog)))
	for len(slots) < count && lex.pos < len(prolog) {
		number, err := lex.word()
		if err == nil {
			_, err = lex.word()
		}
		if err != nil { // the context ended
			return nil
		}
		slot := prologSlot{object: -1}
		if parsed, err := strconv.Atoi(number); err == nil {
			slot.object = parsed
		}
		slot.cost = m.cost()
		slots = append(slots, slot)
	}
	if c.slots == nil {
		c.slots = map[int][]prologSlot{}
	}
	c.slots[stream] = slots
	return slots
}

type objectRawLexer struct {
	w                 *walker
	budget            func(int) error
	data              []byte
	pos, charged      int
	skipNestedCharges bool
}

func rawPDFSpace(b byte) bool { return b == 0 || b == 9 || b == 10 || b == 12 || b == 13 || b == 32 }

// rawPDFDelimiter reports the bytes that end a name, a number or a keyword: white
// space and the ten delimiters of ISO 32000-1, 7.2.2. The braces belong to no PDF
// object, so an object with one is not read, unless it stands in a string, a comment
// or the data of a stream.
func rawPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return rawPDFSpace(b)
}
func (l *objectRawLexer) charge(depth int) error {
	if l.budget != nil {
		return l.budget(depth)
	}
	return l.w.budget(depth)
}

// valueCharge charges immediate schema members. Nested values can stay opaque
// when only the enclosing object's physical extent or membership is selected;
// byte scans and depth checks still apply to every nested token.
func (l *objectRawLexer) valueCharge(depth int) error {
	if !l.skipNestedCharges || depth == 0 {
		return l.charge(depth)
	}
	if err := l.w.ctx.Err(); err != nil {
		return err
	}
	if depth > l.w.limits.Depth {
		return fmt.Errorf("PDF traversal depth limit exceeded")
	}
	return nil
}
func (l *objectRawLexer) step() error {
	if int64(l.pos) >= min(l.w.limits.Bytes, 4<<20) {
		l.w.rawTooLong = true
		return fmt.Errorf("raw object byte limit exceeded")
	}
	if l.pos >= l.charged {
		if err := l.charge(0); err != nil {
			return err
		}
		l.charged = l.pos + 1024
	}
	l.pos++
	return l.w.scanned()
}
func (l *objectRawLexer) space() error {
	for l.pos < len(l.data) {
		if rawPDFSpace(l.data[l.pos]) {
			if err := l.step(); err != nil {
				return err
			}
			continue
		}
		if l.data[l.pos] != '%' {
			break
		}
		for l.pos < len(l.data) && l.data[l.pos] != 10 && l.data[l.pos] != 13 {
			if err := l.step(); err != nil {
				return err
			}
		}
	}
	return nil
}
func (l *objectRawLexer) word() (string, error) {
	if err := l.space(); err != nil {
		return "", err
	}
	return l.regular()
}

// regular reads the regular characters at this position, which may be none. After
// a slash they are the name: white space there ends it, so "/ A" is the empty name
// and a word (ISO 32000-1, 7.3.5).
func (l *objectRawLexer) regular() (string, error) {
	token, err := l.token()
	return string(token), err
}

// token is regular without a copy.
func (l *objectRawLexer) token() ([]byte, error) {
	start := l.pos
	for l.pos < len(l.data) && !pdfDelimiters[l.data[l.pos]] {
		if err := l.step(); err != nil {
			return nil, err
		}
	}
	return l.data[start:l.pos], nil
}

// objectNumber reads a number of a reference, or reports false.
func objectNumber(token []byte) (int, bool) {
	if len(token) == 0 || token[0] > '9' { // most tokens are words
		return 0, false
	}
	n, err := strconv.Atoi(string(token))
	return n, err == nil && n >= 0
}

// Skip nested lexical values without interpreting their hex/text/stream payloads.
// Discarded-token records stay available; nothing here re-checks schema edges.
func (l *objectRawLexer) value(depth int) (objectRawNode, error) {
	var n objectRawNode
	if err := l.valueCharge(depth); err != nil {
		return n, err
	}
	if err := l.space(); err != nil {
		return n, err
	}
	start := l.pos
	if start >= len(l.data) {
		return n, rawSyntaxError("raw object value truncated")
	}
	b := l.data[l.pos]
	n.kind = b
	switch b {
	case '(':
		balance := 1
		if err := l.step(); err != nil {
			return n, err
		}
		for l.pos < len(l.data) && balance > 0 {
			b = l.data[l.pos]
			if err := l.step(); err != nil {
				return n, err
			}
			if b == '\\' {
				if l.pos < len(l.data) {
					if err := l.step(); err != nil {
						return n, err
					}
				}
				continue
			}
			if b == '(' {
				balance++
			}
			if b == ')' {
				balance--
			}
		}
		if balance != 0 {
			return n, rawSyntaxError("raw object literal truncated")
		}
	case '<':
		if err := l.step(); err != nil {
			return n, err
		}
		if l.pos < len(l.data) && l.data[l.pos] == '<' {
			n.kind = 'd'
			if err := l.step(); err != nil {
				return n, err
			}
			for {
				if err := l.space(); err != nil {
					return n, err
				}
				if l.pos+1 < len(l.data) && l.data[l.pos] == '>' && l.data[l.pos+1] == '>' {
					l.pos += 2
					break
				}
				if _, err := l.value(depth + 1); err != nil {
					return n, err
				}
			}
		} else {
			n.kind = 'h'
			for l.pos < len(l.data) && l.data[l.pos] != '>' {
				if err := l.step(); err != nil {
					return n, err
				}
			}
			if l.pos == len(l.data) {
				return n, rawSyntaxError("raw object hex truncated")
			}
			if err := l.step(); err != nil {
				return n, err
			}
		}
	case '[':
		if err := l.step(); err != nil {
			return n, err
		}
		for {
			if err := l.space(); err != nil {
				return n, err
			}
			if l.pos < len(l.data) && l.data[l.pos] == ']' {
				if err := l.step(); err != nil {
					return n, err
				}
				break
			}
			if _, err := l.value(depth + 1); err != nil {
				return n, err
			}
		}
	case '/':
		if err := l.step(); err != nil {
			return n, err
		}
		if _, err := l.token(); err != nil {
			return n, err
		}
	default:
		word, err := l.token()
		if err != nil {
			return n, err
		}
		if len(word) == 0 {
			// The PDF reader can discard an isolated closing delimiter in an
			// unselected slot. Preserve it as opaque input so raw census of
			// neighboring selected fields does not turn that discard into a
			// new refusal. No validation decision is attached to this syntax.
			if b != ')' && b != ']' && b != '>' {
				return n, rawSyntaxError("raw object token unsupported")
			}
			if err := l.step(); err != nil {
				return n, err
			}
			n.kind = '?'
		} else {
			// Reference lookahead must not consume the next independent array value.
			after := l.pos
			if object, ok := objectNumber(word); ok {
				if err := l.space(); err != nil {
					return n, err
				}
				word, err := l.token()
				if err != nil {
					return n, err
				}
				if generation, ok := objectNumber(word); ok {
					if err := l.space(); err != nil {
						return n, err
					}
					end, err := l.token()
					if err != nil {
						return n, err
					}
					if string(end) == "R" {
						n.kind = 'r'
						n.ref = &Ref{Object: object, Generation: generation}
					} else {
						l.pos = after
					}
				} else {
					l.pos = after
				}
			}
		}
	}
	n.data = l.data[start:l.pos]
	return n, nil
}

func (p *objectRawProof) charge(depth int) error {
	if p.budget != nil {
		return p.budget(depth)
	}
	return p.w.budget(depth)
}

func (p *objectRawProof) object(ref Ref) (objectRawNode, bool, error) {
	if err := p.charge(0); err != nil {
		return objectRawNode{}, false, err
	}
	if n, ok := p.cache[ref]; ok {
		return n, true, nil
	}
	entry, ok := p.w.cpu.FindTableEntryLight(ref.Object)
	if !ok || entry.Free || entry.Generation == nil || *entry.Generation != ref.Generation {
		return objectRawNode{}, false, nil
	}
	var data []byte
	if entry.ObjectStream != nil {
		stream, ok := p.w.cpu.FindTableEntryLight(*entry.ObjectStream)
		if !ok || stream.Free || stream.Generation == nil || entry.ObjectStreamInd == nil {
			return objectRawNode{}, false, nil
		}
		osd, ok := stream.Object.(types.ObjectStreamDict)
		index := *entry.ObjectStreamInd
		if !ok || index < 0 || index >= len(osd.ObjArray) {
			return objectRawNode{}, false, nil
		}
		lazy, ok := osd.ObjArray[index].(types.LazyObjectStreamObject)
		if !ok {
			return objectRawNode{}, false, nil
		}
		var err error
		data, err = lazy.GetData()
		if err != nil {
			return objectRawNode{}, false, err
		}
		// Verify the prolog slot's physical object identity, not merely its index.
		if osd.FirstObjOffset < 0 || int64(osd.FirstObjOffset) > min(p.w.limits.Bytes, 4<<20) {
			return objectRawNode{}, false, nil
		}
		prolog, err := p.objectStreamProlog(*entry.ObjectStream, osd, int64(osd.FirstObjOffset))
		if err != nil {
			return objectRawNode{}, false, err
		}
		if named, err := p.inProlog(*entry.ObjectStream, prolog, len(osd.ObjArray), index, ref.Object); err != nil || !named {
			return objectRawNode{}, false, err
		}
	} else {
		if entry.Offset == nil || *entry.Offset < 0 || *entry.Offset >= int64(len(p.w.checkInput)) {
			return objectRawNode{}, false, nil
		}
		lex := objectRawLexer{w: p.w, budget: p.budget, data: p.w.checkInput[*entry.Offset:]}
		number, err := lex.word()
		if err != nil {
			return objectRawNode{}, false, err
		}
		generation, err := lex.word()
		if err != nil {
			return objectRawNode{}, false, err
		}
		keyword, err := lex.word()
		if err != nil {
			return objectRawNode{}, false, err
		}
		parsedNumber, numberErr := strconv.Atoi(number)
		parsedGeneration, generationErr := strconv.Atoi(generation)
		if numberErr != nil || generationErr != nil || parsedNumber != ref.Object || parsedGeneration != ref.Generation || keyword != "obj" {
			return objectRawNode{}, false, nil
		}
		data = lex.data[lex.pos:]
	}
	// Establish this object's physical extent. Nested slots stay opaque here:
	// no downstream schema enumerates them, and none assigns them a severity.
	lex := objectRawLexer{w: p.w, budget: p.budget, data: data, skipNestedCharges: true}
	n, err := lex.value(0)
	if err != nil {
		return n, false, err
	}
	if int64(len(n.data)) > min(p.w.limits.Bytes, 4<<20) {
		return n, false, fmt.Errorf("raw object byte limit exceeded")
	}
	// A stream's raw prefix is a dictionary; its payload remains opaque.
	if _, stream := entry.Object.(types.StreamDict); stream {
		n.kind = 's'
	}
	p.cache[ref] = n
	return n, true, nil
}

// physicalIdentity proves only the xref-selected header or object-stream prolog.
// It does not parse the object's dictionary body or supply semantic facts.
func (p *objectRawProof) physicalIdentity(ref Ref) (bool, error) {
	if err := p.charge(0); err != nil {
		return false, err
	}
	entry, ok := p.w.cpu.FindTableEntryLight(ref.Object)
	if !ok || entry.Free || entry.Generation == nil || *entry.Generation != ref.Generation {
		return false, nil
	}
	if entry.ObjectStream != nil {
		stream, ok := p.w.cpu.FindTableEntryLight(*entry.ObjectStream)
		if !ok || stream.Free || stream.Generation == nil || entry.ObjectStreamInd == nil {
			return false, nil
		}
		osd, ok := stream.Object.(types.ObjectStreamDict)
		index := *entry.ObjectStreamInd
		if !ok || index < 0 || index >= len(osd.ObjArray) {
			return false, nil
		}
		if _, ok := osd.ObjArray[index].(types.LazyObjectStreamObject); !ok {
			return false, nil
		}
		if osd.FirstObjOffset < 0 || int64(osd.FirstObjOffset) > min(p.w.limits.Bytes, 4<<20) {
			return false, nil
		}
		prolog, err := p.objectStreamProlog(*entry.ObjectStream, osd, int64(osd.FirstObjOffset))
		if err != nil {
			return false, err
		}
		if named, err := p.inProlog(*entry.ObjectStream, prolog, len(osd.ObjArray), index, ref.Object); err != nil || !named {
			return false, err
		}
		return true, nil
	}
	if entry.Offset == nil || *entry.Offset < 0 || *entry.Offset >= int64(len(p.w.checkInput)) {
		return false, nil
	}
	lex := objectRawLexer{w: p.w, budget: p.budget, data: p.w.checkInput[*entry.Offset:]}
	number, err := lex.word()
	if err != nil {
		return false, err
	}
	generation, err := lex.word()
	if err != nil {
		return false, err
	}
	keyword, err := lex.word()
	if err != nil {
		return false, err
	}
	parsedNumber, numberErr := strconv.Atoi(number)
	parsedGeneration, generationErr := strconv.Atoi(generation)
	return numberErr == nil && generationErr == nil && parsedNumber == ref.Object && parsedGeneration == ref.Generation && keyword == "obj", nil
}
