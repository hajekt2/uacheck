"""Good base documents. Each function returns a new Doc; cases change that Doc before it is written.

el[...] and an[...] name the elements and annotations that cases refer to.
"""
from model import MC, Annot, Doc, Font, Form, Page
from pdfwrite import Name as N, Obj, Stream

LOREM = ('The harbour office publishes water levels every morning. Skippers read them before leaving the quay, and '
         'the lock keeper adds a short note when the gates stay closed.')


def image(seed, w=24, h=16):
    px = bytes((x * seed + y * 7 * c) % 256 for y in range(h) for x in range(w) for c in (1, 2, 3))
    return Obj(Stream(px, {'Type': N('XObject'), 'Subtype': N('Image'), 'Width': w, 'Height': h,
                           'ColorSpace': N('DeviceRGB'), 'BitsPerComponent': 8}))


def furniture(d, f, name):
    for i, p in enumerate(d.pages):
        p.artifact([p.show(name, f, 8, 60, p.h - 30)], Type=N('Pagination'), Subtype=N('Header'))
        p.artifact([p.show('Page %d' % (i + 1), f, 8, p.w - 100, 25)], Type=N('Pagination'), Subtype=N('Footer'))


def picture(p, el, name, seed, w=120, h=70, x=60):
    p.y -= h
    p.add(el, [p.use(name, x, p.y, image(seed), w, h)])
    p.y -= 14


def table(d, p, xs, rows, f='F1', fb='F2', size=10):
    """rows: (parent, [(type, text, attributes, key)]). Draws rules as artifacts."""
    for parent, cells in rows:
        tr = d.E('TR', parent)
        for x, (s, text, a, key) in zip(xs, cells):
            td = d.E(s, tr, key, **a)
            if text:
                p.add(td, [p.show(text, fb if d.rolemap.get(s, s) == 'TH' else f, size, x, p.y)])
        p.artifact([b'0.5 w %d %.1f m %d %.1f l S' % (xs[0] - 4, p.y - 5, p.w - 60, p.y - 5)], Type=N('Layout'))
        p.y -= size * 1.9
    p.y -= 6


def scope(s, **more):
    return {'A': {'O': N('Table'), 'Scope': N(s), **more}}


def bullets(d, p, l, items, f='F1', x=60, label='•'):
    out = []
    for i, t in enumerate(items):
        li = d.E('LI', l)
        lab, body = d.E('Lbl', li), d.E('LBody', li)
        p.runs([(lab, label if label else '%d.' % (i + 1), f)], x=x)
        p.y += 11 * 1.8
        p.text(body, t, f, x=x + 18)
        out.append(li)
    return out


def link(d, p, el, text, uri, contents, key, f='F1', x=60):
    m = p.runs([(el, text, f)], x=x)[0]
    a = Annot(p, 'Link', m.rect, Border=[0, 0, 0], Contents=contents, F=4,
              A={'S': N('URI'), 'URI': uri.encode()})
    el.kids.append(a)
    d.an[key] = a
    return a


def report():
    """Three pages, classic xref, one stream per page, simple TrueType, numbered headings, Scope tables."""
    d = Doc('Harbour water level report')
    d.fonts = {'F1': Font('tt', tu=False), 'F2': Font('tt', bold=True)}
    p1, p2, p3 = Page(d), Page(d), Page(d)
    E, doc = d.E, d.E('Document', key='doc')
    p1.text(E('H1', doc, 'h1'), 'Harbour water level report', 'F2', 20)
    p = E('P', doc, 'intro')
    p1.runs([(p, 'Levels are measured at the outer lock', 'F1'), (E('Reference', p, 'ref'), ' 1', 'F1'),
             (p, ' every hour.', 'F1')])
    p1.text(E('P', doc, 'p1'), LOREM)
    s = E('Sect', doc, 'sect1')
    p1.text(E('H2', s, 'h2a'), 'Stations', 'F2', 15)
    p1.text(E('P', s, 'p2'), LOREM)
    picture(p1, E('Figure', s, 'fig1', Alt='Map of the harbour with three stations'), 'Im1', 5)
    p1.text(E('P', s, 'p3'), 'The photograph below shows the outer lock.')
    picture(p1, E('Figure', s, 'fig2', Alt='The outer lock seen from the pier'), 'Im2', 11)
    p1.text(E('H3', s, 'h3a'), 'Equipment', 'F2', 12)
    bullets(d, p1, E('L', s, 'list1'), ['Float gauge', 'Radar sensor', 'Backup logger'])
    p1.text(E('Note', doc, 'note1', ID='note-1'), '1 The reference point is the old quay wall.', size=8)
    p2.text(E('H2', doc, 'h2b'), 'Measurements', 'F2', 15)
    p2.text(E('P', doc, 'p4'), LOREM)
    t = E('Table', doc, 'table1')
    p2.text(E('Caption', t, 'cap1'), 'Average level by station')
    th, tb, tf = E('THead', t, 'thead1'), E('TBody', t, 'tbody1'), E('TFoot', t, 'tfoot1')
    c, r = scope('Column'), scope('Row')
    table(d, p2, (64, 200, 320), [
        (th, [('TH', 'Station', c, 'th1'), ('TH', 'Morning', c, 'th2'), ('TH', 'Evening', c, 'th3')]),
        (tb, [('TH', 'Outer lock', r, 'th4'), ('TD', '1.20 m', {}, 'td1'), ('TD', '1.35 m', {}, 'td2')]),
        (tb, [('TH', 'Fish quay', r, 'th5'), ('TD', '1.10 m', {}, 'td3'), ('TD', '1.28 m', {}, 'td4')]),
        (tf, [('TH', 'Mean', r, 'th6'), ('TD', '1.15 m', {}, 'td5'), ('TD', '1.32 m', {}, 'td6')])])
    p2.text(E('P', doc, 'p5'), 'A smaller table lists the sensors.')
    t2 = E('Table', doc, 'table2')
    table(d, p2, (64, 260), [
        (t2, [('TH', 'Sensor', c, 'th7'), ('TH', 'Installed', c, 'th8')]),
        (t2, [('TD', 'Radar', {}, 'td7'), ('TD', '2021', {}, 'td8')]),
        (t2, [('TD', 'Float', {}, 'td9'), ('TD', '1998', {}, 'td10')])])
    p2.text(E('Note', doc, 'note2', ID='note-2'), 'Values are rounded to the nearest centimetre.', size=8)
    p3.text(E('H2', doc, 'h2c'), 'Contacts', 'F2', 15)
    p3.text(E('H3', doc, 'h3b'), 'Office', 'F2', 12)
    p3.text(E('P', doc, 'p6'), LOREM)
    q = E('P', doc, 'p7')
    link(d, p3, E('Link', q, 'link1'), 'Open the daily table', 'https://example.org/levels', 'Daily table of levels',
         'link1')
    link(d, p3, E('Link', q, 'link2'), 'Write to the office', 'mailto:office@example.org', 'E-mail the office', 'link2')
    p3.text(E('H3', doc, 'h3c'), 'Emergency', 'F2', 12)
    p3.text(E('P', doc, 'p8'), 'Call the lock keeper on channel 12.')
    picture(p3, E('Figure', doc, 'fig3', Alt='Signal lamp with a red and a green light'), 'Im3', 3)
    furniture(d, 'F1', 'Harbour office')
    d.outline = [('Stations', p1), ('Measurements', p2), ('Contacts', p3)]
    return d


def letter():
    """Two pages, object streams, split content streams, Type 0 fonts, nested role map, Headers/IDs, tagged form."""
    d = Doc('Invoice 2041', lang='en-GB', pagesize=(612, 792))
    d.out, d.props_in_resources, d.group = {'objstm': True}, True, 1
    d.xmp['attr'], d.mcid_step = True, 1
    d.fonts = {'R': Font('cid2'), 'B': Font('cid2', bold=True)}
    d.rolemap = {'Letter': 'Document', 'Title1': 'Headline', 'Headline': 'H1', 'Title2': 'H2', 'Body': 'Text',
                 'Text': 'P', 'Cost': 'Table', 'CostRow': 'TR', 'CostHead': 'TH', 'CostCell': 'TD', 'Strong': 'Span'}
    p1, p2 = Page(d, 612, 792, streams=3), Page(d, 612, 792, streams=2)
    E, doc = d.E, d.E('Letter', key='doc')
    logo = Form(d, 80, 30)
    logo.items = [b'0.1 0.3 0.6 rg 0 0 80 30 re f', b'1 g 10 10 20 10 re f']
    d.logo = logo
    for p in (p1, p2):
        p.artifact([p.use('Logo', 480, 740, logo)], Type=N('Pagination'), Subtype=N('Header'))
    p1.text(E('Title1', doc, 'h1'), 'Invoice 2041', 'B', 18)
    b = E('Body', doc, 'body1')
    p1.runs([(b, 'Dear customer, the amount is due ', 'R'), (E('Strong', b, 'strong1'), 'within 14 days', 'B'),
             (b, '.', 'R')])
    b = E('Body', doc, 'body2')
    p1.runs([(b, 'Our motto is ', 'R'), (E('Span', b, 'de', Lang='de-DE'), 'immer erreichbar', 'R'),
             (b, ' for all clients.', 'R')])
    p1.text(E('Title2', doc, 'h2a'), 'Costs', 'B', 14)
    t = E('Cost', doc, 'table1')
    rows = [[('CostHead', 'Item', {'ID': 'c1'}, 'th1'), ('CostHead', 'Quantity', {'ID': 'c2'}, 'th2'),
             ('CostHead', 'Price', {'ID': 'c3'}, 'th3')]]
    for i, (a, q, z) in enumerate([('Mooring', '2', '40.00'), ('Water', '15', '7.50'), ('Power', '30', '12.00')]):
        rid = 'r%d' % (i + 1)
        h = lambda *ids: {'A': {'O': N('Table'), 'Headers': [x.encode() for x in ids]}}
        rows.append([('CostHead', a, {'ID': rid, **h('c1')}, 'th%d' % (4 + i)), ('CostCell', q, h(rid, 'c2'), 'q%d' % (i + 1)),
                     ('CostCell', z, h(rid, 'c3'), 'z%d' % (i + 1))])
    table(d, p1, (64, 260, 420), [(t, r) for r in rows], 'R', 'B')
    for tr in t.kids:
        tr.s = 'CostRow'
    p1.text(E('Body', doc, 'body3'), LOREM, 'R')
    p2.text(E('Title2', doc, 'h2b'), 'Payment', 'B', 14)
    p2.text(E('Body', doc, 'body4'), LOREM, 'R')
    slip = Form(d, 480, 80, on=p2)  # content tagged inside a form XObject
    slip.y = 60
    slip.text(E('Body', doc, 'slip1'), 'Account 1503 22 41809', 'R', x=5)
    slip.text(E('Body', doc, 'slip2'), 'Reference 2041', 'R', x=5)
    d.slip = slip
    p2.y -= 80
    p2.items.append(p2.use('Slip', 60, p2.y, slip))
    p2.y -= 20
    l = E('L', doc, 'list1', A={'O': N('List'), 'ListNumbering': N('Decimal')})
    bullets(d, p2, l, ['Open your bank', 'Enter the reference'], 'R', label='')
    link(d, p2, E('Link', E('Body', doc), 'link1'), 'Pay online', 'https://example.org/pay', 'Pay invoice 2041', 'link1',
         'R')
    p2.artifact([p2.show('Harbour office', 'R', 8, 60, 25)], Type=N('Pagination'), Subtype=N('Footer'))
    return d


def widget(d, p, el, y, key, x=180, w=180, h=18, **a):
    ap = Form(d, w, h)
    ap.items = [b'0.6 G 0.5 0.5 %d %d re S' % (w - 1, h - 1)]
    an = Annot(p, 'Widget', [x, y, x + w, y + h], F=4, AP={'N': ap.obj}, **a)
    el.kids.append(an)
    d.an[key] = an
    return an


XFA_CONFIG = ('<config xmlns="http://www.xfa.org/schema/xci/1.0/"><acrobat><acrobat7><dynamicRender>%s</dynamicRender>'
              '</acrobat7></acrobat></config>')


def form():
    """Two pages, Type 1 font, AcroForm with a static XFA packet, comments, attachment, media clip, printer mark."""
    d = Doc('Berth application')
    d.fonts = {'T': Font('t1')}
    p1, p2 = Page(d), Page(d)
    E, doc = d.E, d.E('Document', key='doc')
    p1.text(E('H1', doc, 'h1'), 'Berth application', 'T', 20)
    p1.text(E('P', doc, 'p1'), LOREM, 'T')
    fields = []
    for i, (lab, tu) in enumerate([('Boat name', 'Name of the boat'), ('Length', 'Length in metres'),
                                   ('Arrival', 'Date of arrival')]):
        q = E('P', doc, 'row%d' % (i + 1))
        p1.runs([(q, lab, 'T')])
        an = widget(d, p1, E('Form', doc, 'form%d' % (i + 1)), p1.y + 14, 'w%d' % (i + 1), FT=N('Tx'),
                    T='field%d' % (i + 1), TU=tu, DA=b'/T 10 Tf 0 g')
        fields.append(an.obj)
        p1.y -= 14
    parent = Obj({'FT': N('Btn'), 'T': 'power', 'TU': 'Shore power needed', 'V': N('Off')})  # field with a widget kid
    p1.runs([(E('P', doc), 'Shore power', 'T')])
    w4 = widget(d, p1, E('Form', doc, 'form4'), p1.y + 14, 'w4', w=14, h=14, Parent=parent, AS=N('Off'))
    w4.d['AP'] = {'N': {'Off': w4.d['AP']['N'], 'Yes': w4.d['AP']['N']}}
    parent.value['Kids'] = [w4.obj]
    d.power = parent
    p1.y -= 14
    p1.text(E('P', doc, 'p2'), 'Leave the date empty if you are not sure.', 'T')
    note = Annot(p1, 'Text', [500, 700, 518, 718], F=28, Contents='Dates are confirmed by e-mail', Name=N('Note'))
    E('Annot', doc, 'annot1').kids.append(note)
    d.an['text1'] = note
    mark = Form(d, 20, 20)
    mark.items = [b'/Artifact BMC 0.5 w 0 10 m 20 10 l S EMC']
    d.an['printer'] = Annot(p1, 'PrinterMark', [10, 10, 30, 30], F=4, AP={'N': mark.obj}, MN=N('ColorBar'),
                            Contents='Colour bar')
    p2.text(E('H2', doc, 'h2'), 'Attachments', 'T', 14)
    p2.text(E('P', doc, 'p3'), LOREM, 'T')
    data = Obj(Stream(b'berth;length\n1;12\n', {'Type': N('EmbeddedFile'), 'Subtype': N('text/csv')}))
    fs = Obj({'Type': N('Filespec'), 'F': b'berths.csv', 'UF': 'berths.csv', 'Desc': 'List of berths',
              'EF': {'F': data, 'UF': data}})
    d.fs = fs
    att = Annot(p2, 'FileAttachment', [60, 600, 74, 620], F=4, FS=fs, Contents='List of berths', Name=N('Paperclip'))
    E('Annot', doc, 'annot2').kids.append(att)
    clip = Obj(Stream(b'not a real recording', {'Type': N('EmbeddedFile'), 'Subtype': N('audio/mpeg')}))
    media = Obj({'Type': N('MediaClip'), 'S': N('MCD'), 'N': 'Fog signal', 'CT': b'audio/mpeg',
                 'Alt': [b'en-US', 'Recording of the fog signal'],
                 'D': Obj({'Type': N('Filespec'), 'F': b'fog.mp3', 'UF': 'fog.mp3', 'EF': {'F': clip, 'UF': clip}})})
    rend = Obj({'Type': N('Rendition'), 'S': N('MR'), 'N': 'Fog signal', 'C': media})
    scr = Annot(p2, 'Screen', [60, 480, 200, 540], F=4, Contents='Play the fog signal, two long tones', T='fog')
    scr.d['P'] = p2.obj
    scr.d['A'] = {'S': N('Rendition'), 'OP': 0, 'R': rend, 'AN': scr.obj}
    E('Annot', doc, 'annot3').kids.append(scr)
    d.media = media
    p2.y = 450
    q = E('P', doc, 'p4')
    p2.runs([(q, 'Note to staff', 'T')])
    sq = Annot(p2, 'Highlight', [58, 446, 140, 466], F=4, Contents='Check the length twice', C=[1, 1, 0],
               QuadPoints=[58, 466, 140, 466, 58, 446, 140, 446])
    E('Annot', q, 'annot4').kids.append(sq)
    d.an.update(attach=att, screen=scr, mark=sq)
    p2.text(E('P', doc, 'p5'), 'Send the form before the first of May.', 'T')
    xfa = [b'preamble', Obj(Stream(b'<xdp:xdp xmlns:xdp="http://ns.adobe.com/xdp/">')),
           b'config', Obj(Stream((XFA_CONFIG % 'forbidden').encode())),
           b'template', Obj(Stream(b'<template xmlns="http://www.xfa.org/schema/xfa-template/2.8/"><subform name="f"/>'
                                   b'</template>')), b'postamble', Obj(Stream(b'</xdp:xdp>'))]
    d.xfa = xfa
    d.cat['AcroForm'] = Obj({'Fields': fields + [parent], 'DR': {'Font': {'T': d.fonts['T'].obj}},
                             'DA': b'/T 10 Tf 0 g', 'XFA': xfa})
    furniture(d, 'T', 'Harbour office')
    return d


def manual():
    """Four pages, bare CFF font, unnumbered headings in nested sections, table of contents, formula, split trees."""
    d = Doc('Lock operating manual')
    d.fonts, d.tree_split, d.single_kid = {'S': Font('t1c')}, 3, False
    pages = [Page(d) for _ in range(4)]
    E, doc = d.E, d.E('Document', key='doc', T='Manual')
    p = pages[0]
    p.text(E('H', doc, 'h'), 'Lock operating manual', 'S', 22)
    toc = E('TOC', doc, 'toc')
    p.text(E('Caption', toc, 'toccap'), 'Contents', 'S', 13)
    for i, t in enumerate(['Opening', 'Closing', 'Faults']):
        ti = E('TOCI', toc, 'toci%d' % (i + 1))
        p.runs([(E('Reference', ti), '%s  %d' % (t, i + 2), 'S')])
    p.text(E('P', doc, 'p1'), LOREM, 'S')
    for i, t in enumerate(['Opening', 'Closing', 'Faults']):
        p = pages[i + 1]
        s = E('Sect', doc, 'sect%d' % (i + 1), T=t)
        p.text(E('H', s, 'hs%d' % (i + 1)), t, 'S', 16)
        p.text(E('P', s, 'ps%d' % (i + 1)), LOREM, 'S')
        ss = E('Sect', s, 'sub%d' % (i + 1))
        p.text(E('H', ss, 'hss%d' % (i + 1)), 'Before you start', 'S', 13)
        p.text(E('P', ss, 'pss%d' % (i + 1)), LOREM, 'S')
    s, p = d.el['sect2'], pages[2]
    p.text(E('Formula', s, 'formula1', Alt='Q equals A times v'), 'Q = A * v', 'S')
    p.text(E('P', s, 'pq'), 'Q is the flow, A the gate area and v the speed.', 'S')
    p.text(E('Formula', s, 'formula2', Alt='A equals b times h'), 'A = b * h', 'S')
    l = E('L', s, 'list1')
    p.text(E('Caption', l, 'lcap'), 'Order of the gates', 'S')
    items = bullets(d, p, l, ['Upper gate', 'Lower gate', 'Side gate'], 'S')
    d.el['li2'] = items[1]
    inner = E('L', items[1].kids[1], 'list2')
    d.el['li2a'] = bullets(d, p, inner, ['Left leaf', 'Right leaf'], 'S', x=80, label='-')[0]
    s, p = d.el['sect3'], pages[3]
    p.text(E('P', E('BlockQuote', s, 'quote'), 'pquote'), 'Never leave the lock with open gates.', 'S', x=80)
    p.text(E('Code', E('P', s), 'code'), 'RESET 14', 'S')
    q = E('P', s, 'pabbr')
    p.runs([(q, 'Ask the ', 'S'), (E('Span', q, 'abbr', E='Port Traffic Centre'), 'PTC', 'S'), (q, ' for help.', 'S')])
    t = E('Table', s, 'table1')
    c = scope('Column')
    table(d, p, (64, 260), [(t, [('TH', 'Code', c, 'th1'), ('TH', 'Meaning', c, 'th2')]),
                               (t, [('TD', '14', {}, 'td1'), ('TD', 'Gate blocked', {}, 'td2')]),
                               (t, [('TD', '15', {}, 'td3'), ('TD', 'No power', {}, 'td4')])], 'S', 'S')
    p.text(E('Note', s, 'note1', ID='n1'), 'Codes are shown on the panel.', 'S', 8)
    p.text(E('Note', s, 'note2', ID='n2'), 'Code 15 clears itself.', 'S', 8)
    furniture(d, 'S', 'Lock manual')
    d.outline = [(t, pages[i + 1]) for i, t in enumerate(['Opening', 'Closing', 'Faults'])]
    return d


def mixed():
    """Two pages, CFF CIDFont, embedded CMap, Type 3; deep headings, ruby, optional content, attached file."""
    d = Doc('Museum guide')
    d.fonts = {'C': Font('cid0'), 'M': Font('cid2cmap'), 'X': Font('t3')}
    d.out = {'objstm': True, 'version': '1.6'}
    d.rolemap = {'H7': 'P', 'Aside': 'Note'}
    p1, p2 = Page(d, streams=2), Page(d)
    E, doc = d.E, d.E('Document', key='doc')
    for i, t in enumerate(['Museum guide', 'Ground floor', 'Room 1', 'West wall', 'Upper row', 'First case', 'Shelf 2']):
        p1.text(E('H%d' % (i + 1), doc, 'h%d' % (i + 1)), t, 'C', 20 - 2 * i)
    p1.text(E('P', doc, 'p1'), LOREM, 'M')
    q = E('P', doc, 'pruby')
    ruby = E('Ruby', q, 'ruby')
    p1.runs([(q, 'The label reads ', 'C'), (E('RB', ruby, 'rb'), 'umi', 'C'), (E('RP', ruby, 'rp1'), ' (', 'C'),
             (E('RT', ruby, 'rt'), 'sea', 'C'), (E('RP', ruby, 'rp2'), ')', 'C'), (q, '.', 'C')])
    war = E('Warichu', q, 'warichu')
    p1.runs([(E('WP', war, 'wp1'), '(', 'M'), (E('WT', war, 'wt'), 'two lines of small text', 'M'),
             (E('WP', war, 'wp2'), ')', 'M')])
    p1.text(E('P', doc, 'pstamp'), 'STAMP', 'X')
    ocg = [Obj({'Type': N('OCG'), 'Name': n}) for n in ('Winter hours', 'Summer hours')]
    p2.text(E('H2', doc, 'h2b'), 'Opening hours', 'C', 15)
    for g, t, k in zip(ocg, ('Winter: 10 to 16', 'Summer: 9 to 18'), ('pw', 'ps')):
        p2.text(E('P', doc, k), t, 'M')
        m = p2.items.pop()
        p2.items.append(MC('OC', [m], props={'OCG': g}))
    d.oc_d = {'Name': 'Default view', 'ON': [ocg[0]], 'OFF': [ocg[1]], 'Order': list(ocg)}
    d.oc_c = {'Name': 'Summer view', 'BaseState': N('OFF'), 'ON': [ocg[1]]}
    d.oc_c2 = {'Name': 'All', 'ON': list(ocg)}
    d.cat['OCProperties'] = {'OCGs': list(ocg), 'D': d.oc_d, 'Configs': [d.oc_c, d.oc_c2]}
    data = Obj(Stream(b'case;item\n1;anchor\n', {'Type': N('EmbeddedFile'), 'Subtype': N('text/csv')}))
    d.files = [Obj({'Type': N('Filespec'), 'F': n.encode(), 'UF': n, 'Desc': 'List of objects', 'EF': {'F': data}})
               for n in ('objects.csv', 'loans.csv')]
    d.cat['Names'] = {'EmbeddedFiles': {'Names': [b'loans.csv', d.files[1], b'objects.csv', d.files[0]]}}
    p2.text(E('P', doc, 'p2'), LOREM, 'C')
    p2.text(E('Aside', doc, 'aside1', ID='a1'), 'Tickets are sold at the desk.', 'M')
    picture(p2, E('Figure', doc, 'fig1', Alt='Anchor from a fishing boat'), 'Im1', 9)
    picture(p2, E('Figure', doc, 'fig2', ActualText='1874'), 'Im2', 4, 60, 30)
    p2.text(E('P', doc, 'p3'), 'The shop closes 15 minutes earlier.', 'C')
    p2.gs['G1'] = {'Type': N('ExtGState'), 'ca': 0.5}
    p2.artifact([b'q /G1 gs 0.8 g 60 90 475 4 re f Q'], Type=N('Layout'))
    furniture(d, 'C', 'Museum')
    return d


FONTLINES = [('A1', 'tt', 'Simple TrueType font with WinAnsi codes'), ('A2', 'ttsym', 'Symbolic TrueType with its own codes'),
             ('A3', 'cid2', 'Type 0 font with TrueType outlines'), ('A4', 'cid2cmap', 'Type 0 font with its own CMap'),
             ('A5', 'cid0', 'Type 0 font with CFF outlines'), ('A6', 't1', 'Type 1 font program'),
             ('A7', 't1c', 'Type 1 font in CFF form'), ('A8', 't3', 'DRAWN')]


def fonts():
    """Two pages with one paragraph per font kind."""
    d = Doc('Type specimen')
    d.fonts = {k: Font(kind) for k, kind, _ in FONTLINES}
    d.fonts['A9'] = Font('tt', bold=True)
    p1, p2 = Page(d), Page(d)
    E, doc = d.E, d.E('Document', key='doc')
    p1.text(E('H1', doc, 'h1'), 'Type specimen', 'A9', 20)
    for i, (k, _, t) in enumerate(FONTLINES):
        p = p1 if i % 2 else p2
        for j in (1, 2):
            p.text(E('P', doc, '%s-%d' % (k, j)), t if j == 1 else t.upper(), k)
    d.root.kids[0].kids.sort(key=lambda e: 0 if e.s == 'H1' or e.kids[0] in p1.items else 1)
    return d


def secure():
    """The letter, encrypted; assistive technology may extract text, copying is not allowed."""
    d = letter()
    d.out = {'permissions': -1340 & ~0x10 | 0x200}
    return d


def nolang():
    """Two pages without a catalog Lang: every element that needs a language declares it."""
    d = Doc('Trilingual notice', lang=None)
    d.xmp['lang'] = 'en'
    d.fonts = {'F': Font('tt')}
    p1, p2 = Page(d), Page(d)
    E, doc = d.E, d.E('Document', key='doc')
    p1.text(E('H1', doc, 'h1', Lang='en'), 'Notice', 'F', 20)
    p1.text(E('P', doc, 'p1', Lang='en'), LOREM, 'F')
    p1.text(E('P', doc, 'p2', Lang='de'), 'Der Hafen bleibt am Montag geschlossen.', 'F')
    picture(p1, E('Figure', doc, 'fig1', Alt='Closed harbour gate', Lang='en'), 'Im1', 5)
    p2.text(E('H2', doc, 'h2', Lang='fr'), 'Avis', 'F', 15)
    p2.text(E('P', doc, 'p3', Lang='fr'), 'Le port est ferme lundi.', 'F')
    q = E('P', doc, 'p4', Lang='nb')
    p2.runs([(q, 'Havnen er stengt i ', 'F'), (E('Span', q, 'abbr', E='uke'), 'u.', 'F'), (q, ' 12.', 'F')])
    p2.text(E('P', doc, 'p5', Lang='en'), 'The office reopens on Tuesday.', 'F')
    return d


BASES = {f.__name__: f for f in (report, letter, form, manual, mixed, fonts, secure, nolang)}
