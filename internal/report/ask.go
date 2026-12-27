package report

// Question asks a person to judge content that a rule found but cannot judge.
type Question struct {
	// RuleID is the rule whose items the question is about.
	RuleID   string `json:"rule_id"`
	Question string `json:"question"`
	Items    int    `json:"items"`
}

// generalQuestions cover requirements of ISO 14289-1:2014 that need a person.
// Each hangs on a rule that shows whether the document has such content.
var generalQuestions = []Question{
	{RuleID: "content-tagged-or-artifact", Question: "Does the order of the tags match the order in which the content should be read?"},
	{RuleID: "headings-present", Question: "Is every section title tagged as a heading, at the level that the layout shows?"},
	{RuleID: "table-element-placement", Question: "Is each table really a table, with every header cell tagged as TH?"},
	{RuleID: "figure-alternative-text", Question: "Does the alternative text of each figure say what the figure is there for?"},
	{RuleID: "formula-alternative-text", Question: "Does the alternative text of each formula read the formula correctly?"},
	{RuleID: "annotation-alternative-description", Question: "Does each description say what the annotation is for?"},
	{RuleID: "link-annotation-contents", Question: "Does each link description say where the link goes?"},
	{RuleID: "form-field-alternative-description", Question: "Does each description say what to enter in the form field?"},
	{RuleID: "document-title-metadata", Question: "Does the title clearly identify the document?"},
	{RuleID: "text-runs-declare-their-language", Question: "Is the text written in the language that the document declares for it?"},
}

// questions keeps those with content to judge. Items that failed are left out,
// because they need a repair first.
func questions(rules []checked) []Question {
	found := make(map[string]int, len(rules))
	for _, c := range rules {
		found[c.def.ID] = c.result.Counts.Passed
	}
	ask := []Question{}
	for _, q := range generalQuestions {
		if q.Items = found[q.RuleID]; q.Items > 0 {
			ask = append(ask, q)
		}
	}
	return ask
}
