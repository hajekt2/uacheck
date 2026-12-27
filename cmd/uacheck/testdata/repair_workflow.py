"""Write the documents of the repair workflow test to the directory given as the argument.

For two different and two equal charts: broken.pdf has four defects, described.pdf has the first chart described,
repaired.pdf has all four repaired, and correct.pdf never had one. All have a paragraph that looks like a heading.
"""
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[3] / 'scripts' / 'conformance' / 'defectset'))

from bases import report  # noqa: E402


def source(equal):
    d = report()
    charts = d.pages[0].xobj
    if equal:
        charts['Im2'] = charts['Im1']
    p3 = d.pages[2]
    p3.text(d.E('P', d.el['doc']), 'Opening hours', 'F2', 15)
    p3.text(d.E('P', d.el['doc']), 'The office is open on weekdays.')
    return d


def break_it(d):
    for key in ('fig1', 'fig2'):
        del d.el[key].a['Alt']
    d.el['th2'].a.clear()
    d.el['h3b'].s = 'H4'


def describe_first(d):
    d.el['fig1'].a['Alt'] = 'Bar chart: the level rises from morning to evening.'


def repair_rest(d):
    d.el['fig2'].a['Alt'] = 'Bar chart: the level at each station.'
    d.el['th2'].a['A'] = d.el['th1'].a['A']
    d.el['h3b'].s = 'H3'


STAGES = {'broken': (break_it,), 'described': (break_it, describe_first),
          'repaired': (break_it, describe_first, repair_rest), 'correct': ()}

for kind, equal in (('different', False), ('equal', True)):
    out = pathlib.Path(sys.argv[1]) / kind
    out.mkdir(parents=True)
    for stage, changes in STAGES.items():
        doc = source(equal)
        for change in changes:
            change(doc)
        (out / (stage + '.pdf')).write_bytes(doc.pdf())
