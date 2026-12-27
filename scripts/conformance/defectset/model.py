"""A small tagged-PDF document model. Bases build a Doc, cases change it, Doc.build() turns it into PDF objects.

Content is a list of raw operators (bytes) and MC (marked-content sequences). An MC with an element gets an MCID, and
the structure tree and parent tree are generated from it, so a case changes one fact and the rest stays consistent.
"""
import drawnfonts
from pdfwrite import Name, Obj, Stream, dump, serialise

N = Name
DEL = object()  # as an override value: remove the key


def override(d, over):
    for k, v in over.items():
        if v is DEL:
            d.pop(k, None)
        else:
            d[k] = v
    return d


# ---------------------------------------------------------------- fonts

def tounicode(mapping, nbytes, cmapname='Adobe-Identity-UCS'):
    """mapping: {code: str or raw UTF-16BE bytes}."""
    f = '%%0%dX' % (2 * nbytes)
    hexu = lambda u: (u if isinstance(u, bytes) else u.encode('utf-16-be')).hex().upper()
    rows = ['<%s> <%s>' % (f % c, hexu(u)) for c, u in sorted(mapping.items())]
    body = ''.join('%d beginbfchar\n%s\nendbfchar\n' % (len(rows[i:i + 100]), '\n'.join(rows[i:i + 100]))
                   for i in range(0, len(rows), 100))
    return ('/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo <</Registry (Adobe) '
            '/Ordering (UCS) /Supplement 0>> def\n/CMapName /%s def\n/CMapType 2 def\n1 begincodespacerange\n<%s> <%s>\n'
            'endcodespacerange\n%sendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n'
            % (cmapname, '00' * nbytes, 'FF' * nbytes, body)).encode()


class Font:
    """kinds: tt, ttsym (simple TrueType), cid2, cid2cmap, cid0 (Type 0), t1, t1c (Type 1), t3.

    opt: values read while building. tweak: functions called with the dict of finished parts before they are written.
    """

    def __init__(self, kind, bold=False, **opt):
        self.kind, self.bold, self.opt, self.tweak, self.chars = kind, bold, dict(opt), [], []
        self.ps = {'t1c': 'DrawnCFF', 'cid0': 'DrawnCFF', 't1': 'DrawnType1'}.get(kind, 'DrawnTrueType')
        if bold:
            self.ps += '-Bold'
        self.obj, self.tag = Obj(), 'DRAWNA'

    def _slot(self, ch):
        if ch not in self.chars:
            self.chars.append(ch)
        return self.chars.index(ch)

    def encode(self, s):
        k, out = self.kind, b''
        for ch in s:
            i = self._slot(ch)
            if k in ('tt', 't1', 't1c', 't3'):
                out += ch.encode('cp1252')
            elif k == 'ttsym':
                out += bytes([40 + i])
            elif k == 'cid2cmap':
                out += (0x2100 + i).to_bytes(2, 'big')
            else:
                out += (i + 1).to_bytes(2, 'big')
        return out

    def adv(self, ch):
        if self.kind == 't3':
            return 600
        return drawnfonts.width(ch, self.kind in ('tt', 'ttsym', 'cid2', 'cid2cmap'), self.bold)

    def width(self, s, size):
        return sum(self.adv(c) for c in s) * size / 1000

    def build(self):
        k, o = self.kind, self.opt
        omit = o.get('omit', '')
        chars = [c for c in self.chars if c not in omit]
        name = self.tag + '+' + self.ps
        first = {'ttsym': lambda c: 40 + self.chars.index(c)}.get(k, lambda c: c.encode('cp1252')[0])
        P = {'desc': {'Type': N('FontDescriptor'), 'FontName': N(name), 'Flags': 4 if k in ('ttsym', 'cid2', 'cid2cmap',
             'cid0') else 32, 'FontBBox': drawnfonts.BBOX, 'ItalicAngle': 0, 'Ascent': drawnfonts.ASCENT,
             'Descent': drawnfonts.DESCENT, 'CapHeight': drawnfonts.CAP_HEIGHT, 'StemV': 90 if self.bold else 50}}
        if k in ('tt', 'ttsym', 't1', 't1c', 't3'):
            codes = {first(c): c for c in self.chars}
            lo, hi = min(codes), max(codes)
            P['font'] = {'Type': N('Font'), 'Subtype': N({'tt': 'TrueType', 'ttsym': 'TrueType', 't3': 'Type3'}
                                                          .get(k, 'Type1')), 'BaseFont': N(name), 'FirstChar': lo,
                         'LastChar': hi, 'Widths': [round(self.adv(codes[c]), 3) if c in codes else 0
                                                    for c in range(lo, hi + 1)]}
            if k not in ('ttsym', 't3'):
                P['font']['Encoding'] = N('WinAnsiEncoding')
            tu, nb = dict(codes), 1
        if k in ('tt', 'ttsym'):
            uni = {ord(c): i + 1 for i, c in enumerate(chars)}
            code = {first(c): i + 1 for i, c in enumerate(chars)}
            maps = {'31': (3, 1, uni), '30': (3, 0, {0xF000 + c: g for c, g in code.items()}), '10': (1, 0, code)}
            maps['03'] = (0, 3, uni)
            tables = [maps[m] for m in o.get('cmaps', ['30'] if k == 'ttsym' else ['10', '31'])]
            P['prog'] = Stream(drawnfonts.truetype(chars, tables, self.bold))
            P['prog'].d['Length1'] = len(P['prog'].data)
            P['desc']['FontFile2'] = Obj(P['prog'])
        elif k == 't1':
            data, l1, l2, l3 = drawnfonts.type1(chars, name, o.get('rename'))
            P['prog'] = Stream(data, {'Length1': l1, 'Length2': l2, 'Length3': l3})
            P['desc']['FontFile'] = Obj(P['prog'])
            P['glyphs'] = sorted(drawnfonts.glyph_name(c) for c in chars)
        elif k == 't1c':
            P['prog'] = Stream(drawnfonts.cff(chars, name), {'Subtype': N('Type1C')})
            P['desc']['FontFile3'] = Obj(P['prog'])
        elif k == 't3':
            box = lambda i: Stream(b'600 0 50 0 550 700 d1\n50 %d 500 %d re f' % (i * 20 % 300, 300 + i * 30 % 400))
            f = P['font']
            del f['BaseFont'], P['desc']
            f.update({'FontBBox': [0, 0, 600, 700], 'FontMatrix': [0.001, 0, 0, 0.001, 0, 0], 'Resources': {},
                      'CharProcs': {drawnfonts.glyph_name(c): Obj(box(i)) for i, c in enumerate(self.chars)},
                      'Encoding': {'Type': N('Encoding'), 'Differences': [x for c in sorted(codes) for x in
                                                                          (c, N(drawnfonts.glyph_name(codes[c])))]}})
        else:  # Type 0
            kids = {c: i + 1 for i, c in enumerate(self.chars)}  # char -> glyph index
            shift = 500 if k == 'cid2cmap' else 0
            w = [x for c, g in kids.items() for x in (g + shift, [round(self.adv(c), 3)])]
            P['cid'] = {'Type': N('Font'), 'Subtype': N('CIDFontType0' if k == 'cid0' else 'CIDFontType2'),
                        'BaseFont': N(name), 'CIDSystemInfo': {'Registry': b'Adobe', 'Ordering': b'Identity',
                                                              'Supplement': 0}, 'DW': 1000, 'W': w}
            P['font'] = {'Type': N('Font'), 'Subtype': N('Type0'), 'BaseFont': N(name), 'Encoding': N('Identity-H'),
                         'DescendantFonts': [Obj(P['cid'])]}
            tu, nb = {g: c for c, g in kids.items()}, 2
            if k == 'cid0':
                P['prog'] = Stream(drawnfonts.cff(chars, name), {'Subtype': N('CIDFontType0C')})
                P['desc']['FontFile3'] = Obj(P['prog'])
            else:
                uni = {ord(c): i + 1 for i, c in enumerate(chars)}
                P['prog'] = Stream(drawnfonts.truetype(chars, [(3, 1, uni)], self.bold))
                P['prog'].d['Length1'] = len(P['prog'].data)
                P['desc']['FontFile2'] = Obj(P['prog'])
                P['cid']['CIDToGIDMap'] = N('Identity')
            if k == 'cid2cmap':
                P['cid']['CIDToGIDMap'] = Obj(Stream(bytes(2 * shift) + b''.join(
                    g.to_bytes(2, 'big') for g in range(len(kids) + 1))))
                ros = o.get('ros', ('Example', 'Latin', 0))
                P['cid']['CIDSystemInfo'] = dict(zip(('Registry', 'Ordering', 'Supplement'),
                                                     (ros[0].encode(), ros[1].encode(), ros[2])))
                P['font']['Encoding'] = Obj(self._cmap(len(kids), shift + 1))
                P['font']['BaseFont'] = N(name + '-Example-Latin-H')
                tu = {0x2100 + i: c for i, c in enumerate(self.chars)}
        if o.get('tu', True) and tu:
            P['tu'] = tu
        for t in self.tweak:
            t(P)
        if P.get('tu'):
            P['font']['ToUnicode'] = Obj(Stream(tounicode(P['tu'], nb)))
        if 'desc' in P:
            P['cid' if 'cid' in P else 'font']['FontDescriptor'] = Obj(P['desc'])
        self.obj.value = P['font']
        return self.obj

    def _cmap(self, n, cid0):
        """Embedded CMap: 0x2100+i -> cid0+i. opt cmap_* change the CMap and leave the CIDFont alone."""
        o = self.opt
        r, s, sup = o.get('cmap_ros', ('Example', 'Latin', 0))
        use, wd, ws = o.get('cmap_use'), o.get('cmap_wmode_dict', 0), o.get('cmap_wmode_stream', 0)
        text = ('/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n%s/CIDSystemInfo 3 dict dup begin\n'
                '/Registry (%s) def\n/Ordering (%s) def\n/Supplement %d def\nend def\n/CMapName /Example-Latin-H def\n'
                '/CMapType 1 def\n/WMode %d def\n1 begincodespacerange\n<2100> <21FF>\nendcodespacerange\n'
                '1 begincidrange\n<2100> <%04X> %d\nendcidrange\nendcmap\nCMapName currentdict /CMap defineresource pop\n'
                'end\nend\n' % ('/%s usecmap\n' % use if use else '', r, s, sup, ws, 0x2100 + n - 1, cid0))
        d = {'Type': N('CMap'), 'CMapName': N('Example-Latin-H'), 'WMode': wd,
             'CIDSystemInfo': {'Registry': r.encode(), 'Ordering': s.encode(), 'Supplement': sup}}
        if use:
            d['UseCMap'] = N(use)
        return Stream(text.encode(), d)


# ---------------------------------------------------------------- content and structure

class MC:
    """A marked-content sequence. el: owning structure element (gets an MCID). orphan: MCID without a parent entry."""

    def __init__(self, tag, body, el=None, props=None, orphan=False):
        self.tag, self.body, self.el, self.props, self.orphan = tag, list(body), el, dict(props or {}), orphan
        self.box = self.mcid = None


class Annot:
    def __init__(self, page, subtype, rect, **d):
        self.page, self.obj = page, Obj({'Type': N('Annot'), 'Subtype': N(subtype), 'Rect': rect, **d})
        self.d = self.obj.value
        page.annots.append(self)


class El:
    def __init__(self, s, parent=None, at=None, **a):
        self.s, self.kids, self.a, self.parent, self.over, self.obj = s, [], a, parent, {}, Obj()
        if parent is not None:
            parent.kids.insert(len(parent.kids) if at is None else at, self)

    def walk(self):
        yield self
        for k in self.kids:
            if isinstance(k, El):
                yield from k.walk()

    def move(self, parent, at=None):
        self.parent.kids.remove(self)
        self.parent = parent
        parent.kids.insert(len(parent.kids) if at is None else at, self)


class Box:
    """Something with a content stream: a page or a form XObject."""

    def __init__(self, doc, w, h):
        self.doc, self.w, self.h = doc, w, h
        self.items, self.fonts, self.xobj, self.props, self.gs = [], {}, {}, {}, {}
        self.obj, self.y, self.over, self.mcid0 = Obj(), h - 60, {}, 0

    def font(self, f):
        self.fonts[f] = self.doc.fonts[f]
        return self.doc.fonts[f]

    def show(self, s, f, size, x, y, mode=0, raw=None):
        code = raw if raw is not None else self.font(f).encode(s)
        self.font(f)
        return b'BT %s/%s %g Tf 1 0 0 1 %.2f %.2f Tm <%s> Tj ET' % (
            b'%d Tr ' % mode if mode else b'', f.encode(), size, x, y, code.hex().encode())

    def add(self, el, body, tag=None, **props):
        """Append marked content that belongs to structure element el."""
        m = MC(tag or el.s, body, el, props)
        self.items.append(m)
        el.kids.append(m)
        return m

    def artifact(self, body, **props):
        m = MC('Artifact', body, props=props)
        self.items.append(m)
        return m

    def text(self, el, s, f='F1', size=11, x=60, width=None, lead=None, mode=0, tag=None, **props):
        """Wrapped paragraph as one marked-content sequence; moves the cursor down."""
        fo, width, line, body = self.font(f), width or self.w - x - 60, '', []
        for word in s.split(' ') + [None]:
            if word is None or fo.width(line + ' ' + word, size) > width:
                body.append(self.show(line, f, size, x, self.y, mode))
                self.y -= lead or size * 1.35
                line = word or ''
            else:
                line = (line + ' ' + word) if line else word
        self.y -= size * 0.5
        return self.add(el, body, tag, **props)

    def runs(self, parts, size=11, x=60):
        """One line made of (element, text, font[, props]) runs."""
        out = []
        for el, s, f, *p in parts:
            out.append(self.add(el, [self.show(s, f, size, x, self.y)], **(p[0] if p else {})))
            out[-1].rect = [round(x, 2), round(self.y - 3, 2), round(x + self.font(f).width(s, size), 2),
                            round(self.y + size, 2)]
            x += self.font(f).width(s, size)
        self.y -= size * 1.8
        return out

    def use(self, name, x, y, obj, sx=1, sy=1):
        self.xobj[name] = obj
        return b'q %g 0 0 %g %g %g cm /%s Do Q' % (sx, sy, x, y, name.encode())

    def number(self):
        n = self.mcid0

        def go(items):
            nonlocal n
            for i in items:
                if isinstance(i, MC):
                    if i.el is not None or i.orphan:
                        i.box, i.mcid = self, n
                        n += self.doc.mcid_step
                    go(i.body)
        go(self.items)

    def marked(self):
        def go(items):
            for i in items:
                if isinstance(i, MC):
                    yield i
                    yield from go(i.body)
        return go(self.items)

    def content(self):
        out = []

        def go(items):
            for i in items:
                if isinstance(i, bytes):
                    out.append(i)
                    continue
                p = dict(i.props)
                if i.mcid is not None:
                    p['MCID'] = i.mcid
                tag = b'/' + i.tag.encode()
                if not p:
                    out.append(tag + b' BMC')
                elif self.doc.props_in_resources or any(isinstance(v, Obj) for v in p.values()):
                    key = 'MC%d' % len(self.props)
                    self.props[key] = p.get('OCG') or Obj(p)
                    out.append(tag + b' /' + key.encode() + b' BDC')
                else:
                    out.append(tag + b' ' + dump(p, {}) + b' BDC')
                go(i.body)
                out.append(b'EMC')
        go(self.items)
        return out

    def resources(self):
        r = {}
        if self.fonts:
            r['Font'] = {k: f.obj if isinstance(f, Font) else f for k, f in self.fonts.items()}
        if self.xobj:
            r['XObject'] = {k: x.obj if isinstance(x, Box) else x for k, x in self.xobj.items()}
        if self.props:
            r['Properties'] = self.props
        if self.gs:
            r['ExtGState'] = self.gs
        return r


class Page(Box):
    def __init__(self, doc, w=595, h=842, streams=1):
        super().__init__(doc, w, h)
        self.annots, self.streams = [], streams
        doc.pages.append(self)

    def finish(self, parent):
        ops, n = self.content(), self.streams
        cut = [ops[len(ops) * i // n:len(ops) * (i + 1) // n] for i in range(n)]
        st = [Obj(Stream(b'\n'.join(c))) for c in cut]
        d = {'Type': N('Page'), 'Parent': parent, 'Resources': self.resources(), 'Contents': st[0] if n == 1 else st}
        if [self.w, self.h] != self.doc.pagesize:
            d['MediaBox'] = [0, 0, self.w, self.h]
        if self.annots:
            d['Annots'], d['Tabs'] = [a.obj for a in self.annots], N('S')
        self.obj.value = override(d, self.over)


class Form(Box):
    def __init__(self, doc, w, h, on=None):
        super().__init__(doc, w, h)
        self.on = on  # the page that shows it, for marked-content references
        doc.forms.append(self)

    def finish(self):
        self.obj.value = Stream(b'\n'.join(self.content()), override(
            {'Type': N('XObject'), 'Subtype': N('Form'), 'BBox': [0, 0, self.w, self.h],
             'Resources': self.resources()}, self.over))


# ---------------------------------------------------------------- document

STANDARD = {'title': 'Test document', 'lang': 'en-US', 'part': '1', 'prefix': 'pdfuaid', 'attr': False, 'extra': ''}


class Doc:
    def __init__(self, title, lang='en-US', pagesize=(595, 842)):
        self.pagesize, self.pages, self.forms, self.fonts, self.el = list(pagesize), [], [], {}, {}
        self.root, self.rolemap, self.classmap = El('StructTreeRoot'), {}, {}
        self.cat = {'MarkInfo': {'Marked': True}, 'ViewerPreferences': {'DisplayDocTitle': True}}
        if lang:
            self.cat['Lang'] = lang
        self.xmp = {**STANDARD, 'title': title, 'lang': 'x-default'}
        self.metadata, self.struct, self.info = True, True, {'Title': title, 'Producer': 'defect set generator'}
        self.props_in_resources, self.tree_split, self.mcid_step, self.single_kid = False, 0, 1, True
        self.out, self.outline, self.an, self.post, self.group = {}, [], {}, [], 0

    def E(self, s, parent=None, key=None, at=None, **a):
        e = El(s, parent if parent is not None else self.root, at, **a)
        if key:
            self.el[key] = e
        return e

    def xmp_packet(self):
        x, p = self.xmp, self.xmp['prefix']
        ua = '' if x['part'] is None else ('<rdf:Description rdf:about="" xmlns:%s="http://www.aiim.org/pdfua/ns/id/" '
             '%s:part="%s"/>' % (p, p, x['part']) if x['attr'] else '<rdf:Description rdf:about="" xmlns:%s='
             '"http://www.aiim.org/pdfua/ns/id/"><%s:part>%s</%s:part></rdf:Description>' % (p, p, x['part'], p))
        dc = '' if x['title'] is None else ('<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">'
             '<dc:title><rdf:Alt><rdf:li xml:lang="%s">%s</rdf:li></rdf:Alt></dc:title></rdf:Description>'
             % (x['lang'], x['title']))
        return ('<?xpacket begin="﻿" id="W5M0MpCehiHzreSzNTczkc9d"?>\n<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF '
                'xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">%s%s%s</rdf:RDF></x:xmpmeta>\n'
                '<?xpacket end="w"?>' % (dc, ua, x['extra'])).encode()

    def _struct(self):
        root, trees, ids = Obj(), {}, {}
        boxes = self.pages + self.forms
        for b in boxes:
            b.number()
        key = 0
        for b in boxes:
            own = [m for m in b.marked() if m.mcid is not None]
            if own:
                arr = [None] * (max(m.mcid for m in own) + 1)
                for m in own:
                    if not m.orphan:
                        arr[m.mcid] = m.el.obj
                b.over.setdefault('StructParents', key)
                trees[key] = Obj(arr)
                key += 1
        els = [e for e in self.root.walk() if e is not self.root]
        for e in els:
            pg, kids = None, []
            for k in e.kids:
                if isinstance(k, MC):
                    host = k.box if isinstance(k.box, Page) else k.box.on
                    pg = pg or host
            for k in e.kids:
                if isinstance(k, El):
                    kids.append(k.obj)
                elif isinstance(k, Annot):
                    kids.append({'Type': N('OBJR'), 'Obj': k.obj, 'Pg': k.page.obj})
                    k.d['StructParent'] = key
                    trees[key] = e.obj
                    key += 1
                elif isinstance(k, MC) and isinstance(k.box, Page) and k.box is pg:
                    kids.append(k.mcid)
                elif isinstance(k, MC):
                    host = k.box if isinstance(k.box, Page) else k.box.on
                    r = {'Type': N('MCR'), 'Pg': host.obj, 'MCID': k.mcid}
                    if host is not k.box:
                        r['Stm'] = k.box.obj
                    kids.append(r)
                else:
                    kids.append(k)
            d = {'Type': N('StructElem'), 'S': N(e.s), 'P': root if e.parent is self.root else e.parent.obj}
            if pg:
                d['Pg'] = pg.obj
            if kids:
                d['K'] = kids[0] if self.single_kid and len(kids) == 1 else kids
            d.update(e.a)
            if 'ID' in d:
                ids[d['ID']] = e.obj
            e.obj.value = override(d, e.over)
        top = [k.obj for k in self.root.kids]
        r = {'Type': N('StructTreeRoot'), 'K': top[0] if self.single_kid and len(top) == 1 else top}
        keys = sorted(trees)
        if self.tree_split and len(keys) > self.tree_split:
            parts = [keys[i:i + self.tree_split] for i in range(0, len(keys), self.tree_split)]
            r['ParentTree'] = Obj({'Kids': [Obj({'Limits': [p[0], p[-1]], 'Nums': [x for k in p for x in (k, trees[k])]})
                                            for p in parts]})
        else:
            r['ParentTree'] = Obj({'Nums': [x for k in keys for x in (k, trees[k])]})
        r['ParentTreeNextKey'] = key
        if ids:
            r['IDTree'] = Obj({'Names': [x for k in sorted(ids) for x in (k.encode(), ids[k])]})
        if self.rolemap:
            r['RoleMap'] = {k: N(v) for k, v in self.rolemap.items()}
        if self.classmap:
            r['ClassMap'] = self.classmap
        root.value = r
        return root

    def _outline(self):
        root, items = Obj(), [Obj() for _ in self.outline]
        for i, (title, page) in enumerate(self.outline):
            d = {'Title': title, 'Parent': root, 'Dest': [page.obj, N('Fit')]}
            if i:
                d['Prev'] = items[i - 1]
            if i + 1 < len(items):
                d['Next'] = items[i + 1]
            items[i].value = d
        root.value = {'Type': N('Outlines'), 'First': items[0], 'Last': items[-1], 'Count': len(items)}
        return root

    def build(self):
        tree = Obj()
        struct = self._struct()
        group = self.group or len(self.pages)
        nodes = [self.pages[i:i + group] for i in range(0, len(self.pages), group)]
        kids = []
        for part in nodes:
            node = tree if len(nodes) == 1 else Obj()
            for p in part:
                p.finish(node)
            if node is not tree:
                node.value = {'Type': N('Pages'), 'Parent': tree, 'Count': len(part), 'Kids': [p.obj for p in part]}
            kids.append(node)
        tree.value = {'Type': N('Pages'), 'Count': len(self.pages), 'MediaBox': [0, 0, *self.pagesize],
                      'Kids': [p.obj for p in self.pages] if len(nodes) == 1 else kids}
        for f in self.forms:
            f.finish()
        for i, f in enumerate(self.fonts.values()):  # each subset needs its own tag
            f.tag = 'DRAWN' + chr(65 + i)
            if f.chars:
                f.build()
        cat = {'Type': N('Catalog'), 'Pages': tree}
        if self.struct:
            cat['StructTreeRoot'] = struct
        if self.metadata:
            cat['Metadata'] = Obj(Stream(self.xmp_packet(), {'Type': N('Metadata'), 'Subtype': N('XML')}, plain=True))
        if self.outline:
            cat['Outlines'] = self._outline()
        cat = override(cat, self.cat)
        for fn in self.post:
            fn(cat)
        return Obj(cat)

    def pdf(self, **opts):
        return serialise(self.build(), Obj(self.info) if self.info else None, **{**self.out, **opts})
