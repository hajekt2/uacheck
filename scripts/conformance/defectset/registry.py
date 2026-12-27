"""The list of cases. A case states what is wrong, or why it is allowed, before any checker has seen the file."""
CASES = []


def case(cid, base, topic, clause, conditions, why, expect='fail', count=1):
    """Register a function that turns a new base document into the case.

    clause is the clause of ISO 14289-1 that decides the case. conditions holds the Matterhorn failure conditions that
    state the seeded fact, separated by spaces, and is empty when there is none.
    expect: fail, allowed, or disputed (reported, never scored). count: seeded defects of the same kind.
    """
    def register(change):
        if any(c['id'] == cid for c in CASES):
            raise ValueError('two cases are named ' + cid)
        CASES.append({'id': cid, 'expect': expect, 'base': base, 'topic': topic, 'clause': clause,
                      'conditions': conditions.split(), 'count': count, 'why': why, 'change': change})
        return change
    return register
