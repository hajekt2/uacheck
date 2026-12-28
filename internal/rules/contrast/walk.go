package contrast

import (
	"errors"
	"math"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
)

const (
	formDepthLimit      = 12
	renderModeInvisible = 3
)

// matrix is a 6-element PDF affine transformation matrix [a b c d e f] with
// row-vector composition: (a*x + c*y + e, b*x + d*y + f).
type matrix [6]float64

func matrixIdentity() matrix { return matrix{1, 0, 0, 1, 0, 0} }

func matrixMul(m, n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2],
		m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2],
		m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4],
		m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func matrixPoint(m matrix, x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

type operatorRow struct {
	stateMask int
	count     int
	classes   string
	newState  int
}

const (
	opStatePage  = 1
	opStateText  = 2
	opStateImage = 4
	opStatePath  = 8
	opStateClip  = 16
)

var operatorTable = map[string]operatorRow{
	"'":   {2, 1, "s", 0},
	"\"":  {2, 3, "nns", 0},
	"b":   {24, 0, "", 1},
	"B":   {24, 0, "", 1},
	"b*":  {24, 0, "", 1},
	"B*":  {24, 0, "", 1},
	"BDC": {3, 2, "/", 0},
	"BI":  {1, 0, "", 4},
	"BMC": {3, 1, "/", 0},
	"BT":  {1, 0, "", 2},
	"BX":  {0, 0, "", 0},
	"c":   {8, 6, "nnnnnn", 0},
	"cm":  {1, 6, "nnnnnn", 0},
	"cs":  {3, 1, "/", 0},
	"CS":  {3, 1, "/", 0},
	"d":   {3, 2, "an", 0},
	"Do":  {1, 1, "/", 0},
	"DP":  {3, 2, "/", 0},
	"EI":  {4, 1, "s", 1},
	"EMC": {3, 0, "", 0},
	"ET":  {2, 0, "", 1},
	"EX":  {0, 0, "", 0},
	"f":   {24, 0, "", 1},
	"F":   {24, 0, "", 1},
	"f*":  {24, 0, "", 1},
	"g":   {3, 1, "n", 0},
	"G":   {3, 1, "n", 0},
	"gs":  {3, 1, "/", 0},
	"h":   {8, 0, "", 0},
	"i":   {3, 1, "n", 0},
	"ID":  {4, -1, "-", 0},
	"j":   {3, 1, "i", 0},
	"J":   {3, 1, "i", 0},
	"k":   {3, 4, "nnnn", 0},
	"K":   {3, 4, "nnnn", 0},
	"l":   {8, 2, "nn", 0},
	"m":   {9, 2, "nn", 8},
	"M":   {3, 1, "n", 0},
	"MP":  {3, 1, "/", 0},
	"n":   {0, 0, "", 1},
	"q":   {9, 0, "", 0},
	"Q":   {1, 0, "", 0},
	"re":  {9, 4, "nnnn", 8},
	"rg":  {3, 3, "nnn", 0},
	"RG":  {3, 3, "nnn", 0},
	"ri":  {3, 1, "/", 0},
	"s":   {24, 0, "", 1},
	"S":   {24, 0, "", 1},
	"sc":  {3, -1, "-", 0},
	"SC":  {3, -1, "-", 0},
	"scn": {3, -1, "-", 0},
	"SCN": {3, -1, "-", 0},
	"sh":  {1, 1, "/", 0},
	"T*":  {2, 0, "", 0},
	"Tc":  {3, 1, "n", 0},
	"Td":  {2, 2, "nn", 0},
	"TD":  {2, 2, "nn", 0},
	"Tf":  {3, 2, "/n", 0},
	"Tj":  {2, 1, "s", 0},
	"TJ":  {2, 1, "a", 0},
	"TL":  {3, 1, "n", 0},
	"Tm":  {2, 6, "nnnnnn", 0},
	"Tr":  {3, 1, "i", 0},
	"Ts":  {3, 1, "n", 0},
	"Tw":  {3, 1, "n", 0},
	"Tz":  {3, 1, "n", 0},
	"v":   {8, 4, "nnnn", 0},
	"w":   {11, 1, "n", 0},
	"W":   {8, 0, "", 16},
	"W*":  {8, 0, "", 16},
	"y":   {8, 4, "nnnn", 0},
}

func operandMatchesClass(class byte, v pdf.SyntaxValue) bool {
	switch class {
	case 'n':
		return isSyntaxNumber(v)
	case 'i':
		return v.Kind == "integer"
	case 's':
		return v.Kind == "string"
	case '/':
		return v.Kind == "name"
	case 'a':
		return v.Kind == "array"
	}
	return false
}

func isBranchingOperator(op string) bool {
	switch op {
	case "BDC", "DP", "ID", "sc", "SC", "scn", "SCN":
		return true
	}
	return false
}

func checkOperands(op string, row operatorRow, state int, operands []pdf.SyntaxValue) bool {
	if row.stateMask != 0 && state&row.stateMask == 0 {
		return false
	}
	if row.count >= 0 && len(operands) != row.count {
		return false
	}
	if !isBranchingOperator(op) {
		for i := 0; i < len(row.classes); i++ {
			if !operandMatchesClass(row.classes[i], operands[i]) {
				return false
			}
		}
		return true
	}
	switch op {
	case "BDC", "DP":
		if operands[0].Kind != "name" || (operands[1].Kind != "name" && operands[1].Kind != "dictionary") {
			return false
		}
	case "sc", "SC":
		for _, operand := range operands {
			if !isSyntaxNumber(operand) {
				return false
			}
		}
	case "scn", "SCN":
		last := len(operands) - 1
		if last < 0 {
			return true
		}
		numbers := operands
		if operands[last].Kind == "name" {
			numbers = operands[:last]
		}
		for _, operand := range numbers {
			if !isSyntaxNumber(operand) {
				return false
			}
		}
	}
	return true
}

func inlineDictionary(operands []pdf.SyntaxValue) (map[string]pdf.SyntaxValue, bool) {
	dict := make(map[string]pdf.SyntaxValue, len(operands)/2)
	for i := 0; i < len(operands); i += 2 {
		if i+1 >= len(operands) || operands[i].Kind != "name" {
			return nil, false
		}
		if _, seen := dict[operands[i].Name]; seen {
			return nil, false
		}
		dict[operands[i].Name] = operands[i+1]
	}
	return dict, true
}

type colourState struct {
	space      *colourSpace
	components []float64
}

func (c colourState) converted() ([3]float64, bool) {
	if c.space == nil {
		return [3]float64{}, false
	}
	return c.space.convert(c.components)
}

type markedSlot struct{ artifact, optional bool }

func (s markedSlot) hides() bool { return s.optional }

type textState struct {
	ctm        matrix
	font       *fontFacts
	fontName   string
	size       float64
	charSpace  float64
	wordSpace  float64
	hScale     float64
	leading    float64
	rise       float64
	mode       int
	fill       colourState
	stroke     colourState
	tm         matrix
	tlm        matrix
	seeThrough bool
	paint      *paintState
}

func initialState() textState {
	gray, _ := deviceColourSpace("DeviceGray")
	return textState{
		ctm:    matrixIdentity(),
		hScale: 100,
		fill:   colourState{space: gray, components: []float64{0}},
		stroke: colourState{space: gray, components: []float64{0}},
		tm:     matrixIdentity(),
		tlm:    matrixIdentity(),
		paint:  initialPaintState(),
	}
}

func (s *textState) setSpace(fill bool, space *colourSpace) {
	if fill {
		s.fill = colourState{space: space}
		return
	}
	s.stroke = colourState{space: space}
}

func (s *textState) setDeviceColour(fill bool, space *colourSpace, components []float64) {
	target := &s.stroke
	if fill {
		target = &s.fill
	}
	target.space, target.components = space, components
}

func (s *textState) setComponents(fill bool, components []float64, pattern bool) {
	target := &s.stroke
	if fill {
		target = &s.fill
	}
	if pattern {
		space, _ := deviceColourSpace("Pattern")
		target.space, target.components = space, nil
		return
	}
	target.components = components
}

type pdfGlyph struct {
	text *string
	box  deviceBox
}

type pdfRun struct {
	text          string
	artifact      bool
	mode          int
	effective     float64
	bold          bool
	colour        [3]float64
	colourOK      bool
	glyphs        []pdfGlyph
	textBox       *rect
	textUndecided bool
	formDepth     int
	type3         bool
}

// decodedShows has the texts that the content reader decoded, in their order.
type decodedShows map[showKey][]*pdf.TextCodes

type showKey struct{ font, operator, codes string }

func indexDecodedShows(content *pdf.ContentFacts) map[pdf.Ref]decodedShows {
	pages := map[pdf.Ref]decodedShows{}
	if content == nil {
		return pages
	}
	var raw []byte
	for _, context := range content.Contexts {
		decoded := pages[context.Page]
		if decoded == nil {
			decoded = decodedShows{}
			pages[context.Page] = decoded
		}
		for _, span := range context.Text {
			for i := range span.Strings {
				codes := &span.Strings[i]
				raw = raw[:0]
				for _, code := range codes.Codes {
					raw = append(raw, code.Bytes...)
				}
				key := showKey{string(span.Font.Name), span.Operator, string(raw)}
				decoded[key] = append(decoded[key], codes)
			}
		}
	}
	return pages
}

func (d decodedShows) take(key showKey) (*pdf.TextCodes, bool) {
	entries := d[key]
	if len(entries) == 0 {
		return nil, false
	}
	d[key] = entries[1:]
	return entries[0], true
}

type walker struct {
	r       *pageReader
	decoded decodedShows
	fonts   map[fontKey]*fontFacts
	sources map[pdf.Ref]*pdf.FontResource
	marks   bool
	notes   backdropNotes
	page    rect
	margin  float64
	hidden  bool
}

func (r *pageReader) contrastWalk(holder *contentHolder, page rect, margin float64, state textState, decoded decodedShows) (runs []pdfRun, notes *backdropNotes, gap string) {
	w := &walker{
		r:       r,
		page:    page,
		margin:  margin,
		decoded: decoded,
		fonts:   map[fontKey]*fontFacts{},
		sources: r.fontSources,
	}
	runs, gap = w.walk(holder, state, 0, map[pdf.Ref]bool{}, markedInherit{})
	if !w.marks {
		return runs, nil, gap
	}
	return runs, &w.notes, gap
}

func (w *walker) walk(holder *contentHolder, state textState, depth int, active map[pdf.Ref]bool, inherited markedInherit) ([]pdfRun, string) {
	if depth > formDepthLimit {
		return nil, "form-depth"
	}
	budget := contentScanLimit
	scanner := pdf.NewContentScanner(holder.data, &budget)
	var runs []pdfRun
	if depth == 0 { // most texts of a page are in its own content
		shows := 0
		for _, codes := range w.decoded {
			shows += len(codes)
		}
		runs = make([]pdfRun, 0, shows)
	}
	var stack []textState
	var marked []markedSlot
	inheritedArtifact := inherited.artifactOpen()
	var path pathState
	inText, clipping := false, false
	compat := 0
	opState := opStatePage

	for {
		operator, operands, ok, err := scanner.Next()
		if err != nil {
			return nil, scanGap(err)
		}
		if !ok {
			break
		}
		plain := namesPlain(operands...)
		w.marks = w.marks || !marklessOperators[operator] || !plain
		w.notes.lost = w.notes.lost || !plain
		row, known := operatorTable[operator]
		if !known {
			if compat > 0 {
				w.notes.lost = true
				continue
			}
			return nil, "content-operator"
		}
		checked := operands
		if operator == "EI" {
			checked = []pdf.SyntaxValue{{Kind: "string"}}
		}
		if (operator == "scn" || operator == "SCN") && len(checked) == 0 {
			return nil, "colour-last-operand"
		}
		if !checkOperands(operator, row, opState, checked) {
			return nil, "content-operands"
		}
		if row.newState != 0 {
			opState = row.newState
		}
		w.notes.numbers(operands)

		switch operator {
		case "q":
			stack = append(stack, state)
			state.paint = w.notes.save(state.paint, len(stack))
		case "Q":
			if len(stack) == 0 {
				return nil, "restore-without-save"
			}
			state = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case "cm":
			m, ok := sixNumbers(operands)
			if !ok {
				return nil, "cm-operands"
			}
			state.ctm = matrixMul(m, state.ctm)
			w.notes.transform(state.paint, m, state.ctm)
		case "re", "m", "l", "c", "v", "y", "h":
			path.add(operator, operands, state.ctm)
			w.notes.construct(operator, operands, state.paint, state.ctm)
		case "W", "W*":
			state.seeThrough = state.seeThrough || w.clipsPage(path)
			clipping = true
		case "n", "f", "F", "f*", "S", "s", "B", "B*", "b", "b*":
			path = pathState{}
			w.notes.finish(operator, state.paint, state.ctm, slices.ContainsFunc(marked, markedSlot.hides), clipping)
			clipping = false
		case "gs":
			parameters, seeThrough := w.seeThroughState(holder, operands)
			state.seeThrough = state.seeThrough || seeThrough
			state.paint.mixed = state.paint.mixed || seeThrough
			if parameters.Kind != "dictionary" || !state.paint.setParameters(parameters) {
				w.notes.lost = true
			}
		case "w":
			state.paint.lineWidth = syntaxNumber(operands[0])
		case "M":
			state.paint.miter = syntaxNumber(operands[0])
		case "sh":
			w.notes.add(paint{area: everywhere, clip: state.paint.clip, margin: roundingError})
		case "BT":
			inText = true
			state.tm, state.tlm = matrixIdentity(), matrixIdentity()
		case "ET":
			inText = false
		case "Tf":
			if len(operands) != 2 || operands[0].Kind != "name" || !isSyntaxNumber(operands[1]) {
				return nil, "tf-operands"
			}
			state.fontName = operands[0].Name
			state.size = syntaxNumber(operands[1])
		case "Tr":
			if len(operands) != 1 || operands[0].Kind != "integer" || operands[0].Integer == nil {
				return nil, "tr-operands"
			}
			raw := *operands[0].Integer
			if raw < 0 || raw > 7 {
				return nil, "tr-range"
			}
			state.mode = int(raw) % 4
			state.seeThrough = state.seeThrough || raw > 3
			if raw > 3 {
				state.paint.exact = false
			}
		case "Tc", "Tw", "Tz", "Ts", "TL":
			if len(operands) != 1 || !isSyntaxNumber(operands[0]) {
				return nil, "text-state-operands"
			}
			value := syntaxNumber(operands[0])
			switch operator {
			case "Tc":
				state.charSpace = value
			case "Tw":
				state.wordSpace = value
			case "Tz":
				state.hScale = value
			case "Ts":
				state.rise = value
			case "TL":
				state.leading = value
			}
		case "Tm":
			m, ok := sixNumbers(operands)
			if !ok {
				return nil, "tm-operands"
			}
			state.tm, state.tlm = m, m
		case "Td", "TD":
			if len(operands) != 2 || !isSyntaxNumber(operands[0]) || !isSyntaxNumber(operands[1]) {
				return nil, "td-operands"
			}
			tx, ty := syntaxNumber(operands[0]), syntaxNumber(operands[1])
			if operator == "TD" {
				state.leading = -ty
			}
			state.tlm = matrixMul(matrix{1, 0, 0, 1, tx, ty}, state.tlm)
			state.tm = state.tlm
		case "T*":
			state.tlm = matrixMul(matrix{1, 0, 0, 1, 0, -state.leading}, state.tlm)
			state.tm = state.tlm
		case "Tj":
			if !inText || len(operands) != 1 || operands[0].Kind != "string" {
				return nil, "tj-operands"
			}
			if len(operands[0].Bytes) == 0 {
				break
			}
			run, gap := w.show(holder, &state, "Tj", operands[0].Bytes, 0, markedQuery{slots: marked, inherited: inheritedArtifact})
			if gap != "" {
				return nil, gap
			}
			runs = append(runs, run)
		case "'":
			if len(operands) != 1 || operands[0].Kind != "string" {
				return nil, "quote-operands"
			}
			state.tlm = matrixMul(matrix{1, 0, 0, 1, 0, -state.leading}, state.tlm)
			state.tm = state.tlm
			if len(operands[0].Bytes) == 0 {
				break
			}
			run, gap := w.show(holder, &state, "'", operands[0].Bytes, 0, markedQuery{slots: marked, inherited: inheritedArtifact})
			if gap != "" {
				return nil, gap
			}
			runs = append(runs, run)
		case "\"":
			if len(operands) != 3 || !isSyntaxNumber(operands[0]) || !isSyntaxNumber(operands[1]) || operands[2].Kind != "string" {
				return nil, "double-quote-operands"
			}
			state.wordSpace = syntaxNumber(operands[0])
			state.charSpace = syntaxNumber(operands[1])
			state.tlm = matrixMul(matrix{1, 0, 0, 1, 0, -state.leading}, state.tlm)
			state.tm = state.tlm
			if len(operands[2].Bytes) == 0 {
				break
			}
			run, gap := w.show(holder, &state, "\"", operands[2].Bytes, 0, markedQuery{slots: marked, inherited: inheritedArtifact})
			if gap != "" {
				return nil, gap
			}
			runs = append(runs, run)
		case "TJ":
			if len(operands) != 1 || operands[0].Kind != "array" {
				return nil, "tj-array-operands"
			}
			pending := 0.0
			elements := joinAdjacentStrings(operands[0].Array)
			for i := 0; i < len(elements); i++ {
				element := elements[i]
				switch {
				case isSyntaxNumber(element):
					pending += syntaxNumber(element)
					continue
				case element.Kind != "string":
					return nil, "tj-array-element"
				}
				if pending != 0 {
					move := -pending / 1000 * state.size * state.hScale / 100
					state.tm = matrixMul(matrix{1, 0, 0, 1, move, 0}, state.tm)
					pending = 0
				}
				adjustment := 0.0
				if i+1 < len(elements) && isSyntaxNumber(elements[i+1]) {
					adjustment = syntaxNumber(elements[i+1])
					i++
				}
				if len(element.Bytes) == 0 {
					pending += adjustment
					continue
				}
				run, gap := w.show(holder, &state, "TJ", element.Bytes, adjustment, markedQuery{slots: marked, inherited: inheritedArtifact})
				if gap != "" {
					return nil, gap
				}
				runs = append(runs, run)
			}
			if pending != 0 {
				move := -pending / 1000 * state.size * state.hScale / 100
				if isFinite(move) {
					state.tm = matrixMul(matrix{1, 0, 0, 1, move, 0}, state.tm)
				}
			}
		case "BDC", "BMC":
			if len(operands) == 0 || operands[0].Kind != "name" {
				return nil, "marked-operands"
			}
			marked = append(marked, markedSlot{artifact: operands[0].Name == "Artifact", optional: operands[0].Name == "OC"})
		case "EMC":
			if len(marked) == 0 {
				return nil, "marked-underflow"
			}
			marked = marked[:len(marked)-1]
		case "BX":
			compat++
		case "EX":
			if compat == 0 {
				return nil, "compatibility-underflow"
			}
			compat--
		case "BI":
		case "ID":
			w.notes.lost = true
			dict, ok := inlineDictionary(operands)
			if !ok {
				return nil, "inline-image-dictionary"
			}
			if _, err := scanner.InlineImageData(dict); err != nil {
				return nil, scanGap(err)
			}
		case "EI":
		case "cs", "CS":
			if len(operands) != 1 || operands[0].Kind != "name" {
				return nil, "cs-operands"
			}
			space, gap := w.resolveColourSpaceName(holder, operands[0].Name)
			if gap != "" {
				return nil, gap
			}
			if space == nil {
				return nil, "colour-space"
			}
			state.setSpace(operator == "cs", space)
			if operator == "cs" {
				state.paint.known, state.paint.pattern = false, space.kind == spacePattern
			}
		case "g", "G":
			if len(operands) != 1 || !isSyntaxNumber(operands[0]) {
				return nil, "gray-operands"
			}
			space, _ := deviceColourSpace("DeviceGray")
			state.setDeviceColour(operator == "g", space, []float64{syntaxNumber(operands[0])})
			if operator == "g" {
				state.paint.setFill(operands...)
			}
		case "rg", "RG":
			if len(operands) != 3 || !isSyntaxNumber(operands[0]) || !isSyntaxNumber(operands[1]) || !isSyntaxNumber(operands[2]) {
				return nil, "rgb-operands"
			}
			space, _ := deviceColourSpace("DeviceRGB")
			state.setDeviceColour(operator == "rg", space, []float64{syntaxNumber(operands[0]), syntaxNumber(operands[1]), syntaxNumber(operands[2])})
			if operator == "rg" {
				state.paint.setFill(operands...)
			}
		case "k", "K":
			if len(operands) != 4 || !isSyntaxNumber(operands[0]) || !isSyntaxNumber(operands[1]) || !isSyntaxNumber(operands[2]) || !isSyntaxNumber(operands[3]) {
				return nil, "cmyk-operands"
			}
			space, _ := deviceColourSpace("DeviceCMYK")
			state.setDeviceColour(operator == "k", space, []float64{syntaxNumber(operands[0]), syntaxNumber(operands[1]), syntaxNumber(operands[2]), syntaxNumber(operands[3])})
			if operator == "k" {
				state.paint.known, state.paint.pattern = false, false
			}
		case "sc", "SC", "scn", "SCN":
			fill := operator == "sc" || operator == "scn"
			components, pattern, gap := colourComponents(operands)
			if gap != "" {
				return nil, gap
			}
			state.setComponents(fill, components, pattern)
			if fill {
				state.paint.known, state.paint.pattern = false, pattern
			}
		case "Do":
			if len(operands) != 1 || operands[0].Kind != "name" {
				return nil, "do-operands"
			}
			formRuns, gap := w.invoke(holder, state, operands[0].Name, depth, active, markedInherit{slots: marked, outer: &inherited})
			if gap != "" {
				return nil, gap
			}
			runs = append(runs, formRuns...)
			if w.hidden {
				runs, w.hidden = nil, false
			}
		}
	}
	return runs, ""
}

func scanGap(err error) string {
	if errors.Is(err, pdf.ErrContentBudget) {
		return "content-budget"
	}
	switch err.Error() {
	case "content_limit", "inline_byte_limit", "inline_decode_limit":
		return "content-budget"
	case "inline_extent_unsupported", "inline_geometry_unsupported":
		return "inline-image-unsupported"
	}
	return "content-scan"
}

func colourComponents(operands []pdf.SyntaxValue) (components []float64, pattern bool, gap string) {
	for i, operand := range operands {
		if i == len(operands)-1 && operand.Kind == "name" {
			pattern = true
			continue
		}
		if !isSyntaxNumber(operand) {
			return nil, false, "colour-components"
		}
		components = append(components, syntaxNumber(operand))
	}
	return components, pattern, ""
}

func (w *walker) invoke(holder *contentHolder, state textState, name string, depth int, active map[pdf.Ref]bool, inherited markedInherit) ([]pdfRun, string) {
	raw, value, found, err := w.rawResource(holder, "XObject", name)
	if err != nil || !found {
		return nil, "xobject"
	}
	subtype, present, err := w.r.entry(value, "Subtype", "xobject-subtype")
	if err != nil || !present || subtype.Kind != "name" {
		return nil, "xobject-subtype"
	}
	if subtype.Name == "Image" {
		w.hidden = w.hidesPage(value, state, inherited.slots)
		w.notes.image(state.paint, state.ctm)
	}
	if subtype.Name != "Form" {
		return nil, ""
	}
	ref := raw.Ref
	if ref == nil {
		return nil, "xobject-form"
	}
	if active[*ref] {
		return nil, "form-cycle"
	}
	active[*ref] = true
	defer delete(active, *ref)
	data, err := w.r.streamData(raw, "form")
	if err != nil {
		return nil, "form-stream"
	}
	resources := value
	if own, present, err := w.r.entry(value, "Resources", "form-resources"); err == nil && present {
		if own.Kind != "dictionary" {
			return nil, "form-resources"
		}
		resources = own
	} else if err != nil {
		return nil, "form-resources"
	} else {
		return nil, "form-resources-absent"
	}
	formHolder := &contentHolder{label: holder.label, resources: &resources, data: data}
	formState := state
	formState.font, formState.fontName = nil, ""
	formState.mode = 0
	formState.seeThrough = true
	formState.paint = w.notes.save(state.paint, 0)
	formState.paint.exact = false // its box, which is not looked at, clips it
	formState.tm, formState.tlm = matrixIdentity(), matrixIdentity()
	if mVal, present, err := w.r.entry(value, "Matrix", "form-matrix"); err == nil && present {
		composed, ok := sixNumbersValue(mVal)
		if !ok {
			return nil, "form-matrix"
		}
		w.notes.numbers(mVal.Array)
		formState.ctm = matrixMul(composed, state.ctm)
		w.notes.transform(formState.paint, composed, formState.ctm)
	} else if err != nil {
		return nil, "form-matrix"
	}
	runs, gap := w.walk(formHolder, formState, depth+1, active, inherited)
	for i := range runs {
		runs[i].formDepth = depth + 1
	}
	return runs, gap
}

func (w *walker) rawResource(holder *contentHolder, category, name string) (pdf.SyntaxValue, pdf.SyntaxValue, bool, error) {
	if holder.resources == nil {
		return pdf.SyntaxValue{}, pdf.SyntaxValue{}, false, readGap("%s", holder.absentResources)
	}
	categoryDict, present, err := w.r.entry(*holder.resources, category, "resource-category")
	if err != nil || !present || categoryDict.Kind != "dictionary" {
		return pdf.SyntaxValue{}, pdf.SyntaxValue{}, false, readGap("resource-category")
	}
	raw, found := categoryDict.Dict[name]
	if !found {
		return pdf.SyntaxValue{}, pdf.SyntaxValue{}, false, nil
	}
	value, err := w.r.value(raw)
	if err != nil {
		return pdf.SyntaxValue{}, pdf.SyntaxValue{}, false, err
	}
	if value.Kind == "null" {
		return pdf.SyntaxValue{}, pdf.SyntaxValue{}, false, readGap("resource-entry-null")
	}
	return raw, value, true, nil
}

func (w *walker) show(holder *contentHolder, state *textState, operator string, data []byte, adjustment float64, marked markedQuery) (pdfRun, string) {
	run := pdfRun{artifact: marked.artifactOpen(), mode: state.mode}
	if len(data) == 0 {
		return run, ""
	}
	font, gap := w.font(holder, state.fontName)
	if gap != "" {
		return run, gap
	}
	width := codeBytesPerCode(font)
	if width == 0 {
		return run, "font-code-width"
	}
	codes, ok := splitCodes(data, width)
	if !ok {
		return run, "code-split"
	}
	decoded, found := w.decoded.take(showKey{state.fontName, operator, string(data)})
	if !found || len(decoded.Codes) != len(codes) {
		return run, "text-decoder"
	}
	glyphText := make([]string, len(codes))
	var builder strings.Builder
	for i, code := range decoded.Codes {
		text, decided := runCodeText(font, code)
		if !decided {
			run.textUndecided = true
		}
		glyphText[i] = text
		builder.WriteString(text)
	}
	run.text = builder.String()
	if isNullOrWhitespace(&run.text) || run.artifact || run.mode == renderModeInvisible {
		// ISO 32000-1, 9.4.4 advances the text matrix for every glyph shown,
		// including whitespace, artifact, and invisible (mode 3) runs.
		advances := make([]float64, len(codes))
		advanceSpaces := 0
		for i, code := range codes {
			advances[i] = font.codeAdvance(code)
			if width == 1 && code == 32 {
				advanceSpaces++
			}
		}
		translation := advanceTranslation(advances, adjustment, advanceSpaces, *state)
		if isFinite(translation) {
			next := matrixMul(matrix{1, 0, 0, 1, translation, 0}, state.tm)
			if isFinite(next[0], next[1], next[2], next[3], next[4], next[5]) {
				state.tm = next
			}
		}
		return run, ""
	}
	if !font.metricsKnown {
		return run, "font-box"
	}
	advances := make([]float64, len(codes))
	for i, code := range codes {
		if !font.advanceKnown(code) {
			return run, "font-widths-range"
		}
		advances[i] = font.codeAdvance(code)
	}
	if state.size == 0 {
		return run, "zero-size"
	}
	m := textMatrixFor(*state)
	run.effective = effectiveSize(m)
	run.bold = font.bold
	run.type3 = font.type3
	glyphs := make([]pdfGlyph, len(codes))
	running := state.tm
	for i, code := range codes {
		spaces := 0
		if width == 1 && code == 32 {
			spaces = 1
		}
		advance := (advances[i]*state.size + state.charSpace + float64(spaces)*state.wordSpace) * state.hScale / 100
		charMatrix := matrixMul(matrixMul(matrix{state.size * state.hScale / 100, 0, 0, state.size, 0, state.rise}, running), state.ctm)
		charCorners := transformedCorners(boxCorners(font.descent, advances[i], font.ascent), charMatrix)
		box, ok := deviceBoxOf(charCorners)
		if !ok {
			return run, "glyph-box"
		}
		glyphs[i] = pdfGlyph{text: &glyphText[i], box: box}
		running = matrixMul(matrix{1, 0, 0, 1, advance, 0}, running)
	}
	run.glyphs = glyphs

	advanceSpaces := 0
	for _, code := range codes {
		if width == 1 && code == 32 {
			advanceSpaces++
		}
	}
	runWidth := runBoxWidth(advances, runBoxSpaces(codes), *state)
	runCorners := transformedCorners(boxCorners(font.descent, runWidth, font.ascent), m)
	rectangle, ok := boundingRect(runCorners)
	if !ok {
		return run, "text-box"
	}
	run.textBox = rectangle

	var colour colourState
	switch state.mode {
	case 0:
		colour = state.fill
	case 1, 2:
		colour = state.stroke
	default:
		return run, "colour-branch"
	}
	converted, ok := colour.converted()
	if !ok || colour.space == nil {
		return run, "text-colour"
	}
	if refuseChannel(converted) {
		return run, "text-channel-precondition"
	}
	run.colour, run.colourOK = converted, true

	translation := advanceTranslation(advances, adjustment, advanceSpaces, *state)
	state.tm = matrixMul(matrix{1, 0, 0, 1, translation, 0}, state.tm)
	return run, ""
}

func runCodeText(font *fontFacts, code pdf.TextCode) (string, bool) {
	switch {
	case code.Unicode != nil:
		return strings.ReplaceAll(*code.Unicode, "\u0000", ""), true
	case code.GlyphName != nil:
		return strings.ReplaceAll(glyphNameUnicode(string(code.GlyphName)), "\u0000", ""), true
	}
	return font.alternativeText(code)
}

func runBoxSpaces(codes []uint32) int {
	spaces := 0
	for index, code := range codes {
		if code == 32 && index != len(codes)-1 {
			spaces++
		}
	}
	return spaces
}

type markedInherit struct {
	slots []markedSlot
	outer *markedInherit
}

func (m markedInherit) artifactOpen() bool {
	for cur := &m; cur != nil; cur = cur.outer {
		if artifactOpen(cur.slots) {
			return true
		}
	}
	return false
}

type markedQuery struct {
	slots     []markedSlot
	inherited bool
}

func (q markedQuery) artifactOpen() bool { return q.inherited || artifactOpen(q.slots) }

func artifactOpen(marked []markedSlot) bool {
	for _, slot := range marked {
		if slot.artifact {
			return true
		}
	}
	return false
}

func isSyntaxNumber(v pdf.SyntaxValue) bool { return v.Kind == "integer" || v.Kind == "real" }

func syntaxNumber(v pdf.SyntaxValue) float64 {
	if v.Integer != nil {
		return float64(*v.Integer)
	}
	return v.Number
}

func sixNumbers(operands []pdf.SyntaxValue) (matrix, bool) {
	if len(operands) != 6 {
		return matrix{}, false
	}
	var m matrix
	for i, operand := range operands {
		if !isSyntaxNumber(operand) {
			return matrix{}, false
		}
		m[i] = syntaxNumber(operand)
	}
	return m, true
}

func sixNumbersValue(v pdf.SyntaxValue) (matrix, bool) {
	if v.Kind != "array" || len(v.Array) != 6 {
		return matrix{}, false
	}
	return sixNumbers(v.Array)
}

func joinAdjacentStrings(items []pdf.SyntaxValue) []pdf.SyntaxValue {
	adjacent := false
	for i := 1; i < len(items) && !adjacent; i++ {
		adjacent = items[i-1].Kind == "string" && items[i].Kind == "string"
	}
	if !adjacent {
		return items
	}
	joined := make([]pdf.SyntaxValue, 0, len(items))
	var run []byte
	open := false
	for _, item := range items {
		if item.Kind == "string" {
			run = append(run, item.Bytes...)
			open = true
			continue
		}
		if open {
			joined = append(joined, pdf.SyntaxValue{Kind: "string", Bytes: run})
			run, open = nil, false
		}
		joined = append(joined, item)
	}
	if open {
		joined = append(joined, pdf.SyntaxValue{Kind: "string", Bytes: run})
	}
	return joined
}

func textMatrixFor(state textState) matrix {
	sizeMatrix := matrix{state.size * state.hScale / 100, 0, 0, state.size, 0, state.rise}
	return matrixMul(matrixMul(sizeMatrix, state.tm), state.ctm)
}

func effectiveSize(m matrix) float64 {
	x0, y0 := matrixPoint(m, 0, 0)
	x1, y1 := matrixPoint(m, 0, 1)
	return math.Sqrt((x1-x0)*(x1-x0) + (y1-y0)*(y1-y0))
}

func boxCorners(bottom, width, top float64) [4][2]float64 {
	return [4][2]float64{{0, bottom}, {width, bottom}, {width, top}, {0, top}}
}

func transformedCorners(corners [4][2]float64, m matrix) [4][2]float64 {
	var out [4][2]float64
	for i, corner := range corners {
		x, y := matrixPoint(m, corner[0], corner[1])
		out[i] = [2]float64{x, y}
	}
	return out
}

func boundingRect(corners [4][2]float64) (*rect, bool) {
	left, top := corners[0][0], corners[0][1]
	right, bottom := left, top
	for _, corner := range corners[1:] {
		left = math.Min(left, corner[0])
		top = math.Min(top, corner[1])
		right = math.Max(right, corner[0])
		bottom = math.Max(bottom, corner[1])
	}
	if !isFinite(left, top, right, bottom) {
		return nil, false
	}
	return &rect{left: left, top: top, right: right, bottom: bottom}, true
}

func deviceBoxOf(corners [4][2]float64) (deviceBox, bool) {
	left, top := corners[0][0], corners[0][1]
	right, bottom := left, top
	for _, corner := range corners[1:] {
		left = math.Min(left, corner[0])
		top = math.Min(top, corner[1])
		right = math.Max(right, corner[0])
		bottom = math.Max(bottom, corner[1])
	}
	if !isFinite(left, top, right, bottom) {
		return deviceBox{}, false
	}
	return deviceBox{X: left, Y: top, Width: right - left, Height: bottom - top}, true
}

func runBoxWidth(advances []float64, spaces int, state textState) float64 {
	if state.size == 0 {
		return 0
	}
	sum := 0.0
	for _, advance := range advances {
		sum += advance
	}
	n := len(advances)
	return (sum*state.size + float64(n-1)*state.charSpace + float64(spaces)*state.wordSpace) / state.size
}

func advanceTranslation(advances []float64, adjustment float64, spaces int, state textState) float64 {
	sum := 0.0
	for _, advance := range advances {
		sum += advance
	}
	return ((sum-adjustment/1000)*state.size + float64(len(advances))*state.charSpace +
		float64(spaces)*state.wordSpace) * state.hScale / 100
}

func codeBytesPerCode(font *fontFacts) int {
	if font == nil {
		return 0
	}
	if font.cid {
		return 2
	}
	return 1
}

func splitCodes(data []byte, width int) ([]uint32, bool) {
	if width <= 0 || len(data)%width != 0 {
		return nil, false
	}
	codes := make([]uint32, 0, len(data)/width)
	for i := 0; i < len(data); i += width {
		var code uint32
		for _, b := range data[i : i+width] {
			code = code<<8 | uint32(b)
		}
		codes = append(codes, code)
	}
	return codes, true
}

func isUnicodeWhitespace(codePoint rune) bool {
	switch {
	case codePoint >= '\u0009' && codePoint <= '\u000d':
		return true
	case codePoint == '\u0020' || codePoint == '\u0085' || codePoint == '\u00a0':
		return true
	case codePoint == '\u1680':
		return true
	case codePoint >= '\u2000' && codePoint <= '\u200a':
		return true
	case codePoint == '\u2028' || codePoint == '\u2029' || codePoint == '\u202f',
		codePoint == '\u205f' || codePoint == '\u3000':
		return true
	default:
		return false
	}
}

func isNullOrWhitespace(text *string) bool {
	if text == nil {
		return true
	}
	for _, codePoint := range *text {
		if !isUnicodeWhitespace(codePoint) {
			return false
		}
	}
	return true
}
