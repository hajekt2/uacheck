package rule

var formRules = []Definition{
	conformance(Definition{
		ID:          "form-field-alternative-description",
		Title:       "Form field has a description",
		Description: "Every form field that shows a widget on a page has a description (TU), or each of its visible widgets is in a structure element with alternative text (Alt). Hidden widgets and those outside the crop box are left out. Only the element that lists the widget counts, not one further out, except that a NonStruct element only groups: the element around it counts instead. Text in a Private element is not to be interpreted, so the rule is undecided there. Only the TU entry of the field itself counts, not one of a field above it or of a separate widget. When a field has neither a name nor a description but is below another field, the rule is undecided. An entry that is empty or has nothing but white space counts as missing. Whether the text fits the field is not checked.",
		Clause:      "7.18.1", Conditions: []string{"28-005"},
		Remediation: "Set the tooltip (TU entry) of the field to a label that says what to enter. Alternative text (Alt) on the Form element of each widget does the same.",
	}),
	conformance(Definition{
		ID:          "form-field-text-declares-language",
		Title:       "Form field text declares its language",
		Description: "The description (TU) of every form field has a language: the document, or the element that holds the widget, has a Lang entry that is not empty. A nearer Lang entry that is empty counts as no language. When a widget has a language only from a tag further out, the rule is undecided: such a Lang entry is about the text around the field, and programs show the description in other places too, for example in error messages. A field without a description needs no language here. Whether the Lang entry names a real language is not checked. A language code written inside the text is not read.",
		Clause:      "7.2", Conditions: []string{"11-005"},
		Remediation: "Declare the document language, or set Lang on the Form element that holds the field.",
	}),
	conformance(Definition{
		ID:          "widget-annotation-tagged-form",
		Title:       "Form control is tagged as Form",
		Description: "Every visible form control (widget annotation) belongs directly to a Form element, not to another element within it. A NonStruct element in between does not count. Inside a Private element the types are not to be interpreted, so the rule is undecided there. The element has to list the annotation. A StructParent entry in the annotation without that does not tag it, and a missing StructParent entry is not reported here.",
		Clause:      "7.18.4", Conditions: []string{"28-010"},
		Remediation: "Put a Form element in the structure tree and list the widget annotation in its K entry with an object reference (OBJR).",
	}),
	conformance(Definition{
		ID:          "form-not-dynamic-xfa",
		Title:       "Form is not dynamic XFA",
		Description: "A form with an XFA stream or packet array must not require dynamic layout. The check fails when xdp/config/acrobat/acrobat7/dynamicRender contains exactly \"required\". Otherwise a form with XFA passes, unless one of the cases below leaves the rule undecided. A form without XFA is left out. First, the XFA has to be readable as a whole. It must be well-formed XML in UTF-8, without a document type declaration. Its root element must be xdp in its XFA namespace. The XML may be at most 1 MiB and 64 elements deep. An array may have at most 256 packets, with at most 1 MiB of names together. Its first packet only opens the root element and its last packet only closes it, so an array needs at least two packets. Each packet between them holds one whole element. If any of this is not met, the rule is undecided, whatever the XFA says. A dynamicRender at that path counts only when config, acrobat, acrobat7 and dynamicRender share one XFA configuration namespace, of version 1.0, 2.8 or 3.0. If they do not, the rule is undecided. It is also undecided when dynamicRender holds a child element instead of only text. The same applies when a packet named config holds another element, or when a config element is in a packet with another name. A separate dynamicRender that is proven to say \"required\" still fails the form despite these namespace, value and name doubts.",
		Clause:      "7.15", Conditions: []string{"25-001"},
		Remediation: "In the program that made the form, turn it into a static form, either static XFA or a PDF form without XFA, and save the file again. Then check that every page, field and value is still there: a dynamic form builds its pages while it is open. Changing only the dynamicRender value does not make the form static.",
	}),
	quality(Definition{
		ID:          "form-element-placement",
		Title:       "Form element placement",
		Description: "Advice on where a Form element is: not at the top of the structure tree and not directly in a list. In a grouping element such as Document or Sect its Placement is Block, Before, Start or End, not Inline, which is the default. In an element that holds a line of text its Placement is not Block, unless that element is itself an inline element that is a block. One that is directly in a table, table row or row group, list item, table of contents or Ruby is left to the conformance rules for those. One whose parent has no standard type is not judged; the rules for the role map report that type.",
		Remediation: "Content of a list item goes into its body (LBody). Running text goes in a paragraph (P): set the Form element's own Placement to Inline if it is laid out as a block. One that stands on its own, for example around a paragraph, goes in a grouping element such as Sect, not in a P: set its own Placement to Block. Its own Placement overrides any class setting, so do not change a class that others use. If you move it, move the whole element, with its contents and the object reference (OBJR) to the widget. Do not move it alone if that takes text out of a Link or Annot around it. If that whole Link or Annot stands on its own, move the outer one instead, with its text and reference, into a grouping element such as Sect, and set its own Placement to Block. Leave it where it is if running text needs it.",
	}),
}
