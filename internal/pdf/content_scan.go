package pdf

import "errors"

// ErrContentBudget reports that a ContentScanner spent its whole work budget, or
// that an operand is nested deeper than the depth limit. Both are stops of the
// reader and say nothing about the content.
var ErrContentBudget = errors.New("content scan budget")

// contentBudgetError preserves specific inline/content limit error text while
// matching ErrContentBudget via errors.Is.
type contentBudgetError string

func (e contentBudgetError) Error() string        { return string(e) }
func (e contentBudgetError) Is(target error) bool { return target == ErrContentBudget }

// ContentScanner splits one decoded content stream into operators with their
// direct operands. It is standard content syntax plumbing only: it applies no
// operator table, state, operand count or operand class rule, and it never reads
// past an operator the caller stops at (an inline image's binary data follows
// its ID operator, so the caller must stop there). Operand values use the same
// lexer as content observation; PDF names are decoded.
type ContentScanner struct {
	l      contentLexer
	budget *int
	// decoded is one holder's shared allowance for the bytes its inline-image
	// Flate reads decode. Every image charges the bytes it decoded, so several
	// images cannot each start from the full byte limit.
	decoded int64
	// decodedBudget, when non-nil, overrides decoded with a caller-owned shared
	// remaining-byte budget across multiple streams (such as nested Form XObjects).
	decodedBudget *int64
	// flate is the Flate reader every extent read of this scanner resets, so one
	// history buffer serves every image of the streams it scans.
	flate inlineFlate
	store operandStore
	// tooDeep reports that the lexer stopped at the depth limit.
	tooDeep bool
}

// SetDecodeBudget binds inline-image Flate decoding to a caller-owned remaining
// decoded-byte allowance so repeated streams or Form XObject invocations share
// one document-wide bound.
func (s *ContentScanner) SetDecodeBudget(remaining *int64) {
	s.decodedBudget = remaining
}

// NewContentScanner scans data. Every token and operator spends one unit of
// *budget, and scanning spends one per KiB, so a shared budget bounds the work of
// several streams; the values held for one operator are bounded by the default
// node ceiling and their nesting by the default depth ceiling. A nil budget means no
// bound on the work.
func NewContentScanner(data []byte, budget *int) *ContentScanner {
	s := &ContentScanner{budget: budget, decoded: DefaultLimits().Bytes}
	s.l = contentLexer{data: data, charge: s.charge, maxRetained: DefaultLimits().Nodes, store: &s.store}
	return s
}

func (s *ContentScanner) charge(depth int) bool {
	if depth > DefaultLimits().Depth {
		s.tooDeep = true
		return false
	}
	if s.budget == nil {
		return true
	}
	if *s.budget <= 0 {
		return false
	}
	*s.budget--
	return true
}

func (s *ContentScanner) inlineImageSlice(dict map[string]SyntaxValue) ([]byte, int, error) {
	if s.l.pos >= s.l.limit() || !rawPDFSpace(s.l.data[s.l.pos]) {
		return nil, 0, errors.New("inline_data_separator_invalid")
	}
	s.l.pos++
	s.l.advanceSegment()
	rem := s.decoded
	if s.decodedBudget != nil {
		rem = *s.decodedBudget
	}
	n, decoded, err := inlineImageExtent(&s.l, dict, inlineExtentBounds{
		charge:    s.charge,
		limit:     int64(DefaultLimits().Bytes),
		remaining: rem,
		components: func(cs SyntaxValue) int64 {
			return colorComponents(cs, 0, func(int) bool { return true }, func(string) (SyntaxValue, bool) { return SyntaxValue{}, false })
		},
		flate: &s.flate,
	})
	s.decoded -= decoded
	if s.decodedBudget != nil {
		*s.decodedBudget -= decoded
	}
	if err != nil {
		return nil, n, err
	}
	data := s.l.data[s.l.pos : s.l.pos+n]
	// The end operator follows the data. Probe a copy of the lexer so the next
	// Next call still returns the operator itself.
	probe := s.l
	probe.pos += n
	if probe.pos < probe.limit() && !rawPDFSpace(probe.data[probe.pos]) || !probe.space() || probe.word() != "EI" {
		return nil, n, errors.New("inline_end_invalid")
	}
	s.l.pos += n
	return data, n, nil
}

// InlineImageData returns the inline image data that follows an ID operator this
// scanner stopped at, and leaves the scan on the EI operator that ends it. dict
// is the dictionary the entries between BI and ID spelled. The extent rules are
// the content observer's, so data that cannot be delimited is not claimed here
// either: an unsupported filter, an unreadable geometry or a colour space that
// needs the holder's resources is an error, not an extent. The scanner has no
// holder resources, so only the device colour spaces and the array forms the
// observer reads with no lookup resolve a component count. A Flate read charges
// its decoded bytes against the scanner's shared allowance, like the observer's
// one stream budget.
func (s *ContentScanner) InlineImageData(dict map[string]SyntaxValue) ([]byte, error) {
	data, _, err := s.inlineImageSlice(dict)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), data...), nil
}

// SkipInlineImageData validates and advances past the inline image data
// following an ID operator without copying the raw payload, returning the
// number of encoded bytes consumed.
func (s *ContentScanner) SkipInlineImageData(dict map[string]SyntaxValue) (int, error) {
	_, n, err := s.inlineImageSlice(dict)
	return n, err
}

// Values returns how many values the operands of the last operator have in all
// their arrays and dictionaries. The budget has only the operands themselves.
func (s *ContentScanner) Values() int { return s.l.retained }

// Bytes returns the lent bytes of a KindString or KindName operand from the last NextFlat call.
func (s *ContentScanner) Bytes(v ContentValue) []byte { return s.store.Bytes(v) }

// Name returns the decoded name string of a KindName operand from the last NextFlat call.
func (s *ContentScanner) Name(v ContentValue) string { return s.store.Name(v) }

// Items returns the lent children of a KindArray or KindDict operand from the last NextFlat call.
func (s *ContentScanner) Items(v ContentValue) []ContentValue { return s.store.Items(v) }

// DictEntry looks up key in a KindDict operand from the last NextFlat call without allocating a map.
func (s *ContentScanner) DictEntry(v ContentValue, key string) (ContentValue, bool) {
	return s.store.DictEntry(v, key)
}

// SyntaxValue converts a flat ContentValue from the last NextFlat call into an owned SyntaxValue.
func (s *ContentScanner) SyntaxValue(v ContentValue) SyntaxValue { return s.store.SyntaxValue(v) }

// NextFlat returns the next operator and its flat operands. The returned slice and
// any slices obtained from Bytes or Items are lent until the next call.
func (s *ContentScanner) NextFlat() (operator string, operands []ContentValue, ok bool, err error) {
	s.l.retained = 0
	s.store.next()
	for {
		if !s.l.space() {
			return "", nil, false, ErrContentBudget
		}
		if s.l.pos >= len(s.l.data) {
			if len(s.store.operands) > 0 {
				return "", nil, false, errors.New("trailing_operands")
			}
			return "", nil, false, nil
		}
		if !s.l.charge(0) {
			return "", nil, false, ErrContentBudget
		}
		at := s.l.pos
		if !contentOperand(s.l.data[at]) {
			word := s.l.token()
			switch string(word) {
			case "":
				return "", nil, false, errors.New("token_invalid")
			case "true", "false", "null":
				s.l.pos = at
			default:
				return operatorName(word), s.store.operands, true, nil
			}
		}
		if err := s.l.operand(); err != nil {
			if s.tooDeep || s.budget != nil && *s.budget <= 0 {
				return "", nil, false, ErrContentBudget
			}
			return "", nil, false, err
		}
	}
}

// Next returns the next operator and the operands that precede it. ok is false
// at the end of the stream. Operands left over at the end, a malformed operand
// or a token that is neither an operand nor an operator is an error, because
// tokenizing damaged content is not claimed here.
//
// The operands are converted to SyntaxValue so callers that need them can read
// them directly. Hot callers should use NextFlat.
func (s *ContentScanner) Next() (operator string, operands []SyntaxValue, ok bool, err error) {
	operator, flat, ok, err := s.NextFlat()
	if err != nil || !ok || len(flat) == 0 {
		return operator, nil, ok, err
	}
	operands = make([]SyntaxValue, len(flat))
	for i, v := range flat {
		operands[i] = s.store.SyntaxValue(v)
	}
	return operator, operands, true, nil
}
