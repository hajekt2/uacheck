package facts

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"ua1.dev/uacheck/internal/pdf"
	"ua1.dev/uacheck/internal/rule"
)

var _ rule.Target = (*MediaClip)(nil)

const (
	// maxMediaClipTexts and maxMediaClipTextBytes bound the strings read from the Alt arrays of
	// all media clips in one document. Any number of clips may share one array.
	maxMediaClipTexts     = 100_000
	maxMediaClipTextBytes = 16 << 20
)

// MediaClips are the media clip data dictionaries of a document (ISO 32000-1, 13.2.4.2) that an
// action, or the name tree for renditions, leads to.
type MediaClips struct {
	List []*MediaClip // in the order in which they are first reached
	// Gaps are the places that may lead to more of them.
	Gaps []ReferenceXObjectGap
}

// MediaClip is one media clip data dictionary. It implements rule.Target.
type MediaClip struct {
	// Page is the first page that leads to it, or 0 when only the document does.
	Page int
	// ContentType says whether it has a CT entry that is a string, also an empty one. It is
	// Unknown with a reason when the entry could not be read. ContentTypeKind is the kind of
	// an entry that is no string, and ContentType is Absent then.
	ContentType     State
	ContentTypeWhy  string
	ContentTypeKind string
	// ContentTypeEmpty says that the string has no character that somebody can read.
	ContentTypeEmpty bool
	// IsForm says whether the media data are a form XObject, for which ISO 32000-1, Table 274,
	// allows no CT. It is Unknown when D could not be read.
	IsForm State
	Alt    ClipText

	ref        *pdf.Ref // of the dictionary, or of the closest object around a direct one
	annotation *pdf.Ref // that leads to it, if any
	content    string
	n          int
	mayMove    bool
}

// ClipText is the Alt entry of a media clip, a multi-language text array (ISO 32000-1, 14.9.2.4).
type ClipText struct {
	// State is Absent when there is no entry, and Unknown with Why when it, or something in it,
	// could not be read.
	State State
	Why   string
	// Malformed says that the entry is no array with pairs of strings.
	Malformed bool
	// Texts is the number of pairs, and Empty that of the texts in them without a character
	// that somebody can read.
	Texts, Empty int
}

// MediaClips reads them on first use. The error is that of a stop.
func (d *Document) MediaClips(ctx context.Context) (*MediaClips, error) {
	found, err := d.ReferenceXObjects(ctx)
	if err != nil {
		return nil, err
	}
	clips := &MediaClips{List: found.clips}
	for _, gap := range found.Gaps {
		if slices.Contains(leadToMediaClips, gap.Entry) {
			clips.Gaps = append(clips.Gaps, gap)
		}
	}
	return clips, nil
}

// leadToMediaClips are the values of ReferenceXObjectGap.Entry for places that can lead to a
// media clip. The others are about resources and appearances.
var leadToMediaClips = strings.Fields("Document Catalog Pages Page Annots Fields AcroForm A AA OpenAction Outlines PresSteps Names Templates Renditions Rendition MediaClip")

// mediaClipReader holds what refXObjectReader needs for media clips only.
type mediaClipReader struct {
	annotation *pdf.Ref // the one that is being read
	seen       map[pdf.Ref]bool
	direct     map[*string]bool  // by the first key; the document keeps its values
	texts      map[pdf.Ref]State // whether a string object has a readable character
	arrays     map[pdf.Ref]ClipText
	types      map[pdf.Ref]bool // whether a string object says nothing as a content type
	textsLeft  int
	bytesLeft  int
}

func newMediaClipReader() mediaClipReader {
	return mediaClipReader{seen: map[pdf.Ref]bool{}, direct: map[*string]bool{}, texts: map[pdf.Ref]State{}, arrays: map[pdf.Ref]ClipText{}, types: map[pdf.Ref]bool{},
		textsLeft: maxMediaClipTexts, bytesLeft: maxMediaClipTextBytes}
}

// noteMediaClip keeps a clip once, also when a depth limit lets the walk come here again.
func (r *refXObjectReader) noteMediaClip(page int, v value, d dict, data refLookup, path string) {
	switch {
	case v.ref != nil:
		if r.clips.seen[*v.ref] {
			return
		}
		r.clips.seen[*v.ref] = true
	case len(v.Keys) > 0:
		if r.clips.direct[&v.Keys[0]] {
			return
		}
		r.clips.direct[&v.Keys[0]] = true
	}
	clip := &MediaClip{Page: page, ref: cloneRef(v.ref), annotation: cloneRef(r.clips.annotation), IsForm: Absent}
	if clip.ref == nil && len(r.activeOwners) > 0 {
		owner := r.activeOwners[len(r.activeOwners)-1].ref
		clip.ref = &owner
	}
	switch {
	case data.state == refEntryUnknown:
		clip.IsForm = Unknown
	case data.valueKind == "stream":
		clip.IsForm = Present
	}
	// The entries are read without steps of the walk, so that they take nothing from it.
	contentType, why := r.src.get(d, "CT")
	switch {
	case why != "":
		clip.ContentTypeWhy = why
	case contentType.Kind == "string":
		clip.ContentType, clip.ContentTypeEmpty = Present, r.saysNothing(contentType)
	default:
		clip.ContentType, clip.ContentTypeKind = Absent, contentType.Kind
	}
	alt, why := r.src.get(d, "Alt")
	switch {
	case why != "":
		clip.Alt.Why = why
	case alt.Kind == "":
		clip.Alt.State = Absent
	case alt.Kind != "array":
		clip.Alt = ClipText{State: Present, Malformed: true}
	default:
		clip.Alt = r.clipText(alt)
	}
	sum := sha256.New()
	sum.Write([]byte(path))
	if name, _ := r.src.get(d, "N", "string"); len(name.Bytes) <= 1000 { // it is not in the report
		sum.Write(name.Bytes)
	}
	clip.content = hex.EncodeToString(sum.Sum(nil)[:16])
	r.out.clips = append(r.out.clips, clip)
}

// saysNothing reports whether a content type is empty, or has only space and zero bytes. It reads
// a string object once, however many clips share it.
func (r *refXObjectReader) saysNothing(v value) bool {
	if v.ref != nil {
		if known, seen := r.clips.types[*v.ref]; seen {
			return known
		}
	}
	decoded, err := pdf.DecodeTextString(v.Bytes)
	nothing := err == nil && !strings.ContainsFunc(decoded.Text, readable) || isAllPDFDocBlankOrNul(v.Bytes)
	if v.ref != nil {
		r.clips.types[*v.ref] = nothing
	}
	return nothing
}

func (r *refXObjectReader) clipText(alt value) ClipText {
	if alt.ref != nil {
		if known, seen := r.clips.arrays[*alt.ref]; seen {
			return known
		}
	}
	text := ClipText{State: Present, Texts: len(alt.Array) / 2, Malformed: len(alt.Array)%2 != 0}
	var why string
	for i, raw := range alt.Array {
		if r.stopped() != nil {
			return ClipText{Why: WhyUnreadable}
		}
		if r.clips.textsLeft--; r.clips.textsLeft < 0 {
			r.clips.textsLeft = 0
			why = WhyNodeLimit
			break
		}
		state, reason := Unknown, ""
		if v, unread := r.src.resolve(raw); unread != "" {
			reason = unread
		} else if v.Kind != "string" {
			text.Malformed = true
			continue
		} else if i%2 == 0 { // the language
			continue
		} else {
			state, reason = r.clipString(v)
		}
		why = cmp.Or(why, reason)
		if state == Absent {
			text.Empty++
		}
	}
	if why != "" {
		text.State, text.Why = Unknown, why
	}
	if alt.ref != nil {
		r.clips.arrays[*alt.ref] = text
	}
	return text
}

// clipString says whether a text string has a character that somebody can read.
func (r *refXObjectReader) clipString(v value) (State, string) {
	if v.ref != nil {
		if known, seen := r.clips.texts[*v.ref]; seen {
			return known, map[bool]string{true: WhyBadText}[known == Unknown]
		}
	}
	if r.clips.bytesLeft -= len(v.Bytes); r.clips.bytesLeft < 0 {
		r.clips.bytesLeft = 0
		return Unknown, WhyNodeLimit
	}
	decoded, err := pdf.DecodeTextString(v.Bytes)
	text := decoded.Text
	if err != nil {
		text = decodeDamaged(v.Bytes)
	}
	state, why := Absent, ""
	switch {
	case strings.ContainsFunc(text, readable):
		state = Present
	case err != nil:
		state, why = Unknown, WhyBadText
	}
	if v.ref != nil {
		r.clips.texts[*v.ref] = state
	}
	return state, why
}

func numberMediaClips(clips []*MediaClip, hidden bool) {
	last := map[string]*MediaClip{}
	for _, c := range clips {
		c.n, c.mayMove = 1, hidden
		if before := last[c.content]; before != nil {
			c.n, c.mayMove, before.mayMove = before.n+1, true, true
		}
		last[c.content] = c
	}
}

// Object is the clip, or the closest object around one that has no number, such as "12 0 R".
func (c *MediaClip) Object() string { return ObjectName(c.ref) }

// Locate finds the annotation that leads to the clip or, without one, the page or the document.
// The identity is how the clip is reached, and its name.
func (c *MediaClip) Locate(ctx context.Context) (rule.Location, rule.Identity, error) {
	if err := ctx.Err(); err != nil {
		return rule.Location{}, rule.Identity{}, err
	}
	l := rule.Location{On: rule.OnDocument, Page: c.Page, Object: c.Object()}
	if c.Page > 0 {
		l.On = rule.OnPage
	}
	if annotation := ObjectName(c.annotation); annotation != "" {
		l.On, l.Object = rule.OnAnnotation, annotation
	}
	return l, rule.Identity{Type: "media-clip", Content: c.content, N: c.n, MayMove: c.mayMove}, nil
}
