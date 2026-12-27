"""Seeded defects: document level, language, tagging, role map and structure types. One defect per file."""
from bases import image, picture, widget
from model import DEL, MC, Annot
from pdfwrite import Name as N, Obj
from registry import case

DOC, LANG, TAG, ROLE = 'document', 'language', 'tagging', 'role map'
TAB, NEST, HEAD, FIG, NOTE = 'tables', 'lists, contents, ruby', 'headings', 'figures and formulas', 'notes'


# ---------------------------------------------------------------- document
@case('doc-no-markinfo', 'manual', DOC, '7.1', '', 'Tagged PDF (ISO 32000-1 14.8.1) needs MarkInfo with Marked true.')
def _(d): d.cat['MarkInfo'] = DEL


@case('doc-marked-false', 'mixed', DOC, '7.1', '', 'Marked false says the file is not Tagged PDF (ISO 32000-1 14.7.1, 14.8.1).')
def _(d): d.cat['MarkInfo'] = {'Marked': False}


@case('doc-no-struct-tree', 'fonts', DOC, '7.1', '01-005', 'Real content must be tagged; there is no structure tree.')
def _(d): d.struct = False


@case('doc-no-metadata', 'letter', DOC, '7.1', '06-001', 'The catalog must have a metadata stream with dc:title.')
def _(d): d.metadata = False


@case('doc-no-ua-id', 'form', DOC, '5', '06-002', 'pdfuaid:part is required.')
def _(d): d.xmp['part'] = None


@case('doc-ua-part-3', 'report', DOC, '5', '06-002', 'pdfuaid:part must be the part number of this standard: 1.')
def _(d): d.xmp['part'] = '3'


@case('doc-ua-prefix', 'manual', DOC, '5', '06-002', 'The required namespace prefix is pdfuaid.')
def _(d): d.xmp['prefix'] = 'ua'


@case('doc-no-title', 'mixed', DOC, '7.1', '06-003', 'The metadata has no dc:title; the Info title does not count.')
def _(d): d.xmp['title'] = None


@case('doc-displaydoctitle-missing', 'report', DOC, '7.1', '07-001', 'ViewerPreferences exists without DisplayDocTitle.')
def _(d): d.cat['ViewerPreferences'] = {'FitWindow': True}


@case('doc-displaydoctitle-false', 'form', DOC, '7.1', '07-002', 'DisplayDocTitle must be true.')
def _(d): d.cat['ViewerPreferences'] = {'DisplayDocTitle': False}


@case('doc-suspects', 'letter', DOC, '7.1', '08-003', 'Suspects must be false.')
def _(d): d.cat['MarkInfo'] = {'Marked': True, 'Suspects': True}


@case('elem-no-parent', 'report', DOC, '7.1', '', 'P is required in a structure element (ISO 32000-1 Table 323).')
def _(d): d.el['td4'].over['P'] = DEL


# ---------------------------------------------------------------- language
def speak(m, lang):
    """Declare a language on the text itself, with a nested Span sequence (ISO 32000-1 14.9.2.2)."""
    m.body = [MC('Span', m.body, props={'Lang': lang})]


@case('lang-text', 'nolang', LANG, '7.2', '11-001', 'One paragraph on page 2 has no language and the catalog has none.')
def _(d): del d.el['p5'].a['Lang']


@case('lang-text-two', 'nolang', LANG, '7.2', '11-001', 'Two paragraphs on page 1 have no language.', count=2)
def _(d):
    del d.el['p1'].a['Lang'], d.el['p2'].a['Lang']


@case('lang-alt', 'nolang', LANG, '7.2', '11-002', 'The Alt text of the figure has no language.')
def _(d): del d.el['fig1'].a['Lang']


@case('lang-actualtext', 'nolang', LANG, '7.2', '11-002', 'ActualText of a figure that holds only an image has no language.')
def _(d):
    a = d.el['fig1'].a
    del a['Lang'], a['Alt']
    a['ActualText'] = 'Closed'


@case('lang-outline', 'nolang', LANG, '7.2', '11-003', 'Outline titles exist and no language can be found for them.')
def _(d): d.outline = [('Notice', d.pages[0]), ('Avis', d.pages[1])]


@case('lang-contents', 'nolang', LANG, '7.2', '11-004', 'Contents of a comment has no language: none on its element, its ancestors or the catalog.')
def _(d):
    a = Annot(d.pages[1], 'Text', [500, 700, 518, 718], F=28, Contents='Check the date')
    d.E('Annot', d.el['doc']).kids.append(a)


@case('lang-tu', 'nolang', LANG, '7.2', '11-005', 'TU of a form field has no language.')
def _(d):
    w = widget(d, d.pages[1], d.E('Form', d.el['doc']), 400, 'w', FT=N('Tx'), T='name', TU='Your name', DA=b'/F 10 Tf 0 g')
    d.cat['AcroForm'] = {'Fields': [w.obj], 'DR': {'Font': {'F': d.fonts['F'].obj}}, 'DA': b'/F 10 Tf 0 g'}


@case('lang-title', 'nolang', LANG, '7.2', '11-006', 'dc:title is only given as x-default and the catalog has no language.')
def _(d): d.xmp['lang'] = 'x-default'


@case('lang-expansion', 'nolang', LANG, '7.2', '11-002', 'The E text of an abbreviation has no language; its page text declares one on the marked content.')
def _(d):
    del d.el['p4'].a['Lang']
    for m in d.el['p4'].kids:
        speak(m if isinstance(m, MC) else m.kids[0], 'nb')


@case('lang-bad-code', 'letter', LANG, '7.2', '', 'de_DE is not a language identifier (ISO 32000-1 14.9.2.2: subtags are joined by hyphens).')
def _(d): d.el['de'].a['Lang'] = 'de_DE'


@case('lang-bad-code-mc', 'manual', LANG, '7.2', '', 'A marked-content Lang of 9 letters breaks the 1 to 8 letter subtag rule.')
def _(d): speak(d.el['pss3'].kids[0], 'norwegian')


# ---------------------------------------------------------------- tagging
def wrap(d, page, key, f):
    p = d.pages[page]
    i = p.items.index(d.el[key].kids[0])
    p.items[i:i + 1] = f(p.items[i])


@case('tag-text-unmarked', 'report', TAG, '7.1', '01-005', 'A paragraph line on page 3 is neither tagged nor an artifact.')
def _(d):
    p = d.pages[2]
    p.items.append(p.show('Closed on public holidays.', 'F1', 11, 60, 200))


@case('tag-text-unmarked-two', 'manual', TAG, '7.1', '01-005', 'Two separate lines on page 2 are neither tagged nor artifacts.', count=2)
def _(d):
    p = d.pages[1]
    p.items.insert(2, p.show('First stray line.', 'S', 11, 60, 300))
    p.items.append(p.show('Second stray line.', 'S', 11, 60, 200))


@case('tag-path-unmarked', 'letter', TAG, '7.1', '01-005', 'A ruled line on page 2 is not marked.')
def _(d): d.pages[1].items.append(b'q 1 w 60 120 m 552 120 l S Q')


@case('tag-image-unmarked', 'mixed', TAG, '7.1', '01-005', 'An image on page 1 is not marked.')
def _(d):
    p = d.pages[0]
    p.items.insert(3, p.use('Stray', 400, 500, image(13), 90, 60))


@case('tag-shading-unmarked', 'report', TAG, '7.1', '01-005', 'A gradient painted with sh is not marked.')
def _(d):
    p, res = d.pages[1], Obj()
    p.items.append(b'q 60 80 200 20 re W n /Sh1 sh Q')
    p.gs['G0'] = {'Type': N('ExtGState'), 'CA': 1}
    fn = {'FunctionType': 2, 'Domain': [0, 1], 'C0': [1, 1, 1], 'C1': [0, 0, 1], 'N': 1}
    res.value = {'ShadingType': 2, 'ColorSpace': N('DeviceRGB'), 'Coords': [60, 0, 260, 0], 'Function': fn}
    old = p.resources
    p.resources = lambda: {**old(), 'Shading': {'Sh1': res}}


@case('tag-form-unmarked', 'letter', TAG, '7.1', '01-005', 'Text inside a form XObject is unmarked, and so is the place that shows the form.')
def _(d):
    f = d.slip
    f.items.append(f.show('Thank you', 'R', 9, 300, 10))


@case('tag-inline-image-unmarked', 'form', TAG, '7.1', '01-005', 'An inline image on page 2 is not marked.')
def _(d): d.pages[1].items.append(b'q 40 0 0 40 400 200 cm BI /W 2 /H 2 /BPC 8 /CS /G /F /AHx ID 00FF7F20> EI Q')


@case('tag-artifact-in-tagged', 'report', TAG, '7.1', '01-003', 'An Artifact sequence is nested in the marked content of a paragraph.')
def _(d): d.el['p6'].kids[0].body.insert(1, MC('Artifact', [b'0.5 w 60 400 m 90 400 l S']))


@case('tag-artifact-in-tagged-form', 'letter', TAG, '7.1', '01-003', 'The same nesting inside a form XObject.')
def _(d): d.el['slip2'].kids[0].body.append(MC('Artifact', [b'0.5 w 5 8 m 90 8 l S']))


@case('tag-tagged-in-artifact', 'mixed', TAG, '7.1', '01-004', 'A tagged paragraph lies inside an Artifact sequence.')
def _(d): wrap(d, 1, 'p3', lambda m: [MC('Artifact', [m], props={'Type': N('Layout')})])


@case('tag-orphan-mcid', 'form', TAG, '7.1', '01-005', 'A paragraph has an MCID that no structure element refers to, so it is not in the structure tree.')
def _(d):
    m = d.el['p5'].kids.pop()
    m.el, m.orphan = None, True
    d.el['doc'].kids.remove(d.el['p5'])


@case('tag-plain-bmc', 'fonts', TAG, '7.1', '01-005', 'A paragraph is marked with /P BMC but has no MCID, so it is not real tagged content.')
def _(d):
    m = d.el['A4-2'].kids.pop()
    m.el = None
    d.el['doc'].kids.remove(d.el['A4-2'])


# ---------------------------------------------------------------- role map
@case('role-unmapped', 'report', ROLE, '7.1', '02-001', 'Type Callout is not standard and not mapped.')
def _(d): d.el['p5'].s = 'Callout'


@case('role-unmapped-two', 'manual', ROLE, '7.1', '02-001', 'Types Tip and Hint, both on page 2, are not mapped.', count=2)
def _(d): d.el['ps1'].s, d.el['pss1'].s = 'Tip', 'Hint'


@case('role-chain-open', 'letter', ROLE, '7.1', '02-001', 'Body -> Text -> Copy, and Copy is not standard.')
def _(d): d.rolemap['Text'] = 'Copy'


@case('role-circular', 'letter', ROLE, '7.1', '02-003', 'Strong -> Bold -> Strong.')
def _(d): d.rolemap.update(Strong='Bold', Bold='Strong')


@case('role-standard-remapped', 'report', ROLE, '7.1', '02-004', 'Standard type Note is mapped to P.')
def _(d): d.rolemap['Note'] = 'P'


@case('role-h7-unmapped', 'mixed', ROLE, '7.1', '02-001', 'H7 is not a standard type in ISO 32000-1, so it needs a mapping.')
def _(d): del d.rolemap['H7']


@case('role-pdf2-type', 'form', ROLE, '7.1', '02-001', 'Em is a standard type only in PDF 2.0; ISO 14289-1 uses the ISO 32000-1 list.')
def _(d): d.el['p2'].s = 'Em'


# ---------------------------------------------------------------- headings
@case('head-first-h2', 'report', HEAD, '7.4.2', '14-002', 'The first heading is H2.')
def _(d): d.el['h1'].s = 'P'


@case('head-skip', 'form', HEAD, '7.4.2', '14-003', 'H1 is followed by H3.')
def _(d): d.el['h2'].s = 'H3'


@case('head-skip-late', 'report', HEAD, '7.4.2', '14-003', 'On page 3 H2 is followed by H4.')
def _(d): d.el['h3b'].s = 'H4'


@case('head-skip-rolemap', 'letter', HEAD, '7.4.2', '14-003', 'Title2 on page 2 becomes a type mapped to H4; the sequence is H1 H2 H4.')
def _(d):
    d.rolemap['Title3'] = 'H4'
    d.el['h2b'].s = 'Title3'


@case('head-skip-h7', 'mixed', HEAD, '7.4.3', '14-003', 'H6 is followed by H8 (mapped to P); H7 and up follow the same rule.')
def _(d):
    d.el['h7'].s = 'H8'
    d.rolemap = {'H8': 'P', 'Aside': 'Note'}


@case('head-mixed', 'manual', HEAD, '7.4.4', '14-007', 'One H2 among H headings.')
def _(d): d.el['hss3'].s = 'H2'


@case('head-two-h', 'manual', HEAD, '7.4.4', '14-006', 'A section has two H children.')
def _(d): d.el['pss2'].s = 'H'


# ---------------------------------------------------------------- tables
@case('table-no-scope', 'report', TAB, '7.5', '15-003', 'Neither Scope nor Headers in a table with one header row.')
def _(d):
    for k in ('th7', 'th8'):
        d.el[k].a.clear()


@case('table-no-scope-two', 'report', TAB, '7.5', '15-003', 'Both tables on page 2 have headers without Scope or Headers/IDs.', count=2)
def _(d):
    for i in range(1, 9):
        d.el['th%d' % i].a.clear()


@case('table-headers-dangling', 'letter', TAB, '7.5', '15-003', 'Headers of a cell names an ID that does not exist, and no TH has Scope.')
def _(d): d.el['q2'].a['A'] = {'O': N('Table'), 'Headers': [b'r9', b'c9']}


@case('table-td-in-table', 'manual', TAB, '7.2', '09-004', 'TD is a direct child of Table (ISO 32000-1 Table 337).')
def _(d): d.el['td3'].move(d.el['table1'])


@case('table-tr-outside', 'report', TAB, '7.2', '09-004', 'A TR is a child of Document, not of a table part.')
def _(d): d.el['td10'].parent.move(d.el['doc'], 9)


@case('table-p-in-tr', 'letter', TAB, '7.2', '09-004', 'A row contains a paragraph (type Body, mapped to P) next to its cells.')
def _(d): d.el['z2'].s = 'Body'; d.el['z2'].a.clear()


@case('table-two-thead', 'report', TAB, '7.2', '09-004', 'Two THead elements; Table 337 allows one.')
def _(d): d.el['tfoot1'].s = 'THead'


@case('table-thead-no-tbody', 'report', TAB, '7.2', '09-004', 'THead followed by plain rows, without TBody.')
def _(d):
    for tr in list(d.el['tbody1'].kids):
        tr.move(d.el['table1'], len(d.el['table1'].kids) - 2)
    for k in ('tbody1', 'tfoot1'):
        e = d.el[k]
        for tr in list(e.kids):
            tr.move(d.el['table1'])
        d.el['table1'].kids.remove(e)


@case('table-caption-middle', 'report', TAB, '7.2', '09-004', 'Caption between THead and TBody; it must be first or last (ISO 32000-1 Table 337).')
def _(d): d.el['cap1'].move(d.el['table1'], 1)


@case('table-p-in-tbody', 'report', TAB, '7.2', '09-004', 'TBody contains a paragraph.')
def _(d): d.pages[1].text(d.E('P', d.el['tbody1']), 'Subtotal follows')


@case('table-th-in-thead', 'report', TAB, '7.2', '09-004', 'Header cells are direct children of THead, without a TR.')
def _(d):
    h = d.el['thead1']
    for c in list(h.kids[0].kids):
        c.move(h)
    del h.kids[0]


# ---------------------------------------------------------------- lists, contents, ruby
@case('list-li-outside', 'manual', NEST, '7.6', '09-005', 'An LI is a child of the section.')
def _(d): d.el['li2'].move(d.el['sect2'])


@case('list-p-in-l', 'report', NEST, '7.6', '09-005', 'L has a P child.')
def _(d): d.pages[0].text(d.E('P', d.el['list1']), 'And more to come')


@case('list-lbody-in-l', 'report', NEST, '7.6', '09-005', 'LBody is a direct child of L.')
def _(d):
    li = d.el['list1'].kids[2]
    li.kids[1].move(d.el['list1'])


@case('list-p-in-li', 'letter', NEST, '7.6', '09-005', 'LI has a child of type Body (mapped to P); its children may be Lbl and LBody.')
def _(d): d.el['list1'].kids[1].kids[1].s = 'Body'


@case('list-p-in-li-two', 'manual', NEST, '7.6', '09-005', 'Two items of the nested list have P instead of LBody.', count=2)
def _(d):
    for li in d.el['list2'].kids:
        li.kids[1].s = 'P'


@case('list-caption-last', 'manual', NEST, '7.6', '09-005', 'The list caption comes after the items. Table 336 puts it first, but in a "should" sentence.', expect='disputed', count=0)
def _(d): d.el['lcap'].move(d.el['list1'])


@case('toc-toci-outside', 'manual', NEST, '7.2', '09-006', 'A TOCI is a child of Document.')
def _(d): d.el['toci3'].move(d.el['doc'], 2)


@case('toc-p-inside', 'manual', NEST, '7.2', '09-006', 'TOC has a P child (ISO 32000-1 Table 333).')
def _(d): d.el['toci2'].s = 'P'


@case('ruby-no-rt', 'mixed', NEST, '7.2', '09-007', 'Ruby has its base text but no RT.')
def _(d): d.el['rt'].s = 'Span'


@case('ruby-rb-outside', 'mixed', NEST, '7.2', '09-007', 'RB is used outside Ruby.')
def _(d): d.pages[1].text(d.E('RB', d.el['p2']), 'stray', 'C')


@case('warichu-no-wt', 'mixed', NEST, '7.2', '09-008', 'Warichu contains P instead of WT.')
def _(d): d.el['wt'].s = 'P'


# ---------------------------------------------------------------- figures, formulas, notes
@case('fig-no-alt', 'report', FIG, '7.3', '13-004', 'The second figure on page 1 has no Alt or ActualText.')
def _(d): d.el['fig2'].a.clear()


@case('fig-no-alt-two', 'report', FIG, '7.3', '13-004', 'Both figures on page 1 lack Alt.', count=2)
def _(d): d.el['fig1'].a.clear(); d.el['fig2'].a.clear()


@case('fig-empty-alt', 'mixed', FIG, '7.3', '13-004', 'An empty Alt does not represent the content.')
def _(d): d.el['fig1'].a['Alt'] = ''


@case('fig-role-no-alt', 'letter', FIG, '7.3', '13-004', 'Type Chart is mapped to Figure and has no Alt.')
def _(d):
    d.rolemap.update(Chart='Graphic', Graphic='Figure')
    picture(d.pages[1], d.E('Chart', d.el['doc']), 'Im1', 8)


@case('formula-no-alt', 'manual', FIG, '7.7', '17-002', 'A formula has no Alt.')
def _(d): d.el['formula2'].a.clear()


@case('formula-no-alt-two', 'manual', FIG, '7.7', '17-002', 'Both formulas on page 3 have no Alt.', count=2)
def _(d): d.el['formula1'].a.clear(); d.el['formula2'].a.clear()


@case('formula-actualtext-only', 'manual', FIG, '7.7', '17-002', '7.7 says a Formula shall have an Alt attribute; unlike 7.3 it names no alternative.')
def _(d): d.el['formula1'].a = {'ActualText': 'Q = A v'}


@case('note-no-id', 'report', NOTE, '7.9', '19-003', 'The note on page 2 has no ID.')
def _(d): d.el['note2'].a.clear()


@case('note-no-id-role', 'mixed', NOTE, '7.9', '19-003', 'Aside is mapped to Note and has no ID.')
def _(d): d.el['aside1'].a.clear()


@case('note-duplicate-id', 'manual', NOTE, '7.9', '19-004', 'Two notes share one ID.')
def _(d): d.el['note2'].a['ID'] = 'n1'


@case('note-no-id-two', 'manual', NOTE, '7.9', '19-003', 'Both notes on page 4 have no ID.', count=2)
def _(d): d.el['note1'].a.clear(); d.el['note2'].a.clear()
