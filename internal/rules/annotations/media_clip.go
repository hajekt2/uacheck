package annotations

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
	"ua1.dev/uacheck/internal/rules"
)

// MediaClipContentType implements ISO 14289-1, 7.18.6.2 (Matterhorn 28-014): every media clip
// data dictionary has a CT entry. The clause makes the entry required and says nothing about its
// value, so any string that says something will do. ISO 32000-1, Table 274, wants CT to identify
// the type of data. A string without a character that somebody can read does not, but the clause
// does not say that this breaks it, so that is undecided.
//
// ISO 32000-1, Table 274, does not allow CT when the media data are a form XObject. Nothing says
// which of the two counts then.
func MediaClipContentType(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return mediaClips(ctx, doc, "media-clip-has-content-type", "a content type (CT)", func(c *rules.Check, clip *facts.MediaClip) {
		switch {
		case clip.ContentTypeEmpty:
			c.Undecided(clip, "content-type-empty", "The content type (CT) of this media clip is there, but it is empty. ISO 14289-1 requires the entry and does not say whether an empty one is enough. Set CT to a string with the MIME type of the media data, such as (video/mp4).")
		case clip.ContentType == facts.Present:
			c.Pass()
			return
		case clip.ContentType == facts.Unknown:
			c.Undecided(clip, clip.ContentTypeWhy, "The content type (CT) of this media clip could not be read.")
		case clip.IsForm == facts.Present:
			c.Undecided(clip, "clip-is-form-xobject", "This media clip has no content type (CT), and its data (D) are a form XObject. ISO 14289-1 requires the entry in every media clip, but ISO 32000-1 does not allow it in this kind.")
		case clip.IsForm == facts.Unknown:
			c.Undecided(clip, "clip-data-unknown", "This media clip has no content type (CT). uacheck could not read its data (D), so it does not know whether they are a form XObject, for which ISO 32000-1 does not allow one.")
		case clip.ContentTypeKind != "":
			c.Fail(clip, "content-type-invalid", "The content type (CT) of this media clip is not a string. Set CT to a string with the MIME type of the media data, such as (video/mp4).")
		default:
			c.Fail(clip, "content-type-missing", "This media clip has no content type (CT). Set CT to a string with the MIME type of the media data, such as (video/mp4).")
		}
		values := map[string]any{}
		if object := clip.Object(); object != "" {
			values["clip_object"] = object
		}
		if clip.ContentTypeKind != "" {
			values["value_kind"] = clip.ContentTypeKind
		}
		c.Observed(values)
	})
}

// MediaClipAltText implements ISO 14289-1, 7.18.6.2 (Matterhorn 28-015): every media clip data
// dictionary has an Alt entry. By ISO 32000-1, 14.9.2.4, that is an array with pairs of strings,
// a language and the text in it. One without any text that somebody can read describes nothing,
// as everywhere else in these rules.
//
// When only some of the texts are empty, those who read the others have a description. Whether
// that is enough is not clear.
func MediaClipAltText(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	return mediaClips(ctx, doc, "media-clip-has-alt-text", "alternative text (Alt)", func(c *rules.Check, clip *facts.MediaClip) {
		alt := clip.Alt
		switch {
		case alt.State == facts.Absent:
			c.Fail(clip, "alt-text-missing", "This media clip has no alternative text (Alt). Add an array that has a language and a description of the clip in it, such as [(en) (Recording of the fog signal)].")
		case alt.Malformed:
			c.Fail(clip, "alt-text-invalid", "The alternative text (Alt) of this media clip is not an array with pairs of strings. Each pair has a language, which may be empty for the default text, and a description of the clip in that language.")
		case alt.State == facts.Unknown:
			c.Undecided(clip, alt.Why, "The alternative text (Alt) of this media clip could not be read.")
		case alt.Empty == alt.Texts:
			c.Fail(clip, "alt-text-empty", "The alternative text (Alt) of this media clip is empty. Add a description of the clip for each language in the array.")
		case alt.Empty > 0:
			c.Undecided(clip, "alt-text-partly-empty", "The alternative text (Alt) of this media clip is empty in some of its languages. The standard does not say whether a text in the others is enough. Add a description of the clip for each language in the array.")
		default:
			c.Pass()
			return
		}
		values := map[string]any{"texts": alt.Texts, "empty_texts": alt.Empty}
		if object := clip.Object(); object != "" {
			values["clip_object"] = object
		}
		c.Observed(values)
	})
}

// mediaClips calls judge for each media clip data dictionary, and leaves the rule undecided for
// each place that may lead to more of them.
func mediaClips(ctx context.Context, doc *facts.Document, id, entry string, judge func(*rules.Check, *facts.MediaClip)) (rule.Result, error) {
	clips, err := doc.MediaClips(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	c, err := rules.Start(ctx, doc, id, rules.Alone, noElement)
	if err != nil {
		return rule.Result{}, err
	}
	for _, clip := range clips.List {
		judge(c, clip)
	}
	for _, gap := range clips.Gaps {
		c.Undecided(gap, gap.Why, "uacheck could not read a part of the document that can lead to a media clip, so it does not know whether every media clip has "+entry+".")
		c.Observed(map[string]any{"entry": gap.Entry})
	}
	return c.Decided()
}
