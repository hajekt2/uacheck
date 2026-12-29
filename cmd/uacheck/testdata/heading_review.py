"""Write the documents of the heading review test to the directory given as the argument.

next-steps.pdf has a large bold paragraph before a list, body.pdf has the same words as body text, untagged.pdf has no
heading element at all, and many.pdf has eight such paragraphs. running-text.pdf has body text that is tagged as a
heading. Nothing else in them is worth a finding.
"""
import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[3] / 'scripts' / 'conformance' / 'defectset'))

from bases import bullets  # noqa: E402
from model import Doc, Font, Page  # noqa: E402

BODY = 'This report shows sales and costs for the first four months of the year.'


def document(looks, titles=('Next steps',), heading='H1', tag='P'):
    d = Doc('Quarterly report')
    d.fonts = {'F1': Font('tt'), 'F2': Font('tt', bold=True)}
    p, doc = Page(d), d.E('Document')
    p.text(d.E(heading, doc), 'Quarterly report', 'F2', 22)
    for title in titles:
        p.text(d.E('P', doc), BODY)
        p.text(d.E(tag, doc, ID='step'), title, *looks)
        bullets(d, p, d.E('L', doc), ['Review the forecast.'], label='-')
    return d.pdf()


LARGE, SMALL = ('F2', 16), ('F1', 11)
out = pathlib.Path(sys.argv[1])
for name, data in {
    'next-steps': document(LARGE),
    'body': document(SMALL),
    'untagged': document(LARGE, heading='P'),
    'running-text': document(SMALL, [BODY + ' ' + BODY], tag='H2'),
    'many': document(LARGE, ['Part ' + c for c in 'ABCDEFGH']),
}.items():
    (out / (name + '.pdf')).write_bytes(data)
