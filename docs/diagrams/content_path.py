#!/usr/bin/env python3
"""Write content-path.svg from the rows below. Use --check to compare the file with this source."""
import pathlib

from decision_path import main, render

OUT = pathlib.Path(__file__).with_name('content-path.svg')

# One row for each stage of docs/CONCEPTS.md, in the format of decision_path.py.
ROWS = [
    ('Candidate', 'source, plan, propose',
     ['The items, the manifest, the', 'source text and the plan cases'],
     ['Exact manifest text. Its SHA-256', 'is the candidate reference']),
    ('Qualification', 'qualify',
     ['The content runner'],
     ['Report bound to the exact snapshot', 'and runner. Pass is not approval']),
    ('Verdict', 'decide, policy_decide',
     ['Reviewers, the approved policy', 'and the verdict requirement'],
     ['Verdicts on one candidate. New', 'content makes them stale']),
    ('Dated activation', 'activate',
     ['Confirmed applicability values'],
     ['Event for [from, until). Each', 'prerequisite must be active']),
    ('Publish', 'in the activate write',
     ['The publisher and the signing key'],
     ['Signed activation record. A refusal', 'by the publisher commits nothing']),
    ('Offline check', 'entelos-verify',
     ['The key set, from a trusted channel'],
     ['Signature check with no call', 'to the Host']),
    ('Rebase of a layer', 'rebase',
     ['The approved conflict check'],
     ['New candidate and rebase record.', 'No verdict and no activation']),
]


def content_path():
    # A rebase starts when the upstream head moves, not after the offline check.
    # It writes the new candidate, so the path continues at qualification.
    return render(ROWS, 'Content path',
                  'Six stages from a content candidate to an offline check. A seventh stage, the rebase of a layer, '
                  'starts when the upstream head moves and continues at qualification. The left column shows what the '
                  'application supplies. The right column shows what the reference records and checks.', (6, 1),
                  'A rebase starts when the upstream head moves. It makes a new candidate, and the path continues at '
                  'qualification.', apart=(6,))


if __name__ == '__main__':
    main(OUT, content_path(), __doc__)
