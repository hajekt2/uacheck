"""Seeded defects: annotations, forms, optional content, files, security, XObjects and fonts. One defect per file."""
from bases import XFA_CONFIG
from model import DEL, Annot, Form
from pdfwrite import Name as N, Obj, Stream
from registry import case

ANN, OBJ, FONT = 'annotations and forms', 'optional content, files, XObjects, security', 'fonts'


# ---------------------------------------------------------------- annotations
@case('annot-untagged', 'form', ANN, '7.18.1', '28-002', 'The comment on page 1 is not in the structure tree.')
def _(d): d.el['doc'].kids.remove(d.el['annot1'])


@case('annot-in-p', 'form', ANN, '7.18.1', '28-002', 'The highlight on page 2 hangs directly under P, not under Annot.')
def _(d):
    a = d.el['annot4']
    a.parent.kids[a.parent.kids.index(a)] = a.kids[0]


@case('annot-no-contents', 'form', ANN, '7.18.1', '28-004', 'The file attachment has neither Contents nor Alt on its element.')
def _(d): del d.an['attach'].d['Contents']


@case('annot-no-contents-two', 'form', ANN, '7.18.1', '28-004', 'Two annotations on page 2 have no description.', count=2)
def _(d):
    del d.an['mark'].d['Contents'], d.an['screen'].d['Contents']


@case('annot-unknown-subtype', 'report', ANN, '7.18.2', '28-006 28-002', 'Subtype Stamp3D is not in ISO 32000-1; it must meet 7.18.1 but is not tagged.')
def _(d): Annot(d.pages[1], 'Stamp3D', [400, 100, 460, 140], F=4, Contents='Approved')


@case('annot-trapnet', 'form', ANN, '7.18.2', '28-007', 'A TrapNet annotation is not allowed.')
def _(d):
    ap = Form(d, 595, 842)
    ap.over.update(PCM=N('DeviceCMYK'))
    ap.items = [b'/Artifact BMC EMC']
    a = Annot(d.pages[1], 'TrapNet', [0, 0, 595, 842], F=68, AP={'N': ap.obj}, Version=[], Contents='Trapping')
    d.E('Annot', d.el['doc']).kids.append(a)  # tagged and described, so that only the subtype is wrong


@case('tabs-missing', 'report', ANN, '7.18.3', '28-008', 'Page 3 has links but no Tabs key.')
def _(d): d.pages[2].over['Tabs'] = DEL


@case('tabs-r', 'letter', ANN, '7.18.3', '28-009', 'Tabs is R (row order) on page 2.')
def _(d): d.pages[1].over['Tabs'] = N('R')


@case('widget-no-tu', 'form', ANN, '7.18.1', '28-005', 'The second text field has no TU and its Form element no Alt.')
def _(d): del d.an['w2'].d['TU']


@case('widget-no-tu-parent', 'form', ANN, '7.18.1', '28-005', 'The check box takes its field keys from a parent field, and that has no TU.')
def _(d): del d.power.value['TU']


@case('widget-no-tu-two', 'form', ANN, '7.18.1', '28-005', 'Two fields on page 1 have no TU.', count=2)
def _(d):
    del d.an['w1'].d['TU'], d.an['w3'].d['TU']


@case('widget-in-p', 'form', ANN, '7.18.4', '28-010', 'The third field is inside P instead of Form.')
def _(d): d.el['form3'].s = 'P'


@case('widget-untagged', 'form', ANN, '7.18.4', '28-010', 'The check box is not in the structure tree.')
def _(d): d.el['doc'].kids.remove(d.el['form4'])


@case('form-extra-child', 'form', ANN, '7.18.4', '', 'A Form without a Role attribute may have one child only, the widget (ISO 32000-1 Table 340); here it also holds the label.')
def _(d):
    m = d.el['row2'].kids.pop()
    m.el, m.tag = d.el['form2'], 'Form'
    d.el['form2'].kids.insert(0, m)
    d.el['doc'].kids.remove(d.el['row2'])


@case('link-in-p', 'letter', ANN, '7.18.5', '28-011', 'The link annotation is under type Body (P).')
def _(d): d.el['link1'].s = 'Body'


@case('link-untagged', 'report', ANN, '7.18.5', '28-011', 'The second link annotation is not in the structure tree.')
def _(d): d.el['link2'].kids.pop()


@case('link-no-contents', 'report', ANN, '7.18.5', '28-012', 'The first link has no Contents.')
def _(d): del d.an['link1'].d['Contents']


@case('link-no-contents-two', 'report', ANN, '7.18.5', '28-012', 'Both links on page 3 have no Contents.', count=2)
def _(d):
    del d.an['link1'].d['Contents'], d.an['link2'].d['Contents']


@case('link-alt-not-contents', 'letter', ANN, '7.18.5', '28-012', 'Alt on the Link element does not replace Contents: 7.18.5 names the key.')
def _(d):
    d.el['link1'].a['Alt'] = 'Pay invoice 2041'
    del d.an['link1'].d['Contents']


@case('media-no-ct', 'form', ANN, '7.18.6.2', '28-014', 'The media clip has no CT.')
def _(d): del d.media.value['CT']


@case('media-no-alt', 'form', ANN, '7.18.6.2', '28-015', 'The media clip has no Alt.')
def _(d): del d.media.value['Alt']


@case('printermark-tagged', 'form', ANN, '7.18.8', '28-017', 'The printer mark is in the structure tree although it counts as an artifact.')
def _(d): d.E('Annot', d.el['doc']).kids.append(d.an['printer'])


# ---------------------------------------------------------------- optional content, files, XFA, security, XObjects
@case('oc-config-no-name', 'mixed', OBJ, '7.10', '20-001', 'The second entry of Configs has no Name.')
def _(d): del d.oc_c2['Name']


@case('oc-config-empty-name', 'mixed', OBJ, '7.10', '20-001', 'The first entry of Configs has an empty Name.')
def _(d): d.oc_c['Name'] = ''


@case('oc-default-no-name', 'mixed', OBJ, '7.10', '20-002', 'D has no Name while Configs is present and not empty.')
def _(d): del d.oc_d['Name']


@case('oc-as', 'mixed', OBJ, '7.10', '20-003', 'AS is used in the default configuration.')
def _(d): d.oc_d['AS'] = [{'Event': N('View'), 'Category': [N('View')], 'OCGs': d.oc_d['ON']}]


@case('file-no-uf', 'mixed', OBJ, '7.11', '21-001', 'One of two embedded files has no UF.')
def _(d): del d.files[1].value['UF']


@case('file-no-uf-two', 'mixed', OBJ, '7.11', '21-001', 'Both embedded files have no UF.', count=2)
def _(d):
    for f in d.files:
        del f.value['UF']


@case('file-no-f-annot', 'form', OBJ, '7.11', '21-001 28-016', 'The file specification of the attachment annotation has no F.')
def _(d): del d.fs.value['F']


@case('xfa-dynamic', 'form', OBJ, '7.15', '25-001', 'dynamicRender is required.')
def _(d): d.xfa[3].value.data = (XFA_CONFIG % 'required').encode()


@case('security-bit10', 'secure', OBJ, '7.16', '26-002', 'Bit 10 of P is 0.')
def _(d): d.out['permissions'] &= ~0x200


@case('xobject-reference', 'mixed', OBJ, '7.20', '30-001', 'The form XObject shown on page 2 is a reference XObject.')
def _(d):
    f = Form(d, 100, 40)
    f.items = [b'0.9 g 0 0 100 40 re f']
    f.over['Ref'] = {'F': {'Type': N('Filespec'), 'F': b'plan.pdf', 'UF': 'plan.pdf'}, 'Page': 0}
    p = d.pages[1]
    p.artifact([p.use('Ref', 400, 300, f)], Type=N('Layout'))


@case('xobject-mcid-twice', 'letter', OBJ, '7.20', '30-002', 'The form with tagged content is shown twice, so its content has no unique place in the structure (ISO 32000-1 14.7.4.2).')
def _(d): d.pages[1].items.append(d.pages[1].use('Slip', 60, 200, d.slip))


# ---------------------------------------------------------------- fonts
def tweak(name):
    return lambda fn: lambda d: d.fonts[name].tweak.append(fn)


def opt(name, **kw):
    return lambda d: d.fonts[name].opt.update(kw)


def F(cid, clause, conditions, why, base='fonts'):
    return case(cid, base, FONT, clause, conditions, why)


F('font-cmap-ordering', '7.21.3.1', '31-002', 'Ordering of the embedded CMap differs from the CIDFont.')(
    opt('A4', cmap_ros=('Example', 'Greek', 0)))
F('font-cmap-registry', '7.21.3.1', '31-001', 'Registry of the embedded CMap differs from the CIDFont.', 'mixed')(
    opt('M', cmap_ros=('Elsewhere', 'Latin', 0)))
F('font-cmap-supplement', '7.21.3.1', '31-003', 'The CIDFont has Supplement 1, the CMap Supplement 3.')(
    opt('A4', ros=('Example', 'Latin', 1), cmap_ros=('Example', 'Latin', 3)))
F('font-no-cidtogidmap', '7.21.3.2', '31-005', 'An embedded CIDFontType2 has no CIDToGIDMap.', 'letter')(
    tweak('B')(lambda P: P['cid'].pop('CIDToGIDMap')))
F('font-bad-cidtogidmap', '7.21.3.2', '31-004', 'CIDToGIDMap is a name other than Identity.')(
    tweak('A3')(lambda P: P['cid'].update(CIDToGIDMap=N('Default'))))
F('font-cmap-not-embedded', '7.21.3.3', '31-006', 'Encoding is the name of a CMap that is not in Table 118 and is not embedded.')(
    tweak('A4')(lambda P: P['font'].update(Encoding=N('Example-Latin-H'))))
F('font-cmap-wmode', '7.21.3.3', '31-007', 'WMode is 1 in the dictionary and 0 in the CMap file.', 'mixed')(
    opt('M', cmap_wmode_dict=1))
F('font-cmap-usecmap', '7.21.3.3', '31-008', 'The embedded CMap refers to a CMap that is not in Table 118.')(
    opt('A4', cmap_use='Example-Base-H'))
F('font-not-embedded', '7.21.4.1', '31-009', 'The bold TrueType font of the headings is not embedded.', 'report')(
    tweak('F2')(lambda P: P['desc'].pop('FontFile2')))
F('font-cid-not-embedded', '7.21.4.1', '31-009', 'The CFF CIDFont is not embedded.', 'mixed')(
    tweak('C')(lambda P: P['desc'].pop('FontFile3')))


@F('font-standard14', '7.21.4.1', '31-009', 'One word on page 2 uses Helvetica without a font program; 7.21.4 gives the standard fonts no exemption.', 'form')
def _(d):
    p, e = d.pages[1], d.el['p5']
    p.fonts['Helv'] = Obj({'Type': N('Font'), 'Subtype': N('Type1'), 'BaseFont': N('Helvetica'),
                           'Encoding': N('WinAnsiEncoding')})
    p.add(e, [b'BT /Helv 11 Tf 60 300 Td (Thanks) Tj ET'])


@F('font-glyph-missing', '7.21.4.1', '31-011', 'The text shows a glyph index one past the end of the font program.', 'letter')
def _(d): d.fonts['R'].opt['omit'] = d.fonts['R'].chars[-1]


@F('font-glyph-missing-t1', '7.21.4.1', '31-011', 'The Type 1 program has no glyph for the letter F, which the text shows.')
def _(d): d.fonts['A6'].opt['omit'] = 'F'


def charset(P, names):
    P['desc']['CharSet'] = ''.join('/' + n for n in names).encode()


F('font-charset-incomplete', '7.21.4.2', '31-012', 'CharSet leaves out a glyph of the embedded Type 1 subset.', 'form')(
    tweak('T')(lambda P: charset(P, P['glyphs'][:-1])))


def cidset(P, bits):
    data = bytearray((max(bits) + 8) // 8)
    for b in bits:
        data[b // 8] |= 0x80 >> b % 8
    P['desc']['CIDSet'] = Obj(Stream(bytes(data)))


def cidcount(d, f):
    return len(d.fonts[f].chars) + 1


@F('font-cidset-incomplete', '7.21.4.2', '31-014', 'CIDSet leaves out three CIDs of the embedded subset.', 'letter')
def _(d): d.fonts['B'].tweak.append(lambda P: cidset(P, [i for i in range(cidcount(d, 'B')) if i not in (4, 5, 9)]))


def widen(P, i, by):
    w = P['font']['Widths']
    w[i] = w[i] + by


F('font-width', '7.21.5', '31-016', 'The width of the letter t is 40 units off in Widths.', 'report')(
    tweak('F1')(lambda P: widen(P, ord('t') - P['font']['FirstChar'], 40)))
F('font-width-cid', '7.21.5', '31-016', 'One width in W is 25 units too small.', 'mixed')(
    tweak('M')(lambda P: P['cid']['W'].__setitem__(9, [P['cid']['W'][9][0] - 25])))
F('font-width-t1', '7.21.5', '31-016', 'The width of the letter e is 12 units off for a Type 1 font.', 'form')(
    tweak('T')(lambda P: widen(P, ord('e') - P['font']['FirstChar'], 12)))
F('font-width-small', '7.21.5', '31-016', 'The width of the letter n is 3 units off; the limit is 1.', 'manual')(
    tweak('S')(lambda P: widen(P, ord('n') - P['font']['FirstChar'], 3)))
F('font-tt-only-symbol-cmap', '7.21.6', '31-017', 'A non-symbolic TrueType font has only a (3,0) cmap.')(
    opt('A1', cmaps=['30']))
F('font-tt-lookup', '7.21.6', '31-018', 'The cmap has no entry for the letter y, which the text shows.', 'nolang')(
    opt('F', omit='y'))
F('font-tt-no-encoding', '7.21.6', '31-019', 'A non-symbolic TrueType font has no Encoding.', 'report')(
    tweak('F2')(lambda P: P['font'].pop('Encoding')))
F('font-tt-no-baseencoding', '7.21.6', '31-020', 'Encoding is a dictionary without BaseEncoding.')(
    tweak('A9')(lambda P: P['font'].update(Encoding={'Type': N('Encoding'), 'Differences': [84, N('T')]})))
F('font-tt-standardencoding', '7.21.6', '31-021', 'Encoding is StandardEncoding.', 'nolang')(
    tweak('F')(lambda P: P['font'].update(Encoding=N('StandardEncoding'))))
F('font-tt-differences-name', '7.21.6', '31-022', 'Differences has a glyph name that is not in the Adobe Glyph List.', 'report')(
    tweak('F2')(lambda P: P['font'].update(Encoding={'Type': N('Encoding'), 'BaseEncoding': N('WinAnsiEncoding'),
                                                     'Differences': [200, N('anchormark')]})))


@F('font-tt-differences-cmap', '7.21.6', '31-023', 'Differences is used and the font has only a (1,0) cmap.')
def _(d):
    d.fonts['A1'].opt['cmaps'] = ['10']
    d.fonts['A1'].tweak.append(lambda P: P['font'].update(Encoding={
        'Type': N('Encoding'), 'BaseEncoding': N('MacRomanEncoding'), 'Differences': [65, N('A')]}))


F('font-symbolic-encoding', '7.21.6', '31-024', 'A symbolic TrueType font has an Encoding.')(
    tweak('A2')(lambda P: P['font'].update(Encoding=N('WinAnsiEncoding'))))
F('font-symbolic-no-cmap', '7.21.6', '31-025', 'The cmap table of a symbolic font has no subtable.')(
    opt('A2', cmaps=[]))
F('font-symbolic-cmaps', '7.21.6', '31-026', 'A symbolic font has two subtables and neither is (3,0).')(
    opt('A2', cmaps=['03', '10']))
F('font-no-tounicode-cid', '7.21.7', '31-027', 'An Identity-H font has no ToUnicode.', 'letter')(
    opt('B', tu=False))
F('font-no-tounicode-cmap', '7.21.7', '31-027', 'A font with a private character collection has no ToUnicode.', 'mixed')(
    opt('M', tu=False))
F('font-no-tounicode-symbolic', '7.21.7', '31-027', 'A symbolic TrueType font has no ToUnicode.')(
    opt('A2', tu=False))


@F('font-no-tounicode-t1', '7.21.7', '31-027', 'A Type 1 glyph is named g17, which says nothing about its character, and there is no ToUnicode.')
def _(d):
    f = d.fonts['A6']
    f.opt.update(rename={'g': 'g17'}, tu=False)
    f.tweak.append(lambda P: P['font'].update(Encoding={'Type': N('Encoding'), 'BaseEncoding': N('WinAnsiEncoding'),
                                                        'Differences': [ord('g'), N('g17')]}))


F('font-tounicode-gap', '7.21.7', '31-027 10-001', 'ToUnicode leaves out one code that the text shows.', 'mixed')(
    tweak('C')(lambda P: P['tu'].pop(7)))
F('font-tounicode-zero', '7.21.7', '31-028', 'ToUnicode maps a used code to U+0000.', 'letter')(
    tweak('R')(lambda P: P['tu'].update({6: b'\0\0'})))
F('font-tounicode-bom', '7.21.7', '31-029', 'ToUnicode maps a used code to U+FEFF.', 'mixed')(
    tweak('C')(lambda P: P['tu'].update({5: b'\xfe\xff'})))
F('font-tounicode-fffe', '7.21.7', '31-029', 'ToUnicode maps a used code to U+FFFE.')(
    tweak('A3')(lambda P: P['tu'].update({3: b'\xff\xfe'})))
F('font-tounicode-zero-unused', '7.21.7', '31-028', 'ToUnicode maps an unused code to U+0000; the rule covers all values in the CMap.')(
    tweak('A3')(lambda P: P['tu'].update({900: b'\0\0'})))


@F('font-notdef', '7.21.8', '31-030', 'The text shows glyph 0 (.notdef) of a CIDFont.', 'letter')
def _(d):
    p, e = d.pages[0], d.el['body3']
    p.add(e, [p.show('', 'R', 11, 60, 200, raw=d.fonts['R'].encode('gate') + b'\0\0')])


@F('font-notdef-invisible', '7.21.8', '31-030', 'Glyph 0 is shown in rendering mode 3; 7.21.8 applies regardless of the mode.')
def _(d):
    p, e = d.pages[1], d.el['A3-1']
    p.add(e, [p.show('', 'A3', 11, 60, 200, mode=3, raw=b'\0\0')])
