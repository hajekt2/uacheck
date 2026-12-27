"""Files that look wrong but are allowed, and disputed files that are reported without a score."""
import defects_objects as do
import defects_structure as ds
from bases import bullets, image, picture, scope, table
from model import DEL, MC, Annot, Font, Form
from pdfwrite import Name as N, Obj
from registry import case


def ok(cid, base, topic, clause, why):
    return case('ok-' + cid, base, topic, clause, '', why, expect='allowed', count=0)


# ---------------------------------------------------------------- document and language
def without_catalog_lang(d, furniture):
    """The report without a catalog Lang. furniture: header and footer text declares its language as well."""
    d.cat['Lang'] = DEL
    d.outline, d.xmp['lang'] = [], 'en'
    for k in ('link1', 'link2'):
        d.pages[2].annots.remove(d.an[k])
        d.el[k].kids.remove(d.an[k])
        d.el[k].s = 'Span'
    for e in d.el['doc'].kids:
        e.a['Lang'] = 'en-US'
    for p in d.pages:
        for m in p.items if furniture else ():
            if m.props.get('Type') == 'Pagination':
                ds.speak(m, 'en-US')


@ok('no-catalog-lang', 'report', ds.LANG, '7.2', 'No catalog Lang; every top-level element, the header and footer text and the metadata title declare a language, and no outline or annotation text needs one.')
def _(d): without_catalog_lang(d, True)


@ok('lang-on-document', 'nolang', ds.LANG, '7.2', 'Only the Document element declares the language; children inherit it (ISO 32000-1 14.9.2.3).')
def _(d):
    d.el['doc'].a['Lang'] = 'en'
    for k in ('h1', 'p1', 'p5', 'fig1'):
        d.el[k].a.pop('Lang')


@ok('lang-on-text', 'nolang', ds.LANG, '7.2', 'The language is declared on the marked content instead of the element.')
def _(d):
    ds.speak(d.el['p5'].kids[0], 'en')
    d.el['p5'].a.pop('Lang')


@ok('lang-subtags', 'letter', ds.LANG, '7.2', 'Unusual but well-formed identifiers: x-hafen and de-AT-1996.')
def _(d):
    d.el['de'].a['Lang'] = 'de-AT-1996'
    d.el['body3'].a['Lang'] = 'x-hafen'


@ok('header-1.4', 'manual', ds.DOC, '6.1', 'The header says 1.4; the version number does not decide conformance.')
def _(d): d.out['version'] = '1.4'


@ok('info-title-differs', 'form', ds.DOC, '7.1', 'The Info dictionary has another title; readers ignore it.')
def _(d): d.info = {'Title': 'untitled3.docx', 'Producer': 'x'}


@ok('no-info-suspects-false', 'mixed', ds.DOC, '7.1', 'No Info dictionary, and Suspects is written out as false.')
def _(d):
    d.info = None
    d.cat['MarkInfo'] = {'Marked': True, 'Suspects': False, 'UserProperties': False}


# ---------------------------------------------------------------- tagging
@ok('artifact-in-form', 'letter', ds.TAG, '7.1', 'A form holds a tagged paragraph and, beside it, its own Artifact sequence.')
def _(d): d.slip.items.insert(1, MC('Artifact', [b'0.5 w 0 0 480 80 re S'], props={'Type': N('Layout')}))


@ok('form-content-twice', 'report', ds.TAG, '7.20', 'A form without MCIDs is shown twice inside the marked content of two figures.')
def _(d):
    f = Form(d, 40, 20)
    f.items = [b'0.2 0.5 0.3 rg 0 0 40 20 re f']
    for i, y in enumerate((300, 340)):
        p = d.pages[2]
        p.add(d.E('Figure', d.el['doc'], Alt='Green flag number %d' % (i + 1)), [p.use('Flag', 60, y, f)])


@ok('form-text-in-p', 'mixed', ds.TAG, '7.20', 'The text of a paragraph is in a form without MCIDs; the page marks the place that shows it.')
def _(d):
    f = Form(d, 300, 20)
    f.items = [f.show('Text kept in a form', 'M', 11, 2, 5)]
    p = d.pages[1]
    p.add(d.E('P', d.el['doc']), [p.use('Txt', 60, 200, f)])


@ok('invisible-text-artifact', 'report', ds.TAG, '7.1', 'Invisible repeated text is marked as an artifact.')
def _(d):
    p = d.pages[1]
    p.artifact([p.show('Measurements', 'F1', 15, 60, 782, mode=3)])


@ok('scanned-page', 'fonts', ds.TAG, '7.1', 'A page image is an artifact and the recognised text over it is tagged and invisible.')
def _(d):
    p = d.pages[1]
    p.artifact([p.use('Scan', 0, 0, image(3), 595, 300)])
    p.add(d.E('P', d.el['doc']), [p.show('Recognised text', 'A1', 12, 60, 200, mode=3)])


@ok('clip-and-state', 'manual', ds.TAG, '7.1', 'Unmarked operators that paint nothing: a clip path, colours and an empty text object.')
def _(d): d.pages[2].items[1:1] = [b'q 0 0 595 842 re W n 0.2 g BT /S 9 Tf 10 10 Td ET Q']


@ok('mcid-gaps', 'report', ds.TAG, '7.1', 'MCIDs start at 4 and use only every third number.')
def _(d):
    d.mcid_step = 3
    for p in d.pages:
        p.mcid0 = 4


@ok('tag-name-differs', 'letter', ds.TAG, '7.1', 'The marked-content tag is not the structure type; the tree decides the type.')
def _(d):
    for k in ('body3', 'body4'):
        d.el[k].kids[0].tag = 'Content'


@ok('element-over-pages', 'report', ds.TAG, '7.1', 'One paragraph continues on the next page.')
def _(d):
    p = d.pages[2]
    p.add(d.el['p5'], [p.show('continued on this page', 'F1', 11, 60, 200)])


@ok('empty-elements', 'form', ds.TAG, '7.1', 'Elements without content are allowed: an empty P and an empty Sect.')
def _(d): d.E('P', d.el['doc']); d.E('Sect', d.el['doc'])


@ok('nested-artifacts', 'fonts', ds.TAG, '7.1', 'An Artifact sequence inside another Artifact sequence.')
def _(d): d.pages[0].artifact([b'0.9 g 0 0 595 20 re f', MC('Artifact', [b'0.5 g 0 0 100 20 re f'])], Type=N('Layout'))


# ---------------------------------------------------------------- role map and nesting
@ok('role-long-chain', 'report', ds.ROLE, '7.1', 'A mapping over four custom types that ends at P.')
def _(d):
    d.rolemap = {'Intro': 'Lead', 'Lead': 'Copy', 'Copy': 'Prose', 'Prose': 'P'}
    d.el['p1'].s = 'Intro'


@ok('role-case', 'manual', ds.ROLE, '7.1', 'Type names p and Table1 are custom names; names are case-sensitive.')
def _(d):
    d.rolemap = {'p': 'P', 'Table1': 'Table'}
    d.el['p1'].s, d.el['table1'].s = 'p', 'Table1'


@ok('nesting-deep', 'manual', ds.NEST, '7.2', 'A table in a list item, a list in a table cell and a figure in a paragraph.')
def _(d):
    p = d.pages[2]
    body = d.el['li2a'].kids[1]
    t = d.E('Table', body)
    table(d, p, (120, 300), [(t, [('TH', 'Leaf', scope('Column'), 'x1'), ('TH', 'Step', scope('Column'), 'x2')]),
                                (t, [('TD', 'Left', {}, 'x3'), ('TD', '', {}, 'x4')])], 'S', 'S')
    bullets(d, p, d.E('L', d.el['x4']), ['Unlock', 'Turn'], 'S', x=300, label='-')
    picture(p, d.E('Figure', d.el['pq'], Alt='Sketch of a gate'), 'Im1', 5, 40, 30)


@ok('note-inside', 'report', ds.NOTE, '7.9', 'A note sits inside the paragraph that refers to it and contains a list.')
def _(d):
    n = d.el['note1']
    n.move(d.el['intro'])
    bullets(d, d.pages[0], d.E('L', n), ['See the plan'], x=70)


@ok('list-no-label', 'manual', ds.NEST, '7.6', 'Items have LBody only; Lbl is optional.')
def _(d):
    for li in d.el['list2'].kids:
        m = li.kids[0].kids[0]
        del li.kids[0]
        d.pages[2].items[d.pages[2].items.index(m)] = MC('Artifact', m.body)


@ok('list-label-only', 'report', ds.NEST, '7.6', 'One item has a label and no body; 7.6 says Lbl and LBody may be included.')
def _(d):
    li = d.el['list1'].kids[1]
    m = li.kids[1].kids[0]
    li.kids[0].kids.append(m)
    m.el = li.kids[0]
    del li.kids[1]


@ok('ruby-no-rp', 'mixed', ds.NEST, '7.2', 'RB followed by RT, without RP; ISO 32000-1 Table 339 allows that.')
def _(d):
    r = d.el['ruby']
    for k in ('rp1', 'rp2'):
        e = d.el[k]
        m = e.kids[0]
        d.pages[0].items[d.pages[0].items.index(m)] = MC('Artifact', m.body)
        r.kids.remove(e)


# ---------------------------------------------------------------- headings
@ok('head-sequence', 'report', ds.HEAD, '7.4.2', 'H1 H2 H3 H4 H3 H4 H3 H4 H2 H3, the sequence of NOTE 3.')
def _(d):
    for i, n in enumerate((4, 3, 4, 3, 4, 2, 3)):
        d.pages[2].text(d.E('H%d' % n, d.el['doc']), 'Part %d' % (i + 1), 'F2', 12)


@ok('head-many-h1', 'form', ds.HEAD, '7.4.2', 'Two H1; the clause lets any level repeat.')
def _(d): d.el['h2'].s = 'H1'


@ok('head-none', 'fonts', ds.HEAD, '7.4.2', 'No heading tags at all: the rules start with "if any heading tags are used".')
def _(d): d.el['h1'].s = 'P'


@ok('head-ends-low', 'letter', ds.HEAD, '7.4.2', 'From H3 back to H1; going up may jump.')
def _(d):
    for n in (3, 1):
        d.pages[1].text(d.E('H%d' % n, d.el['doc']), 'Level %d' % n, 'B', 12)


# ---------------------------------------------------------------- tables
@ok('table-headers-ids', 'report', ds.TAB, '7.5', 'Headers and IDs instead of Scope.')
def _(d):
    for k, i in (('th7', 'sensor'), ('th8', 'year')):
        d.el[k].a = {'ID': i}
    for k, i in (('td7', 'sensor'), ('td9', 'sensor'), ('td8', 'year'), ('td10', 'year')):
        d.el[k].a = {'A': {'O': N('Table'), 'Headers': [i.encode()]}}


@ok('table-scope-classmap', 'manual', ds.TAB, '7.5', 'Scope comes from the class map (ISO 32000-1 14.7.5.2).')
def _(d):
    d.classmap = {'colhead': {'O': N('Table'), 'Scope': N('Column')}}
    for k in ('th1', 'th2'):
        d.el[k].a = {'C': N('colhead')}


@ok('table-scope-array', 'report', ds.TAB, '7.5', 'Scope is in the second attribute object of an array with revision numbers.')
def _(d):
    for k in ('th7', 'th8'):
        d.el[k].a = {'A': [{'O': N('Layout'), 'TextAlign': N('Start')}, 0, {'O': N('Table'), 'Scope': N('Both')}, 0]}


@ok('table-no-headers', 'report', ds.TAB, '7.5', 'A table without TH: "Tables should include headers" is a recommendation.')
def _(d):
    for k in ('th7', 'th8'):
        d.el[k].s = 'TD'
        d.el[k].a.clear()


@ok('table-caption-last', 'report', ds.TAB, '7.2', 'The caption is the last child of the table.')
def _(d): d.el['cap1'].move(d.el['table1'])


@ok('table-empty-cells', 'letter', ds.TAB, '7.5', 'Two cells have no content.')
def _(d):
    for k in ('q2', 'z3'):
        m = d.el[k].kids.pop()
        d.pages[0].items.remove(m)


@ok('table-spans', 'report', ds.TAB, '7.5', 'RowSpan and ColSpan cells that fill the grid exactly.')
def _(d):
    p = d.pages[2]
    t = d.E('Table', d.el['doc'])
    c = scope('Column')
    table(d, p, (64, 200, 320), [
        (t, [('TH', 'Place', scope('Column', RowSpan=2), 'y1'), ('TH', 'Level', scope('Column', ColSpan=2), 'y2')]),
        (t, [('TH', 'Low', c, 'y3'), ('TH', 'High', c, 'y4')]),
        (t, [('TD', 'Lock', {}, 'y5'), ('TD', '1', {}, 'y6'), ('TD', '2', {}, 'y7')])])


# ---------------------------------------------------------------- figures
@ok('fig-actualtext', 'report', ds.FIG, '7.3', 'ActualText instead of Alt; 7.3 accepts replacement text.')
def _(d): d.el['fig2'].a = {'ActualText': 'LOCK 2'}


@ok('fig-with-caption', 'mixed', ds.FIG, '7.3', 'A Caption inside a Figure that has Alt.')
def _(d): d.pages[1].text(d.E('Caption', d.el['fig1']), 'Anchor, 1874', 'C')


# ---------------------------------------------------------------- annotations
@ok('annot-hidden', 'report', do.ANN, '7.18.1', 'A hidden comment is neither tagged nor described; the clause exempts it.')
def _(d): Annot(d.pages[2], 'Text', [500, 700, 518, 718], F=2)


@ok('annot-outside-cropbox', 'form', do.ANN, '7.18.1', 'An untagged square outside the CropBox but inside the MediaBox.')
def _(d):
    d.pages[1].over['CropBox'] = [0, 0, 595, 700]
    Annot(d.pages[1], 'Square', [100, 750, 200, 800], F=4)


@ok('annot-popup-bare', 'form', do.ANN, '7.18.1', 'A second comment with a Popup that is neither tagged nor described; the 2014 edition exempts Popup.')
def _(d):
    a = Annot(d.pages[1], 'Text', [500, 300, 518, 318], F=28, Contents='Check this length')
    Annot(d.pages[1], 'Popup', [400, 200, 560, 280], Parent=a.obj, F=28, Open=True)
    d.E('Annot', d.el['doc']).kids.append(a)


@ok('annot-alt', 'form', do.ANN, '7.18.1', 'No Contents, but the Annot element has Alt.')
def _(d):
    del d.an['mark'].d['Contents']
    d.el['annot4'].a['Alt'] = 'Check the length twice'


@ok('widget-alt', 'form', do.ANN, '7.18.1', 'No TU, but the Form element has Alt.')
def _(d):
    del d.an['w2'].d['TU']
    d.el['form2'].a['Alt'] = 'Length in metres'


def hidden_widget(d):
    a = Annot(d.pages[0], 'Widget', [60, 100, 160, 120], F=2, FT=N('Tx'), T='token', DA=b'/T 10 Tf 0 g')
    d.cat['AcroForm'].value['Fields'].append(a.obj)
    return a


@ok('widget-hidden', 'form', do.ANN, '7.18.1', 'A hidden field is tagged as Form and has no description; 7.18.1 exempts hidden annotations.')
def _(d): d.E('Form', d.el['doc']).kids.append(hidden_widget(d))


@ok('link-two-annots', 'report', do.ANN, '7.18.5', 'One Link element with two link annotations, for a link over two lines.')
def _(d):
    p, e = d.pages[2], d.el['link1']
    p.add(e, [p.show('and older tables', 'F1', 11, 60, 300)])
    e.kids.append(Annot(p, 'Link', [60, 297, 150, 311], Border=[0, 0, 0], F=4, Contents='Daily table of levels',
                        A={'S': N('URI'), 'URI': b'https://example.org/levels'}))


@ok('link-around-figure', 'letter', do.ANN, '7.18.5', 'A Link contains a Figure with Alt and the annotation.')
def _(d):
    p = d.pages[1]
    e = d.E('Link', d.E('Body', d.el['doc']))
    picture(p, d.E('Figure', e, Alt='Logo of the bank'), 'Im1', 5, 60, 30)
    e.kids.append(Annot(p, 'Link', [60, p.y + 14, 120, p.y + 44], F=4, Contents='Open the bank page',
                        A={'S': N('URI'), 'URI': b'https://example.org/bank'}))


@ok('form-role-attribute', 'fonts', do.ANN, '7.14', 'A non-interactive form field: Form with a PrintField Role and text content.')
def _(d):
    p = d.pages[1]
    e = d.E('Form', d.el['doc'], A={'O': N('PrintField'), 'Role': N('tv'), 'Desc': 'Name of the reader'})
    p.add(e, [p.show('................', 'A1', 11, 60, 300)])


# ---------------------------------------------------------------- optional content, files, security
@ok('oc-no-name', 'mixed', do.OBJ, '7.10', 'D has no Name and there is no Configs; Name is required only when Configs has an entry.')
def _(d):
    del d.oc_d['Name']
    del d.cat['OCProperties']['Configs']


@ok('oc-empty-configs', 'mixed', do.OBJ, '7.10', 'D has no Name and Configs is empty.')
def _(d):
    del d.oc_d['Name']
    d.cat['OCProperties']['Configs'] = []


@ok('file-no-desc', 'form', do.OBJ, '7.11', 'Embedded file without Desc, which is only recommended.')
def _(d): del d.fs.value['Desc']


@ok('file-external', 'report', do.OBJ, '7.11', 'A link to another file uses a file specification with F only; nothing is embedded.')
def _(d): d.an['link1'].d['A'] = {'S': N('GoToR'), 'F': {'Type': N('Filespec'), 'F': b'levels.pdf'}, 'D': [0, N('Fit')]}


# ---------------------------------------------------------------- fonts
def okf(cid, base, clause, why):
    return ok(cid, base, do.FONT, clause, why)


@okf('font-unused', 'report', '7.21.4.1', 'Page 2 lists a font that is not embedded and never used.')
def _(d):
    d.pages[1].fonts['F9'] = Obj({'Type': N('Font'), 'Subtype': N('Type1'), 'BaseFont': N('Times-Roman')})


@okf('font-mode3', 'nolang', '7.21.4.1', 'A font used only in rendering mode 3 is not embedded.')
def _(d):
    d.fonts['G'] = f = Font('tt', bold=True)
    f.tweak.append(lambda P: P['desc'].pop('FontFile2'))
    p = d.pages[0]
    p.add(d.E('P', d.el['doc'], Lang='en'), [p.show('Search text', 'G', 11, 60, 200, mode=3)])


okf('font-supplement-higher', 'fonts', '7.21.3.1', 'The CIDFont has Supplement 4 and the CMap 1; the clause asks for greater or equal.')(
    do.opt('A4', ros=('Example', 'Latin', 4), cmap_ros=('Example', 'Latin', 1)))
okf('font-usecmap-listed', 'mixed', '7.21.3.3', 'The embedded CMap refers to Identity-H, which Table 118 lists.')(
    do.opt('M', cmap_use='Identity-H'))
okf('font-no-tounicode-tt', 'fonts', '7.21.7', 'A non-symbolic TrueType font without ToUnicode is exempt.')(do.opt('A1', tu=False))


@okf('font-no-tounicode-t1', 'fonts', '7.21.7', 'Type 1 font with custom codes, Adobe glyph names and no ToUnicode.')
def _(d):
    f = d.fonts['A7']
    f.opt['tu'] = False

    def t(P):
        w = P['font']['Widths']
        P['font'].update(Encoding={'Type': N('Encoding'), 'Differences': [31, N('T')]}, FirstChar=31,
                         Widths=[w[ord('T') - 32], *w])
    f.tweak.append(t)
    p = d.pages[1]
    p.add(d.el['A7-1'], [p.show('', 'A7', 11, 60, 200, raw=b'\x1fype')])


okf('font-symbolic-one-cmap', 'fonts', '7.21.6', 'A symbolic TrueType font with exactly one subtable, (1,0).')(do.opt('A2', cmaps=['10']))
okf('font-macroman', 'nolang', '7.21.6', 'MacRomanEncoding for a non-symbolic TrueType font.')(
    do.tweak('F')(lambda P: P['font'].update(Encoding=N('MacRomanEncoding'))))
okf('font-width-rounded', 'report', '7.21.5', 'One width differs by 0.9 units; the limit is 1.')(
    do.tweak('F2')(lambda P: do.widen(P, ord('a') - P['font']['FirstChar'], 0.9)))


@okf('font-cidset-complete', 'letter', '7.21.4.2', 'A CIDSet that lists every glyph of the subset.')
def _(d): d.fonts['B'].tweak.append(lambda P: do.cidset(P, range(do.cidcount(d, 'B'))))


@okf('font-differences', 'report', '7.21.6', 'Differences with Adobe glyph names on a font with a (3,1) cmap.')
def _(d):
    d.fonts['F2'].tweak.append(lambda P: P['font'].update(Encoding={
        'Type': N('Encoding'), 'BaseEncoding': N('WinAnsiEncoding'), 'Differences': [65, N('A'), 97, N('a')]}))


# ---------------------------------------------------------------- disputed: reported, never scored
def dis(cid, base, topic, clause, why):
    return case('disputed-' + cid, base, topic, clause, '', why, expect='disputed', count=0)


@dis('irregular-table', 'report', ds.TAB, '7.5', 'A row has one cell too few. ISO 14289-1 has no such rule and Matterhorn 01-006 NOTE 3 says irregular tables are not prohibited.')
def _(d):
    e = d.el['td10']
    d.pages[1].items.remove(e.kids[0])
    e.parent.kids.remove(e)


@dis('rowspan-overlap', 'report', ds.TAB, '7.5', 'A RowSpan runs into the next row, so cells overlap. Same reasoning as the irregular table.')
def _(d): d.el['td7'].a = {'A': {'O': N('Table'), 'RowSpan': 2}}


@dis('identity-rolemap', 'report', ds.ROLE, '7.1', 'P is mapped to P. "Shall not be remapped" can be read as "not to another type".')
def _(d): d.rolemap['P'] = 'P'


@dis('unused-bad-rolemap', 'report', ds.ROLE, '7.1', 'The role map has a circular pair that no element uses.')
def _(d): d.rolemap.update(Foo='Bar', Bar='Foo')


@dis('empty-lang', 'report', ds.LANG, '7.2', 'Catalog Lang is an empty string, which ISO 32000-1 14.9.2 defines as "unknown".')
def _(d): d.cat['Lang'] = ''


@dis('empty-title', 'report', ds.DOC, '7.1', 'dc:title is present and empty; Matterhorn 06-003 only asks for presence, 06-004 needs a person.')
def _(d): d.xmp['title'] = ''


@dis('charset-extra', 'form', do.FONT, '7.21.4.2', 'CharSet lists a glyph that the program does not have. Matterhorn 31-013 fails it; the clause only requires listing all that are present.')
def _(d): d.fonts['T'].tweak.append(lambda P: do.charset(P, P['glyphs'] + ['Zcaron']))


@dis('list-in-list', 'manual', ds.NEST, '7.6', 'L is a direct child of L. Table 336 describes LI and Caption children in "should" wording.')
def _(d): d.el['list2'].move(d.el['list1'])


@dis('contents-lang-element', 'nolang', ds.LANG, '7.2', 'Contents of a comment; only the Annot element declares a language.')
def _(d):
    a = Annot(d.pages[1], 'Text', [500, 700, 518, 718], F=28, Contents='Check the date')
    d.E('Annot', d.el['doc'], Lang='en').kids.append(a)


@dis('artifact-lang', 'report', ds.LANG, '7.2', 'No catalog Lang, all tagged text declares a language, but header and footer artifacts do not. 7.2 speaks of content in general; artifacts are not read.')
def _(d): without_catalog_lang(d, False)


@dis('printermark-contents', 'form', do.ANN, '7.18.8', 'A printer mark without Contents: 7.18.1 asks "any annotation" for a description, 7.18.8 makes printer marks artifacts.')
def _(d): del d.an['printer'].d['Contents']


@dis('widget-hidden-untagged', 'form', do.ANN, '7.18.4', 'A hidden field is not in the structure tree. It is unclear whether the exemption in 7.18.1 ("this clause") reaches the Form rule in 7.18.4.')
def _(d): hidden_widget(d)


@dis('corner-header-unlinked', 'letter', ds.TAB, '7.5', 'All data cells have Headers, but no cell names the header in the top left corner and it has no Scope.')
def _(d):
    for k in ('th4', 'th5', 'th6'):
        del d.el[k].a['A']
