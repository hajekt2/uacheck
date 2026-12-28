package pdf

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// SyntaxValue preserves physical nulls, types, reference edges and duplicate
// decoded keys. References are deliberately not resolved by parsing a container.
// This is syntax plumbing, not a claim about recovery or revision selection.
type SyntaxValue struct {
	Kind string
	Ref  *Ref
	Dict map[string]SyntaxValue
	// Keys retains decoded dictionary entry order from the verified source.
	// Duplicate remains authoritative when the same decoded key occurs twice.
	Keys      []string
	Array     []SyntaxValue
	Bytes     []byte
	Name      string
	Number    float64
	Integer   *int64
	Boolean   bool
	Duplicate bool
	// Long means a number that is written with more than maxNumberLength characters.
	// PDFium, for one, cuts it off and reads another number.
	Long bool `json:"-"`
	// Source is the written token of a string, delimiters included, before
	// escape and digit decoding. It is empty for every other kind.
	Source []byte
}

const maxNumberLength = 200

// SyntaxAvailable distinguishes a loaded reader from an empty Document value.
func (d *Document) SyntaxAvailable() bool { return d.effectiveMetadataReaderAvailable() == nil }

// SyntaxObject returns a selected object only after verifying its physical
// header or compressed slot and enclosing stream identity. An unavailable
// identity is explicit, never an absent entry or a null value. A string carries
// its decrypted bytes in an encrypted document, and the object is unverified
// when the parser cannot supply them. The first parse of an object is kept on
// the document, because every registered check reads the same structure objects
// and a parse costs a lex and a stream decode; a later call returns the kept
// value or deterministic parse error without re-verifying the identity. The
// returned value shares its maps, slices, byte storage, Source and pointer fields
// with the kept copy, so callers must treat it as read-only and copy it before
// any edit. Context cancellation and deadline errors are not kept, so a later
// call can retry them.
func (d *Document) SyntaxObject(ctx context.Context, ref Ref) (SyntaxValue, error) {
	if err := metadataContext(ctx); err != nil {
		return SyntaxValue{}, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return SyntaxValue{}, err
	}
	// A kept value answers a repeat lookup with no work, so the deadline a parse
	// needs is created only for the parse. Every registered check reads the same
	// structure objects, so the kept path is the common one.
	if entry, cached := d.cachedSyntax(ref); cached {
		return entry.value, entry.err
	}
	if d.syntaxCache == nil {
		d.syntaxCache = &syntaxObjectCache{}
	}
	ctx, cancel := context.WithTimeout(ctx, d.reader.limits.Timeout)
	defer cancel()
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	m := w.measure()
	ok, err := w.effectiveReferenceMatches(*types.NewIndirectRef(ref.Object, ref.Generation), 0)
	if err != nil {
		return d.failedSyntax(ref, err)
	}
	if !ok {
		d.storeSyntax(ref, SyntaxValue{Kind: "unverified"}, nil)
		return SyntaxValue{Kind: "unverified"}, nil
	}
	p := objectRawProof{w: &w, cache: map[Ref]objectRawNode{}}
	node, known, err := p.object(ref)
	if err != nil {
		return d.failedSyntax(ref, err)
	}
	if !known {
		d.storeSyntax(ref, SyntaxValue{Kind: "unverified"}, nil)
		return SyntaxValue{Kind: "unverified"}, nil
	}
	proof, ordinary := w.nodes, min(w.limits.Nodes, maxSyntaxObjectNodes)
	w.nodes, w.limits.Nodes = 0, ordinary+min(d.syntaxCache.largeWork(len(node.data)), math.MaxInt-ordinary)
	defer func() { d.syntaxCache.spendLargeWork(w.nodes - ordinary) }()
	v, err := syntaxValue(&w, node, 0)
	if node.kind == 's' {
		v.Kind = "stream"
	}
	if err != nil {
		return d.failedSyntax(ref, err)
	}
	cost := m.cost()
	cost.nodes += proof
	// Stored strings in raw syntax are ciphertext in an encrypted document. Pair
	// every string slot with the already decrypted parser object, as the graph
	// reader does, and report an unavailable pairing as an unverified value so no
	// caller decodes ciphertext. A compressed member was already decrypted with
	// its enclosing stream, so it keeps its bytes.
	if w.cpu.Encrypt != nil && !w.compressedObject(ref) {
		plain, err := w.cpu.Dereference(*types.NewIndirectRef(ref.Object, ref.Generation))
		if err != nil {
			d.storeSyntax(ref, SyntaxValue{Kind: "unverified"}, nil)
			return SyntaxValue{Kind: "unverified"}, nil
		}
		// A stop of the budget leaves the rest of the object unread, which is a
		// failure of this object and not an unverified string in a good one.
		var stopped error
		v = pairPlainStrings(plainStringPairer{charge: func(depth int) bool {
			if stopped == nil {
				stopped = w.budget(depth)
			}
			return stopped == nil
		}}, v, plain, 0, "")
		if stopped != nil {
			return d.failedSyntax(ref, stopped)
		}
	}
	d.keepSyntax(ref, syntaxCacheEntry{value: v, cost: cost, verified: true})
	return v, nil
}

// failedSyntax keeps the failure of an object without the part that was read before
// it, because many failed objects would keep a large amount of memory. The failure
// is final even when other objects had used up the shared allowance: the allowance
// never comes back, so another attempt would only repeat the work.
func (d *Document) failedSyntax(ref Ref, err error) (SyntaxValue, error) {
	v := SyntaxValue{Kind: "unverified"}
	d.storeSyntax(ref, v, err)
	return v, err
}

// maxSyntaxObjectNodes caps the ordinary per-object syntax-parse budget so that
// raising Limits.Nodes for large documents with many objects cannot let dense
// hostile arrays or dictionaries multiply heap memory across objects.
const maxSyntaxObjectNodes = 100_000

// maxLargeSyntaxWork bounds the work that all large objects of one document may
// spend beyond the ordinary budget of one object. Every value costs at least two
// units and keeps about 200 bytes, so this bounds the memory as well.
const maxLargeSyntaxWork = 1 << 19

// maxGraphSyntaxWork bounds the work of the objects that graph readers add to those that
// SyntaxObject keeps, and with it their memory.
const maxGraphSyntaxWork = 1 << 18

// largeWork returns the work an object of this size may spend beyond the ordinary
// budget: one unit for each stored byte. A reference in a long array takes at
// least six bytes and costs three or four units, so the list is read in full,
// while the work stays linear in the bytes read.
func (c *syntaxObjectCache) largeWork(size int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return min(size, maxLargeSyntaxWork-c.largeSpent)
}

// spendLargeWork records the work one object spent beyond the ordinary budget.
func (c *syntaxObjectCache) spendLargeWork(work int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.largeSpent = min(maxLargeSyntaxWork, c.largeSpent+max(0, work))
}

// compressedObject reports whether ref is stored inside an object stream, whose
// bytes the parser has already decrypted with the enclosing stream.
func (w *walker) compressedObject(ref Ref) bool {
	entry, ok := w.cpu.FindTableEntryLight(ref.Object)
	return ok && entry != nil && entry.ObjectStream != nil
}

// cachedSyntax returns the parsed result this document already kept for ref.
func (d *Document) cachedSyntax(ref Ref) (syntaxCacheEntry, bool) {
	if d.syntaxCache == nil {
		return syntaxCacheEntry{}, false
	}
	d.syntaxCache.mu.Lock()
	defer d.syntaxCache.mu.Unlock()
	entry, cached := d.syntaxCache.values[ref]
	return entry, cached
}

// storeSyntax keeps successful results and deterministic failures for this document.
func (d *Document) storeSyntax(ref Ref, value SyntaxValue, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	d.keepSyntax(ref, syntaxCacheEntry{value: value, err: err})
}

func (d *Document) keepSyntax(ref Ref, entry syntaxCacheEntry) {
	d.syntaxCache.mu.Lock()
	defer d.syntaxCache.mu.Unlock()
	if d.syntaxCache.values == nil {
		d.syntaxCache.values = make(map[Ref]syntaxCacheEntry)
	}
	d.syntaxCache.values[ref] = entry
}

// forgetSyntaxCosts makes the graph readers read all objects again.
func (d *Document) forgetSyntaxCosts() {
	if d.syntaxCache == nil {
		return
	}
	d.syntaxCache.mu.Lock()
	defer d.syntaxCache.mu.Unlock()
	for ref, entry := range d.syntaxCache.values {
		entry.verified = false
		d.syntaxCache.values[ref] = entry
	}
}

// addSyntax keeps an object that a graph reader has read, while there is room.
func (d *Document) addSyntax(ref Ref, value SyntaxValue, cost readCost) {
	c := d.syntaxCache
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, kept := c.values[ref]; kept || c.values == nil || cost.nodes > maxGraphSyntaxWork-c.graphSpent {
		return
	}
	c.graphSpent += cost.nodes
	c.values[ref] = syntaxCacheEntry{value: value, cost: cost, verified: true}
}

// SyntaxTrailers preserves every reached trailer/xref dictionary, including
// duplicate keys. The caller must check XRefChainComplete and revision facts.
func (d *Document) SyntaxTrailers(ctx context.Context) ([]SyntaxValue, error) {
	if err := metadataContext(ctx); err != nil {
		return nil, err
	}
	if err := d.effectiveMetadataReaderAvailable(); err != nil {
		return nil, err
	}
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	values := make([]SyntaxValue, 0, len(d.trailers))
	for _, node := range d.trailers {
		v, err := syntaxValue(&w, node, 0)
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, nil
}

// SyntaxStreamBytes decodes an identity-checked standard-filter stream within
// reader limits. It never resolves external files or returns replacement bytes.
func (d *Document) SyntaxStreamBytes(ctx context.Context, ref Ref) ([]byte, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil || v.Kind != "stream" {
		return nil, false, err
	}
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	sd, _, err := w.cpu.DereferenceStreamDict(*types.NewIndirectRef(ref.Object, ref.Generation))
	if err != nil || sd == nil {
		return nil, false, err
	}
	if _, external := sd.Dict["F"]; external {
		return nil, false, nil
	}
	if ok, err := w.effectiveReferencesMatch(sd.Dict, 0); err != nil || !ok {
		return nil, false, err
	}
	for _, f := range sd.FilterPipeline {
		switch f.Name {
		case "FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode":
		default:
			return nil, false, nil
		}
	}
	limit := min(d.reader.limits.Bytes, maxMetadataBytes)
	if int64(len(sd.Raw)) > limit || int64(len(sd.Content)) > limit {
		return nil, false, nil
	}
	decoded, err := sd.DecodeLengthWithLimit(-1, limit)
	return bytes.Clone(decoded), err == nil, err
}

var errStrictStreamRepair = errors.New("stream decoding requires repair")

// SyntaxStrictStreamBytes decodes a stream only when the source proves its exact
// physical extent, filter order and DecodeParms, and every supported filter stage
// decodes completely within reader limits without repair or excess trailing data
// beyond one optional EOL (ISO 32000-1 7.3.8.1-2, Table 5, 7.4.2-5). It never
// reuses cached decoded content or mutates the shared stream dictionary, and
// refuses external stream entries (including F null) and Crypt filters.
func (d *Document) SyntaxStrictStreamBytes(ctx context.Context, ref Ref) ([]byte, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil || v.Kind != "stream" {
		return nil, false, err
	}
	for _, key := range []string{"F", "FFilter", "FDecodeParms"} {
		// Reject external stream entries. provenStream also rejects any F entry, including null.
		if entry, external := v.Dict[key]; external && entry.Kind != "null" {
			return nil, false, nil
		}
	}
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	sd, stored, exact, err := w.provenStream(ref, v)
	if err != nil || sd == nil || !exact {
		return nil, false, err
	}
	for _, f := range sd.FilterPipeline {
		if f.Name == "Crypt" {
			return nil, false, nil
		}
	}
	pipeline, ok, err := d.strictStreamFilterPipeline(ctx, &w, v)
	if err != nil || !ok {
		return nil, false, err
	}
	limit := min(d.reader.limits.Bytes, maxMetadataBytes)
	if limit < 0 {
		return nil, false, nil
	}
	if w.cpu.Encrypt != nil {
		if int64(len(sd.Raw)) > limit || int64(len(stored)) > limit+32 {
			return nil, false, nil
		}
		security := d.Facts.Encryption.Security
		if security == nil || security.V.Value == nil {
			return nil, false, nil
		}
		// The parser accepts damaged padding, and leaves the bytes as they are for some
		// values of /Type. Only what both agree on is proven.
		stored, err = decryptObjectStream(stored, w.cpu.EncKey, ref, security)
		if err != nil || !bytes.Equal(stored, sd.Raw) {
			return nil, false, nil
		}
	} else if int64(len(stored)) > limit {
		return nil, false, nil
	}
	decoded, diag, err := decodeStrictFilterPipeline(&w, stored, pipeline, limit)
	if err != nil || diag != "" {
		return nil, false, err
	}
	return decoded, true, nil
}

func decodeStrictFilterPipeline(w *walker, stored []byte, pipeline []types.PDFFilter, limit int64) ([]byte, string, error) {
	if len(pipeline) == 0 {
		return bytes.Clone(stored), "", nil
	}
	if limit == 0 {
		return nil, "metadata_byte_limit", nil
	}
	data := stored
	for _, f := range pipeline {
		if err := w.budget(0); err != nil {
			return nil, "", err
		}
		switch f.Name {
		case filter.ASCII85:
			ok, err := validateStrictASCII85(w.ctx, data)
			if err != nil {
				return nil, "", err
			}
			if !ok {
				return nil, "metadata_decode_failed", nil
			}
		case filter.ASCIIHex:
			if !validateStrictASCIIHexTrailing(data) {
				return nil, "metadata_decode_failed", nil
			}
		case filter.RunLength:
			if !validateStrictRunLengthTrailing(data) {
				return nil, "metadata_decode_failed", nil
			}
		}
		fi, err := filter.NewFilterWithRepairError(f.Name, strictFilterParmsMap(f.DecodeParms), limit, errStrictStreamRepair)
		if err != nil {
			return nil, "metadata_decode_failed", nil
		}
		br := bytes.NewReader(data)
		out, err := fi.Decode(br)
		if stopped := w.ctx.Err(); stopped != nil {
			return nil, "", stopped
		}
		if err != nil {
			if errors.Is(err, filter.ErrDecodeLimitExceeded) {
				return nil, "metadata_byte_limit", nil
			}
			return nil, "metadata_decode_failed", nil
		}
		if (f.Name == filter.Flate || f.Name == filter.LZW) && !strictStreamTrailingAllowed(data[len(data)-br.Len():]) {
			return nil, "metadata_decode_failed", nil
		}
		decoded, err := strictDecodedBytes(out, limit)
		if err != nil {
			if errors.Is(err, filter.ErrDecodeLimitExceeded) {
				return nil, "metadata_byte_limit", nil
			}
			return nil, "metadata_decode_failed", nil
		}
		data = decoded
	}
	return bytes.Clone(data), "", nil
}

// strictStreamTrailingAllowed reports whether bytes after a filter's EOD marker
// are empty or at most one optional EOL marker (CR, LF, or CRLF), as permitted
// before endstream (ISO 32000-1 7.3.8.2).
func strictStreamTrailingAllowed(rest []byte) bool {
	return len(rest) == 0 || bytes.Equal(rest, []byte("\n")) || bytes.Equal(rest, []byte("\r")) || bytes.Equal(rest, []byte("\r\n"))
}

// validateStrictASCII85 checks ISO 32000-1 7.4.3 lexical and overflow rules
// and 7.3.8.2 trailing-data limits before Go's encoding/ascii85 decodes data.
// Go's decoder ignores all control bytes <= 0x20 and wraps uint32 overflow.
func validateStrictASCII85(ctx context.Context, data []byte) (bool, error) {
	var val uint64
	count := 0
	for i := 0; i < len(data); i++ {
		if i&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		b := data[i]
		if rawPDFSpace(b) {
			continue
		}
		if b == '~' {
			if i+1 >= len(data) || data[i+1] != '>' || !strictStreamTrailingAllowed(data[i+2:]) || count == 1 {
				return false, nil
			}
			if count > 1 {
				for range 5 - count {
					val = val*85 + 84
				}
				if val > math.MaxUint32 {
					return false, nil
				}
			}
			return true, nil
		}
		if b == 'z' {
			if count != 0 {
				return false, nil
			}
			continue
		}
		if b < '!' || b > 'u' {
			return false, nil
		}
		val = val*85 + uint64(b-'!')
		count++
		if count == 5 {
			if val > math.MaxUint32 {
				return false, nil
			}
			val, count = 0, 0
		}
	}
	return false, nil
}

func validateStrictASCIIHexTrailing(data []byte) bool {
	idx := bytes.IndexByte(data, '>')
	return idx >= 0 && strictStreamTrailingAllowed(data[idx+1:])
}

func validateStrictRunLengthTrailing(data []byte) bool {
	for i := 0; i < len(data); {
		b := data[i]
		if b == 0x80 {
			return strictStreamTrailingAllowed(data[i+1:])
		}
		if b < 0x80 {
			i += int(b) + 2
		} else {
			i += 2
		}
		if i > len(data) {
			return false
		}
	}
	return false
}

func strictFilterParmsMap(d types.Dict) map[string]int {
	if len(d) == 0 {
		return nil
	}
	m := make(map[string]int, len(d))
	for k, v := range d {
		m[k] = v.(types.Integer).Value()
	}
	return m
}

func strictDecodedBytes(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, errors.New("missing decoded reader")
	}
	if bb, ok := r.(*bytes.Buffer); ok {
		if int64(bb.Len()) > limit {
			return nil, filter.ErrDecodeLimitExceeded
		}
		return bb.Bytes(), nil
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, &io.LimitedReader{R: r, N: limit + 1}); err != nil {
		return nil, err
	}
	if int64(buf.Len()) > limit {
		return nil, filter.ErrDecodeLimitExceeded
	}
	return buf.Bytes(), nil
}

// strictStreamFilterPipeline proves the filter order and effective DecodeParms
// from verified original syntax (ISO 32000-1 Table 5, 7.4.4.3-4), resolving
// legitimate indirect references into fresh direct parameter dictionaries. It
// never silently defaults unprovable, duplicate, cyclic, mismatched, or
// unsupported filter parameters.
func (d *Document) strictStreamFilterPipeline(ctx context.Context, w *walker, v SyntaxValue) ([]types.PDFFilter, bool, error) {
	pipeline, diag, err := d.strictStreamFilterPipelineWithOptions(ctx, w, v, false)
	if err != nil || diag != "" {
		return nil, false, err
	}
	return pipeline, true, nil
}

func (d *Document) strictStreamFilterPipelineWithOptions(ctx context.Context, w *walker, v SyntaxValue, allowLeadingCrypt bool) ([]types.PDFFilter, string, error) {
	resolve := func(val SyntaxValue) (SyntaxValue, bool, error) {
		var seen map[Ref]bool
		for hops := 0; val.Kind == "reference" && val.Ref != nil; hops++ {
			if err := w.budget(0); err != nil {
				return SyntaxValue{}, false, err
			}
			if hops >= 32 {
				return SyntaxValue{}, false, nil
			}
			if seen == nil {
				seen = map[Ref]bool{}
			}
			if seen[*val.Ref] {
				return SyntaxValue{}, false, nil
			}
			seen[*val.Ref] = true
			next, err := d.SyntaxObject(ctx, *val.Ref)
			if err != nil {
				return SyntaxValue{}, false, err
			}
			if next.Kind == "unverified" || next.Kind == "invalid" {
				return SyntaxValue{}, false, nil
			}
			val = next
		}
		if val.Duplicate {
			return SyntaxValue{}, false, nil
		}
		return val, true, nil
	}

	var filterVal SyntaxValue
	if entry, ok := v.Dict["Filter"]; ok {
		var resolved bool
		var err error
		filterVal, resolved, err = resolve(entry)
		if err != nil {
			return nil, "", err
		}
		if !resolved {
			return nil, "metadata_filter_unproven", nil
		}
	}

	var filterNames []string
	filterWasArray := false
	switch filterVal.Kind {
	case "", "null":
	case "name":
		filterNames = []string{filterVal.Name}
	case "array":
		filterWasArray = true
		filterNames = make([]string, 0, len(filterVal.Array))
		for _, elem := range filterVal.Array {
			if err := w.budget(0); err != nil {
				return nil, "", err
			}
			item, ok, err := resolve(elem)
			if err != nil {
				return nil, "", err
			}
			if !ok || item.Kind != "name" {
				return nil, "metadata_filter_unproven", nil
			}
			filterNames = append(filterNames, item.Name)
		}
	default:
		return nil, "metadata_filter_unproven", nil
	}

	for i, name := range filterNames {
		switch name {
		case "FlateDecode", "LZWDecode", "ASCIIHexDecode", "ASCII85Decode", "RunLengthDecode":
		case "Crypt":
			if !allowLeadingCrypt || i != 0 {
				return nil, "metadata_crypt_filter_unsupported", nil
			}
		default:
			return nil, "metadata_filter_unsupported", nil
		}
	}

	var parmsVal SyntaxValue
	if entry, ok := v.Dict["DecodeParms"]; ok {
		var resolved bool
		var err error
		parmsVal, resolved, err = resolve(entry)
		if err != nil {
			return nil, "", err
		}
		if !resolved {
			return nil, "metadata_filter_unproven", nil
		}
	}

	if len(filterNames) == 0 {
		switch parmsVal.Kind {
		case "", "null":
			return nil, "", nil
		case "array":
			if filterWasArray && len(parmsVal.Array) == 0 {
				return nil, "", nil
			}
		}
		return nil, "metadata_filter_unproven", nil
	}

	var parmSlots []SyntaxValue
	switch parmsVal.Kind {
	case "", "null":
	case "dictionary":
		if len(filterNames) != 1 {
			return nil, "metadata_filter_unproven", nil
		}
		parmSlots = []SyntaxValue{parmsVal}
	case "array":
		if allowLeadingCrypt && len(filterNames) == 1 && filterNames[0] == "Crypt" && len(parmsVal.Array) == 1 {
			parmSlots = parmsVal.Array
		} else if !filterWasArray || len(parmsVal.Array) != len(filterNames) {
			return nil, "metadata_filter_unproven", nil
		} else {
			parmSlots = parmsVal.Array
		}
	default:
		return nil, "metadata_filter_unproven", nil
	}

	pipeline := make([]types.PDFFilter, len(filterNames))
	for i, name := range filterNames {
		if err := w.budget(0); err != nil {
			return nil, "", err
		}
		pipeline[i] = types.PDFFilter{Name: name}
		if len(parmSlots) == 0 {
			continue
		}
		slot, ok, err := resolve(parmSlots[i])
		if err != nil {
			return nil, "", err
		}
		if !ok {
			if name == "Crypt" {
				return nil, "metadata_crypt_filter_unsupported", nil
			}
			return nil, "metadata_filter_unproven", nil
		}
		if slot.Kind == "null" {
			continue
		}
		if slot.Kind != "dictionary" {
			if name == "Crypt" {
				return nil, "metadata_crypt_filter_unsupported", nil
			}
			return nil, "metadata_filter_unproven", nil
		}
		if name == "Crypt" {
			dict, ok, err := resolveStrictCryptParms(w, slot, resolve)
			if err != nil {
				return nil, "", err
			}
			if !ok {
				return nil, "metadata_crypt_filter_unsupported", nil
			}
			pipeline[i].DecodeParms = dict
			continue
		}
		dict, ok, err := resolveStrictFilterParms(w, name, slot, resolve)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			return nil, "metadata_filter_unproven", nil
		}
		pipeline[i].DecodeParms = dict
	}
	return pipeline, "", nil
}

func resolveStrictFilterParms(w *walker, filterName string, slot SyntaxValue, resolve func(SyntaxValue) (SyntaxValue, bool, error)) (types.Dict, bool, error) {
	if len(slot.Dict) == 0 {
		return nil, true, nil
	}
	var out types.Dict
	for _, key := range slot.Keys {
		if err := w.budget(0); err != nil {
			return nil, false, err
		}
		val, ok, err := resolve(slot.Dict[key])
		if err != nil || !ok {
			return nil, false, err
		}
		// ISO 32000-1 7.3.9: specifying null as a dictionary entry is equivalent to omitting it.
		if val.Kind == "null" {
			continue
		}
		if filterName != "FlateDecode" && filterName != "LZWDecode" {
			return nil, false, nil
		}
		if val.Kind != "integer" || val.Integer == nil {
			return nil, false, nil
		}
		n := *val.Integer
		if n < math.MinInt || n > math.MaxInt {
			return nil, false, nil
		}
		v := int(n)
		switch key {
		case "Predictor":
			switch v {
			case 1, 2, 10, 11, 12, 13, 14, 15:
			default:
				return nil, false, nil
			}
		case "Colors", "Columns":
			if v < 1 {
				return nil, false, nil
			}
		case "BitsPerComponent":
			switch v {
			case 1, 2, 4, 8, 16:
			default:
				return nil, false, nil
			}
		case "EarlyChange":
			if filterName != "LZWDecode" || (v != 0 && v != 1) {
				return nil, false, nil
			}
		default:
			return nil, false, nil
		}
		if out == nil {
			out = types.Dict{}
		}
		out[key] = types.Integer(v)
	}
	return out, true, nil
}

// SyntaxStoredStreamBytes returns the stored bytes of a stream, decrypted but not
// decoded, whatever its filters are, except Crypt. The bytes of a JPEG or JPEG 2000
// image identify it without an image decoder. Only bytes that the source proves to be
// the stored ones are returned, within the reader's byte limit. They can be those of
// the document itself, because a copy of each image would need much memory, so the
// caller must not change them.
//
// At most one line ending may stand between the bytes and endstream. Otherwise they are
// unknown, and so they are when the dictionary repeats a key, names an external file or
// has a Crypt filter, even Identity, and when decryption fails, as with damaged padding.
// A broken reference that does not select the bytes, such as a soft mask, does not hide
// them. The work is taken from steps, if any, and too few of them leave the bytes
// unknown too.
func (d *Document) SyntaxStoredStreamBytes(ctx context.Context, ref Ref, steps *ContentSteps) ([]byte, bool, error) {
	v, err := d.SyntaxObject(ctx, ref)
	if err != nil {
		return nil, false, err
	}
	for _, key := range []string{"F", "FFilter", "FDecodeParms"} {
		// Reject external stream entries. provenStream also rejects any F entry, including null.
		if entry, external := v.Dict[key]; external && entry.Kind != "null" {
			return nil, false, nil
		}
	}
	w := *d.reader
	w.ctx, w.nodes = ctx, 0
	if steps != nil {
		w.work = &contentWork{steps: steps}
	}
	sd, stored, exact, err := w.provenStream(ref, v)
	if err != nil || sd == nil || !exact || int64(len(sd.Raw)) > w.limits.Bytes {
		return nil, false, err
	}
	for _, f := range sd.FilterPipeline {
		if f.Name == "Crypt" {
			return nil, false, nil
		}
	}
	if w.spend(len(stored)/bytesPerStep+1) != nil {
		return nil, false, nil
	}
	if w.cpu.Encrypt != nil {
		security := d.Facts.Encryption.Security
		if security == nil || security.V.Value == nil {
			return nil, false, nil
		}
		// The parser accepts damaged padding, and leaves the bytes as they are for some
		// values of /Type. Only what both agree on is proven.
		stored, err = decryptObjectStream(stored, w.cpu.EncKey, ref, security)
		if err != nil || !bytes.Equal(stored, sd.Raw) {
			return nil, false, nil
		}
	}
	return slices.Clip(stored), true, nil
}

func syntaxValue(w *walker, node objectRawNode, depth int) (SyntaxValue, error) {
	if err := w.budget(depth); err != nil {
		return SyntaxValue{}, err
	}
	v := SyntaxValue{Kind: "invalid"}
	if node.ref != nil {
		v.Kind, v.Ref = "reference", copyPointer(node.ref)
		return v, nil
	}
	switch node.kind {
	case 'd', 's', '[':
		v.Kind = "dictionary"
		v.Dict = map[string]SyntaxValue{}
		start, end := 2, byte('>')
		if node.kind == '[' {
			v.Kind, start, end = "array", 1, ']'
		}
		l := objectRawLexer{w: w, data: node.data, pos: start}
		for {
			if err := l.space(); err != nil {
				return v, err
			}
			if l.pos >= len(l.data) {
				return v, rawSyntaxError("syntax container truncated")
			}
			if l.data[l.pos] == end {
				break
			}
			key := ""
			if v.Kind == "dictionary" {
				n, err := l.value(depth + 1)
				if err != nil {
					return v, err
				}
				if n.kind != '/' {
					return v, rawSyntaxError("syntax dictionary key invalid")
				}
				key, err = types.DecodeName(string(n.data[1:]))
				if err != nil {
					return v, err
				}
				_, exists := v.Dict[key]
				v.Duplicate = v.Duplicate || exists
			}
			n, err := l.value(depth + 1)
			if err != nil {
				return v, err
			}
			item, err := syntaxValue(w, n, depth+1)
			if err != nil {
				return v, err
			}
			v.Duplicate = v.Duplicate || item.Duplicate
			if v.Kind == "dictionary" {
				v.Keys = append(v.Keys, key)
				v.Dict[key] = item
			} else {
				v.Array = append(v.Array, item)
			}
		}
	case '(', 'h':
		// Raw token kinds use the first byte for opaque words too. A bare
		// h must not be mistaken for the internal hexadecimal-string tag.
		if len(node.data) < 2 || (node.kind == 'h' && (node.data[0] != '<' || node.data[len(node.data)-1] != '>')) {
			return v, rawSyntaxError("syntax string delimiters invalid")
		}
		v.Kind = "string"
		v.Source = bytes.Clone(node.data)
		var err error
		if node.kind == '(' {
			v.Bytes = appendLiteralString(nil, node.data[1:len(node.data)-1])
		} else {
			// ISO 32000-1 7.3.4.3: ignore PDF whitespace and pad the
			// final low nibble with zero when the digit count is odd.
			digits := make([]byte, 0, len(node.data))
			for _, b := range node.data[1 : len(node.data)-1] {
				if !rawPDFSpace(b) {
					digits = append(digits, b)
				}
			}
			if len(digits)%2 != 0 {
				digits = append(digits, '0')
			}
			v.Bytes, err = hex.DecodeString(string(digits))
		}
		if err != nil {
			return SyntaxValue{Kind: "invalid"}, nil
		}
	case '/':
		var err error
		v.Kind, v.Name = "name", ""
		v.Name, err = types.DecodeName(string(node.data[1:]))
		return v, err
	default:
		switch string(node.data) {
		case "null":
			v.Kind = "null"
		case "true", "false":
			v.Kind, v.Boolean = "boolean", string(node.data) == "true"
		default:
			word := string(node.data)
			v.Long = len(word) > maxNumberLength
			// Asking ParseInt for a decimal allocates its syntax error, and a
			// document is mostly decimals and operator words, so the shape is
			// checked first. looksLikeInteger accepts every token ParseInt base 10
			// accepts, so the fallback below runs exactly when it ran before.
			if looksLikeInteger(word) {
				if n, err := strconv.ParseInt(word, 10, 64); err == nil {
					v.Kind, v.Number = "integer", float64(n)
					v.Integer = &n
					return v, nil
				}
			}
			if validPDFReal(node.data) {
				if n, err := strconv.ParseFloat(word, 64); err == nil {
					v.Kind, v.Number = "real", n
				}
			}
		}
	}
	return v, nil
}

// looksLikeInteger reports whether a token has the shape an integer has: an
// optional sign and at least one digit, and nothing else. Base 10 accepts no
// other spelling (underscores belong to base 0), so a false answer means
// strconv.ParseInt would return a syntax error. A token that overflows int64 has
// this shape and still fails the parse, which is why the caller keeps its error
// branch: an overflowing integer is read as a real.
func looksLikeInteger(token string) bool {
	if token == "" {
		return false
	}
	if token[0] == '+' || token[0] == '-' {
		token = token[1:]
	}
	if token == "" {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return false
		}
	}
	return true
}

func validPDFReal(data []byte) bool {
	digits, points := 0, 0
	for i, b := range data {
		switch {
		case b >= '0' && b <= '9':
			digits++
		case b == '.':
			points++
		case i == 0 && (b == '+' || b == '-'):
		default:
			return false
		}
	}
	return digits > 0 && points == 1
}
