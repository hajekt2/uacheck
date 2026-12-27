package document

import (
	"context"

	"ua1.dev/uacheck/internal/facts"
	"ua1.dev/uacheck/internal/rule"
)

// DisplayTitle checks that the file asks the reader to show the document title
// instead of the file name: the catalog has a viewer preferences dictionary with
// DisplayDocTitle set to true (ISO 14289-1, 7.1; Matterhorn 07-001 and 07-002;
// ISO 32000-1, Table 150). Whether there is a title is for other rules.
func DisplayTitle(ctx context.Context, doc *facts.Document) (rule.Result, error) {
	const id = "display-document-title-preference"
	title, err := doc.TitleDisplay(ctx)
	if err != nil {
		return rule.Result{}, err
	}
	const effect = " A reader may then show the file name instead of the document title."
	switch flag := title.DisplayDocTitle; {
	case flag.Why == facts.WhyWrongType && !title.Present:
		return found(id, rule.OutcomeUndecided, rule.Counts{}, flag.Why, "The ViewerPreferences entry of the document catalog is not a dictionary, so uacheck does not decide this rule. Make it a dictionary with DisplayDocTitle set to the boolean true, and keep any other preferences."), nil
	case flag.Why == facts.WhyWrongType:
		return found(id, rule.OutcomeUndecided, rule.Counts{}, flag.Why, "The DisplayDocTitle entry of the ViewerPreferences dictionary is not a boolean, so uacheck does not decide this rule. Set it to the boolean true, not a string or a name, and keep the other preferences."), nil
	case flag.Why != "":
		return found(id, rule.OutcomeUndecided, rule.Counts{}, flag.Why, "uacheck could not read DisplayDocTitle in the catalog's ViewerPreferences dictionary. An object may be missing or unreadable, or a key may be repeated. References may form a loop or exceed the limit of 32 in a row. Check the catalog, preferences and their references, or export the file again."), nil
	case !title.Present:
		return failed(id, "viewer-preferences-missing", "The document catalog has no ViewerPreferences dictionary."+effect+" If the ViewerPreferences key is there with null or a reference to an undefined object, replace that value with a dictionary that has DisplayDocTitle set to true. Add the key only if it is absent. Export settings often call this 'show document title'."), nil
	case !flag.Set:
		return failed(id, "display-doc-title-missing", "The ViewerPreferences dictionary has no DisplayDocTitle entry."+effect+" If the DisplayDocTitle key is there with null or a reference to an undefined object, set its value to true in place. Add the key only if it is absent. Keep the other viewer preferences."), nil
	case !flag.Value:
		return failed(id, "display-doc-title-false", "The ViewerPreferences dictionary has DisplayDocTitle set to false."+effect+" Change that entry to true and keep the other entries."), nil
	}
	return passed(id), nil
}
