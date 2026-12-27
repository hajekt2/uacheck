package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Read opens PDF syntax without validation, optimization, rendering or network.
// Parser recovery and success do not establish accessibility or conformance.
func Read(ctx context.Context, data []byte) (*Document, error) {
	return ReadWithLimits(ctx, data, DefaultLimits())
}

// ReadStructure adds bounded structure/navigation and content syntax.
// It does not project accessibility roles or change validation admission.
func ReadStructure(ctx context.Context, data []byte) (*Document, error) {
	doc, err := Read(ctx, data)
	if err != nil {
		return nil, err
	}
	doc.Structure, err = doc.StructureSyntax(ctx)
	if err != nil {
		return nil, err
	}
	doc.Content, err = doc.ContentSyntax(ctx, doc.Structure)
	if err != nil {
		return nil, err
	}
	doc.Navigation, err = doc.NavigationSyntax(ctx, doc.Structure, doc.Content)
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func ReadWithLimits(ctx context.Context, data []byte, limits Limits) (*Document, error) {
	if limits.Timeout <= 0 || limits.Bytes <= 0 || limits.Pages <= 0 || limits.Nodes <= 0 || limits.Objects < 0 || limits.Depth <= 0 || limits.Depth > 256 {
		return nil, fmt.Errorf("invalid PDF limits")
	}
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(len(data)) > limits.Bytes {
		return nil, limitError("input byte limit exceeded")
	}
	// ObjectBytes may outlive this call, so source bytes must be reader-owned.
	data = bytes.Clone(data)
	if err := checkXRefStreamObjectLimit(ctx, data, limits); err != nil {
		return nil, err
	}
	cpu, err := api.ReadContext(ctx, &contextReader{ctx: ctx, Reader: bytes.NewReader(data)}, readConfiguration(limits))
	if err != nil {
		return nil, readerError(err)
	}
	doc := &Document{CatalogRef: objectRef(cpu.Root), InfoRef: objectRef(cpu.Info), EncryptRef: objectRef(cpu.Encrypt), Pages: []Page{}, Objects: []ObjectSource{}, pageTreeRefs: []Ref{},
		Provenance:              Provenance{Replacements: []Replacement{}, Saturated: []SaturatedSource{}, SaturatedTrailerKeys: []string{}, RevisionLineageReason: "no_repair_not_requested"},
		refusedStreams:          map[Ref]int64{},
		refusedLimitStreams:     map[Ref]int64{},
		syntaxCache:             &syntaxObjectCache{values: make(map[Ref]syntaxCacheEntry)},
		objectStreamPrologCache: &objectStreamPrologCache{values: make(map[int][]byte)},
		decoded:                 &decodedStreams{values: make(map[Ref]decodedStream)}}
	w := &walker{ctx: ctx, cpu: cpu, limits: limits, checkInput: data, doc: doc, pages: map[Ref]bool{}, active: map[Ref]bool{}}
	if cpu.Encrypt != nil {
		encryptionWalker := *w
		encryptionWalker.nodes = 0
		if ok, err := encryptionWalker.effectiveReferencesMatch(*cpu.Encrypt, 0); err != nil {
			return nil, err
		} else if !ok {
			return nil, fmt.Errorf("encryption_reference_mismatch")
		}
		if ok, err := encryptionWalker.effectiveSourceReferencesMatch(*objectRef(cpu.Encrypt),
			[]string{"Filter", "SubFilter", "V", "R", "Length", "CF", "StmF", "StrF", "EFF", "EncryptMetadata", "O", "U", "OE", "UE", "P", "Perms"}, 0); err != nil {
			return nil, err
		} else if !ok {
			return nil, fmt.Errorf("encryption_reference_mismatch")
		}
		encryption, err := cpu.EncryptDict()
		if err != nil {
			return nil, readerError(err)
		}
		handler, _, err := cpu.DereferenceNameEntry(encryption, "Filter")
		if err != nil {
			return nil, readerError(err)
		}
		if handler == nil || handler.Value() != "Standard" {
			return nil, fmt.Errorf("security_handler_unsupported")
		}
		if cpu.E != nil && cpu.E.V >= 4 {
			for _, key := range []string{"StmF", "StrF", "EFF"} {
				name, _, err := cpu.DereferenceNameEntry(encryption, key)
				if err != nil {
					return nil, readerError(err)
				}
				if name != nil && !encryptionWalker.effectiveNamedCryptFilterSupported(name.Value(), key == "EFF", 0) {
					return nil, fmt.Errorf("encryption_crypt_filter_unsupported")
				}
			}
		}
	}
	catalog, err := cpu.Catalog()
	if err != nil {
		return nil, err
	}
	// The trailer /Root is resolved by the parser, outside the syntax readers, so
	// its reference is kept for PageTreeReferences.
	if doc.CatalogRef != nil {
		w.treeRefs = append(w.treeRefs, *doc.CatalogRef)
	}
	if err := w.pageTree(catalog["Pages"], 0); err != nil {
		return nil, err
	}
	if len(cpu.Table) > w.limits.maxObjects() {
		return nil, limitError("PDF object count limit exceeded")
	}
	keys := make([]int, 0, len(cpu.Table))
	for number := range cpu.Table {
		if err := w.ctx.Err(); err != nil {
			return nil, err
		}
		keys = append(keys, number)
	}
	sort.Ints(keys)
	for _, number := range keys {
		if err := w.ctx.Err(); err != nil {
			return nil, err
		}
		entry := cpu.Table[number]
		if entry != nil {
			doc.Objects = append(doc.Objects, ObjectSource{Object: number, Generation: copyPointer(entry.Generation), Offset: copyPointer(entry.Offset), Free: entry.Free, Stream: copyPointer(entry.ObjectStream), StreamIndex: copyPointer(entry.ObjectStreamInd)})
		}
	}
	if log := cpu.Discards; log != nil {
		for _, r := range log.Records {
			if err := w.budget(0); err != nil {
				return nil, err
			}
			doc.Provenance.Replacements = append(doc.Provenance.Replacements, Replacement{Object: r.ObjectNumber, Offset: r.Offset, Path: append([]string{}, r.Path...), Kind: r.Kind, Trailer: r.Trailer})
		}
		for site := range log.Saturated {
			if err := w.budget(0); err != nil {
				return nil, err
			}
			doc.Provenance.Saturated = append(doc.Provenance.Saturated, SaturatedSource{Object: site.ObjectNumber, Offset: site.Offset})
		}
		sort.Slice(doc.Provenance.Saturated, func(i, j int) bool {
			a, b := doc.Provenance.Saturated[i], doc.Provenance.Saturated[j]
			if a.Object != b.Object {
				return a.Object < b.Object
			}
			return a.Offset < b.Offset
		})
		for key := range log.SaturatedTrailerKeys {
			if err := w.budget(0); err != nil {
				return nil, err
			}
			doc.Provenance.SaturatedTrailerKeys = append(doc.Provenance.SaturatedTrailerKeys, key)
		}
		sort.Strings(doc.Provenance.SaturatedTrailerKeys)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Fact observation has its own bounded work counter. It must not spend
	// the source accessors' independent work budgets.
	factWalker := *w
	factWalker.nodes = 0
	doc.Facts, err = factWalker.effectiveFacts()
	if err != nil {
		return nil, err
	}
	doc.reader = w
	doc.pageTreeRefs = w.treeRefs
	if err := doc.refuseUnreadEncryption(ctx); err != nil {
		return nil, err
	}
	return doc, nil
}

func copyPointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// ObjectBytes returns the selected object's bounded physical syntax. Streams
// expose their dictionary prefix only, never their payload. Unknown physical
// identity returns known=false; it does not become an absence or a verdict.
func (d *Document) ObjectBytes(ctx context.Context, ref Ref) (data []byte, known bool, err error) {
	if d == nil || d.reader == nil {
		return nil, false, fmt.Errorf("missing PDF reader")
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	p := objectRawProof{w: &w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(ref)
	if err != nil || !known {
		return nil, known, err
	}
	return append([]byte{}, node.data...), true, nil
}

// Checking each Read and Seek also covers pdfcpu reads without context checks.
// Decoding remains bounded and cooperative; no abandoned parser goroutine exists.
type contextReader struct {
	ctx context.Context
	*bytes.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
func (r *contextReader) Seek(offset int64, whence int) (int64, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Seek(offset, whence)
}

func objectRef(o types.Object) *Ref {
	switch r := o.(type) {
	case types.IndirectRef:
		return &Ref{Object: r.ObjectNumber.Value(), Generation: r.GenerationNumber.Value()}
	case *types.IndirectRef:
		if r != nil {
			return objectRef(*r)
		}
	}
	return nil
}

type walker struct {
	ctx                  context.Context
	certificateRequested bool
	cpu                  *model.Context
	limits               Limits
	doc                  *Document
	checkInput           []byte
	nodes                int
	pages                map[Ref]bool
	active               map[Ref]bool
	// treeRefs holds every reference the bounded page-tree walk read through the
	// parser: the catalog root, each intermediate Pages node and each page child.
	// The walk resolves them with the parser, so they reach no syntax cache and
	// PageTreeReferences needs them kept here.
	treeRefs []Ref
	// work is set for a content read, and while a meter counts.
	work    *contentWork
	metered bool
	// rawTooLong is set when a raw syntax read reaches its byte limit.
	rawTooLong bool
}

func (w *walker) budget(depth int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if depth > w.limits.Depth {
		return limitError("PDF traversal depth limit exceeded")
	}
	w.nodes++
	if w.nodes > w.limits.Nodes {
		return limitError("PDF traversal node limit exceeded")
	}
	return w.spend(1)
}

// PageTreeReferences returns the references that the bounded page-tree walk and the
// trailer /Root read through the parser: the catalog root, every intermediate Pages
// node, every page child and their indirect Type, Count and Kids values. Those reads
// happen outside the syntax readers, so a caller that must know every object a page
// depends on needs them as well.
func (d *Document) PageTreeReferences() []Ref { return d.pageTreeRefs }

// This is a bounded syntactic page-tree walk, not an accessibility collector.
// It preserves page/count/cycle safety without languages, roles or ownership joins.
func (w *walker) pageTree(o types.Object, depth int) error {
	if err := w.budget(depth); err != nil {
		return err
	}
	ref := objectRef(o)
	if ref == nil {
		return fmt.Errorf("page tree requires indirect references")
	}
	w.treeRefs = append(w.treeRefs, *ref)
	if w.active[*ref] {
		return fmt.Errorf("page tree cycle at %+v", *ref)
	}
	w.active[*ref] = true
	defer delete(w.active, *ref)
	dict, err := w.cpu.DereferenceDict(o)
	if err != nil {
		return err
	}
	// A node's own /Type, /Count and /Kids values are resolved through the parser
	// too, so an indirect value reaches no syntax cache.
	w.treeReference(dict["Type"])
	w.treeReference(dict["Count"])
	w.treeReference(dict["Kids"])
	t, err := w.cpu.Dereference(dict["Type"])
	if err != nil {
		return err
	}
	switch t {
	case types.Name("Page"):
		if w.pages[*ref] {
			return fmt.Errorf("duplicate page reference %+v", *ref)
		}
		if len(w.doc.Pages) >= w.limits.Pages {
			return limitError("page limit exceeded")
		}
		w.pages[*ref] = true
		w.doc.Pages = append(w.doc.Pages, Page{Index: len(w.doc.Pages), ObjectRef: *ref})
	case types.Name("Pages"):
		w.doc.PageNodes = append(w.doc.PageNodes, *ref)
		count, err := w.cpu.DereferenceInteger(dict["Count"])
		if err != nil {
			return err
		}
		if count != nil && int(*count) > w.limits.Pages {
			return limitError("declared page limit exceeded")
		}
		kids, err := w.cpu.DereferenceArray(dict["Kids"])
		if err != nil {
			return err
		}
		before := len(w.doc.Pages)
		for _, kid := range kids {
			if err := w.pageTree(kid, depth+1); err != nil {
				return err
			}
		}
		if kids == nil || count == nil || int(*count) != len(w.doc.Pages)-before {
			w.doc.PageCountMismatch = true
		}
	default:
		return fmt.Errorf("unexpected page tree type %v", t)
	}
	return nil
}

// treeReference keeps an indirect page-tree value the parser resolves, so
// PageTreeReferences returns it. A direct value holds no reference and is skipped.
func (w *walker) treeReference(o types.Object) {
	if ref := objectRef(o); ref != nil {
		w.treeRefs = append(w.treeRefs, *ref)
	}
}

func readConfiguration(limits Limits) *model.Configuration {
	conf := model.NewStatelessConfiguration()
	conf.Offline = true
	conf.UserPW, conf.OwnerPW = "", ""
	// Strict object loading propagates parse/resource failures, without invoking
	// conformance validation. Parser-selected objects may still include recovery.
	conf.ValidationMode = model.ValidationStrict
	conf.Limits.MaxInputBytes = limits.Bytes
	conf.Limits.MaxStreamBytes = limits.Bytes
	conf.Limits.MaxDecodeBytes = limits.Bytes
	conf.Limits.MaxObjectBytes = min(limits.Bytes, 4<<20)
	objects := limits.maxObjects()
	conf.Limits.MaxObjectCount = objects
	conf.Limits.MaxObjectStreamCount = objects
	conf.Limits.MaxXRefEntries = objects
	conf.Limits.MaxObjectStreamFirst = min(limits.Bytes, 4<<20)
	conf.Limits.MaxRecursionDepth = limits.Depth
	conf.RecordDiscardedTokens = true
	conf.DiscardRecordLimit = objects
	return conf
}

// Authentication errors are explicit, content-free refusal keys. The reader
// never requests credentials or writes a decrypted copy.
func readerError(err error) error {
	switch {
	case errors.Is(err, pdfcpu.ErrWrongPassword), errors.Is(err, pdfcpu.ErrOwnerPasswordRequired):
		return &readerRefusal{code: ErrPassword.Error(), kind: ErrPassword, cause: err}
	case errors.Is(err, pdfcpu.ErrUnsupportedEncryptionFeature):
		return &readerRefusal{code: "security_handler_or_encryption_unsupported", cause: err}
	case errors.Is(err, pdfcpu.ErrMalformedEncryption):
		return &readerRefusal{code: "encryption_invalid", cause: err}
	case errors.Is(err, pdfcpu.ErrCorruptHeader):
		// The parser found no %PDF- header with its version, or the input ends
		// right after one: say so in the reader's terms, not the parser's.
		return &readerRefusal{code: ErrNotPDF.Error(), kind: ErrNotPDF, cause: err}
	case errors.Is(err, model.ErrMaxRecursionDepthExceeded):
		return limitError("PDF recursion depth limit exceeded")
	case errors.Is(err, model.ErrInputSizeLimit):
		return limitError("input byte limit exceeded")
	case errors.Is(err, filter.ErrDecodeLimitExceeded):
		return limitError("PDF stream byte limit exceeded")
	default:
		if limitErr := classifyParserLimitError(err); limitErr != nil {
			return limitErr
		}
		return err
	}
}

// Anchored parser resource-limit messages produced by pdfcpu. Matching only
// exact unwrapped error strings prevents attacker-controlled PDF bytes echoed
// in syntax errors (such as missing-trailer diagnostics) from spoofing ErrLimit.
var (
	reXRefRangeLimit      = regexp.MustCompile(`^xref subsection object range exceeds limit \d+: corrupt xref subsection$`)
	reXRefEntryLimit      = regexp.MustCompile(`^xref entry count (?:\d+ )?exceeds limit \d+$`)
	reTrailerSizeLimit    = regexp.MustCompile(`^trailer Size \d+ exceeds limit \d+: corrupt trailer dict$`)
	reXRefStreamSizeLimit = regexp.MustCompile(`^"Size" \d+ exceeds limit \d+$`)
	reObjStmHeaderLimit   = regexp.MustCompile(`^object stream (?:N|First) \d+ exceeds limit \d+$`)
	reObjStmCountLimit    = regexp.MustCompile(`^object stream object count \d+ exceeds limit \d+: object stream object count limit exceeded$`)
)

// classifyParserLimitError reports parser resource-limit refusals honestly as
// ErrLimit rather than leaking misleading corruption wording (such as "corrupt
// xref subsection") for valid files that exceed reader bounds.
func classifyParserLimitError(err error) error {
	for e := err; e != nil; e = errors.Unwrap(e) {
		msg := e.Error()
		switch {
		case reXRefRangeLimit.MatchString(msg),
			reXRefEntryLimit.MatchString(msg),
			reTrailerSizeLimit.MatchString(msg),
			reXRefStreamSizeLimit.MatchString(msg):
			return limitError("PDF cross-reference object limit exceeded")
		case reObjStmHeaderLimit.MatchString(msg),
			reObjStmCountLimit.MatchString(msg),
			msg == "object stream object count limit exceeded":
			return limitError("PDF object stream limit exceeded")
		case msg == "object buffer limit exceeded":
			return limitError("PDF object size limit exceeded")
		case msg == "object read budget exceeded":
			return limitError("PDF reader limit exceeded")
		}
	}
	return nil
}

// checkXRefStreamObjectLimit detects cross-reference streams whose declared
// /Size or /Index exceeds limits.maxObjects() before pdfcpu runs. Without this
// check, pdfcpu's xref-stream fallback bypasses the limit error and attempts a
// raw scan that fails with a misleading missing-root error on compressed files.
func checkXRefStreamObjectLimit(ctx context.Context, data []byte, limits Limits) error {
	headerLimit := min(len(data), 1024)
	offExtra := bytes.Index(data[:headerLimit], []byte("%PDF-"))
	if offExtra < 0 {
		return nil
	}
	offset, _, err := classicStartXRef(data)
	if err != nil {
		return nil
	}
	maxObjects := limits.maxObjects()
	w := &walker{ctx: ctx, limits: limits, checkInput: data}
	visited := map[int64]bool{}

	inspectXRefStream := func(absOff int64) (prev int64, hasPrev bool, limitErr error) {
		if absOff < 0 || absOff >= int64(len(data)) || visited[absOff] {
			return 0, false, nil
		}
		visited[absOff] = true
		l := objectRawLexer{w: w, data: data[absOff:], skipNestedCharges: true}
		w1, err := l.word()
		if err != nil {
			return 0, false, nil
		}
		n, err1 := strconv.Atoi(w1)
		w2, err2 := l.word()
		g, err3 := strconv.Atoi(w2)
		w3, err4 := l.word()
		if err1 != nil || n <= 0 || err2 != nil || err3 != nil || g < 0 || g > 65535 || err4 != nil || w3 != "obj" {
			return 0, false, nil
		}
		node, err := l.value(0)
		if err != nil || node.kind != 'd' {
			return 0, false, nil
		}
		o, err := strictSyntax(w, node)
		if err != nil {
			return 0, false, nil
		}
		d, ok := o.(types.Dict)
		if !ok {
			return 0, false, nil
		}
		if typ, ok := d["Type"].(types.Name); !ok || typ != "XRef" {
			return 0, false, nil
		}
		if size, ok := d["Size"].(types.Integer); ok && int(size) > maxObjects {
			return 0, false, limitError("PDF cross-reference object limit exceeded")
		}
		// pdfcpu enforces MaxXRefEntries per cross-reference stream section,
		// not summed across incremental /Prev revisions.
		sectionEntries := 0
		if idx, ok := d["Index"].(types.Array); ok && len(idx) >= 2 && len(idx)%2 == 0 {
			for i := 0; i < len(idx); i += 2 {
				start, ok1 := idx[i].(types.Integer)
				count, ok2 := idx[i+1].(types.Integer)
				if !ok1 || !ok2 || start < 0 || count < 0 {
					return 0, false, nil
				}
				if int(start) > maxObjects || int(count) > maxObjects-int(start) || int(count) > maxObjects-sectionEntries {
					return 0, false, limitError("PDF cross-reference object limit exceeded")
				}
				sectionEntries += int(count)
			}
		}
		if p, ok := d["Prev"].(types.Integer); ok && p >= 0 {
			return int64(p), true, nil
		}
		return 0, false, nil
	}

	for range limits.Depth {
		if err := ctx.Err(); err != nil {
			return err
		}
		absOff := offset + int64(offExtra)
		if absOff < 0 || absOff >= int64(len(data)) || visited[absOff] {
			return nil
		}
		l := objectRawLexer{w: w, data: data[absOff:], skipNestedCharges: true}
		firstWord, err := l.word()
		if err != nil {
			return nil
		}
		if firstWord == "xref" {
			// Scan a small classic xref table to reach its trailer so hybrid
			// /XRefStm and incremental /Prev links to xref streams are checked.
			visited[absOff] = true
			for {
				tok, err := l.word()
				if err != nil {
					return nil
				}
				if tok == "trailer" {
					break
				}
				if _, err := strconv.Atoi(tok); err != nil {
					return nil
				}
				cntWord, err := l.word()
				if err != nil {
					return nil
				}
				cnt, err := strconv.Atoi(cntWord)
				if err != nil || cnt < 0 || cnt > limits.Nodes {
					return nil
				}
				for range cnt {
					if err := w.budget(0); err != nil {
						return nil
					}
					for range 3 {
						if _, err := l.word(); err != nil {
							return nil
						}
					}
				}
			}
			node, err := l.value(0)
			if err != nil || node.kind != 'd' {
				return nil
			}
			o, err := strictSyntax(w, node)
			if err != nil {
				return nil
			}
			d, ok := o.(types.Dict)
			if !ok {
				return nil
			}
			if stmOff, ok := d["XRefStm"].(types.Integer); ok && stmOff >= 0 {
				if _, _, err := inspectXRefStream(int64(stmOff) + int64(offExtra)); err != nil {
					return err
				}
			}
			if p, ok := d["Prev"].(types.Integer); ok && p >= 0 {
				offset = int64(p)
				continue
			}
			return nil
		}
		prev, hasPrev, limitErr := inspectXRefStream(absOff)
		if limitErr != nil {
			return limitErr
		}
		if !hasPrev {
			return nil
		}
		offset = prev
	}
	return nil
}

// Keep underlying typed parser errors available without publishing dictionary
// names or other source text as an authentication diagnostic.
type readerRefusal struct {
	code        string
	kind, cause error
}

func (e *readerRefusal) Error() string        { return e.code }
func (e *readerRefusal) Is(target error) bool { return e.kind != nil && target == e.kind }
func (e *readerRefusal) Unwrap() error        { return e.cause }

// Refusals that a caller can explain better than with their text.
var (
	ErrPassword = errors.New("password_required")
	ErrNotPDF   = errors.New("not a PDF file: no complete %PDF- header")
	// ErrLimit means that the file is larger or deeper than the reader accepts.
	ErrLimit = errors.New("reader limit exceeded")
)

// limitError names the limit that a file exceeds.
type limitError string

func (e limitError) Error() string        { return string(e) }
func (e limitError) Is(target error) bool { return target == ErrLimit }
