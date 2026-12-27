#!/usr/bin/env python3
"""Write the defect set to OUT/<layout>/<case>.pdf and compare it with cases.json.

usage: generate.py OUT            stop with exit code 1 when a file or an expectation differs from cases.json
       generate.py --update OUT   write cases.json instead; do this after changing a case

Each layout holds the same documents in another file layout, so a checker must give the same result for all of them.
Python standard library only, no network.
"""
import argparse
import hashlib
import json
import pathlib
import sys

import allowed  # noqa: F401  (registers its cases, as do the next two)
import defects_objects  # noqa: F401
import defects_structure  # noqa: F401
from bases import BASES
from registry import CASES

CASES_FILE = pathlib.Path(__file__).with_name('cases.json')
LAYOUTS = {
    'plain': lambda doc: {},  # as the base document asks for
    'renum': lambda doc: {'shuffle': True},  # objects renumbered and reordered
    'objstm': lambda doc: {'objstm': not doc.out.get('objstm', False)},  # object streams the other way round
    'recomp': lambda doc: {'compress': 'hexflate'},  # two stream filters instead of one
}


def cases():
    """The base documents, which must all pass, and the registered cases."""
    bases = [{'id': 'base-' + name, 'expect': 'good', 'base': name, 'topic': 'base', 'clause': '', 'conditions': [],
              'count': 0, 'why': ' '.join(build.__doc__.split()), 'change': lambda doc: None}
             for name, build in BASES.items()]
    return bases + CASES


def generate(out, layouts=tuple(LAYOUTS)):
    """Write the files and return the entries of cases.json."""
    rows = []
    for case in cases():
        row = {k: v for k, v in case.items() if k != 'change'}
        row['sha256'] = {}
        for layout in layouts:
            doc = BASES[case['base']]()
            case['change'](doc)
            data = doc.pdf(**LAYOUTS[layout](doc))
            path = out / layout / (case['id'] + '.pdf')
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            row['sha256'][layout] = hashlib.sha256(data).hexdigest()
        rows.append(row)
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__.split('\n')[0])
    parser.add_argument('--update', action='store_true', help='write cases.json instead of comparing with it')
    parser.add_argument('out', type=pathlib.Path)
    args = parser.parse_args()
    rows = generate(args.out)
    if args.update:
        lines = ',\n'.join(json.dumps(row, ensure_ascii=False) for row in rows)
        CASES_FILE.write_bytes(('[\n' + lines + '\n]\n').encode())
    pinned = {row['id']: row for row in json.loads(CASES_FILE.read_text(encoding='utf-8'))}
    made = {row['id']: row for row in rows}
    different = [cid for cid in {**pinned, **made} if pinned.get(cid) != made.get(cid)]
    if different:
        sys.exit('generate.py: %d case(s) differ from cases.json: %s' % (len(different), ' '.join(different[:5])))
    print('%d documents in %d layouts, as listed in cases.json' % (len(rows), len(LAYOUTS)))


if __name__ == '__main__':
    main()
