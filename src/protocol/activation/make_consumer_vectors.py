#!/usr/bin/env python3
"""Construct #317 signed consumer fixtures using the public test signing seeds.

The expected codes below are hand-written from ACTIVATION.md. The independent
signed-vector reference computes exact bytes, signatures and content hashes.
"""
import copy
import hashlib
import json
from pathlib import Path
import sys

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / 'signed'))
import make_vectors as signing  # noqa: E402


def digest(raw):
    return 'sha256:' + hashlib.sha256(raw).hexdigest()


def fixture_ref(name):
    return digest(name.encode())


def build():
    scope = 'library'
    content_subject = {'scope': scope, 'collection': 'desk', 'partition': 'north'}
    cel_subject = {'scope': scope, 'function': 'book.visible'}
    base = fixture_ref('library original head')
    prerequisite = {'collection': 'hours', 'partition': 'north', 'ref': fixture_ref('library hours')}
    content_manifest = signing.canonical({'format': 'entelos.content/1', 'collection': 'desk', 'partition': 'north',
        'base': base, 'items': [{'item_id': 'book', 'digest': digest(b'Library record'), 'size': 14}],
        'requires': [prerequisite]})
    cel_manifest = b'{"function_id":"book.visible","profile":"cel-string-bool/v1"}\n'
    common = {'format': 'entelos.record/1', 'scope': scope, 'from': '2026-01-01', 'until': '2027-01-01',
        'request_key': 'update-library', 'source_ref': fixture_ref('source'), 'snapshot_ref': fixture_ref('snapshot'),
        'report_ref': fixture_ref('report'), 'decision_ref': fixture_ref('decision'), 'producer': 'author', 'runner': 'runner',
        'approver': 'reviewer', 'activator': 'reviewer', 'targets': [], 'supersedes': [], 'applicability': {}}
    content = dict(common, function='content:desk/north', collection='desk', partition='north', base=base,
        event_ref=fixture_ref('content event'), candidate={'kind': 'content', 'ref': digest(content_manifest)}, requires=[prerequisite])
    cel = dict(common, function='book.visible', base='', event_ref=fixture_ref('cel event'),
        candidate={'kind': 'cel-bundle', 'ref': digest(b'application/vnd.cel-handoff.bundle+json\0'+cel_manifest)})
    suspension = {'format': 'entelos.record/1', 'scope': scope, 'function': content['function'], 'event_ref': fixture_ref('suspension'),
        'request_key': 'suspend-library', 'from': '2026-06-01', 'until': '2026-07-01',
        'targets': [content['event_ref'], fixture_ref('previous suspension')], 'actor': 'reviewer'}
    keyset = signing.key_set(signing.key('a', 'active'))
    retired = signing.key_set(signing.key('a', 'retired'))
    revoked = signing.key_set(signing.key('a', 'revoked'))
    wrong = signing.key_set(signing.key('b', 'active'))
    inputs = {}
    for name, kind, record, subject, head, active, manifest in [
        ('content', 'activation', content, content_subject, base, [prerequisite], content_manifest),
        ('cel', 'activation', cel, cel_subject, '', [], cel_manifest),
        ('suspend', 'suspension', suspension, content_subject, None, [], None),
    ]:
        signed = signing.signed(kind, signing.canonical(record), 'a', scope, record['function'])
        inputs[name] = {'signed': signing.b64(signing.canonical(signed)), 'keyset': signing.b64(signing.canonical(keyset)),
            'subject': subject, 'head': head, 'active': active, 'manifest': signing.b64(manifest) if manifest is not None else None}
    cases = []
    def case(name, fixture, code, **changes):
        inp = dict(copy.deepcopy(inputs[fixture]), **changes)
        expected = {'code': code}
        if code == 'ok':
            rec = {'content': content, 'cel': cel, 'suspend': suspension}[fixture]
            kind = 'suspension' if fixture == 'suspend' else 'activation'
            expected.update(record=rec, record_ref=signing.record_ref(kind, signing.canonical(rec)), record_kind=kind)
        cases.append({'name': name, 'input': inp, 'expect': expected})
    case('content-ok', 'content', 'ok')
    case('cel-first-head-ok', 'cel', 'ok')
    case('suspension-two-targets-ok', 'suspend', 'ok')
    case('wrong-scope', 'content', 'subject_mismatch', subject=dict(content_subject, scope='another-library'))
    case('wrong-collection', 'content', 'subject_mismatch', subject=dict(content_subject, collection='other-desk'))
    case('wrong-partition', 'content', 'subject_mismatch', subject=dict(content_subject, partition='south'))
    case('wrong-function', 'cel', 'subject_mismatch', subject=dict(cel_subject, function='book.returnable'))
    case('suspension-wrong-subject', 'suspend', 'subject_mismatch', subject=cel_subject)
    case('head-unknown', 'cel', 'head_unknown', head=None)
    case('base-mismatch-proposed-intermediate', 'content', 'base_mismatch', head=fixture_ref('earlier active head'))
    case('repeat-after-head-moved', 'content', 'base_mismatch', head=content['candidate']['ref'])
    case('content-changed-manifest', 'content', 'candidate_mismatch', manifest=signing.b64(content_manifest+b' '))
    case('cel-changed-manifest', 'cel', 'candidate_mismatch', manifest=signing.b64(cel_manifest+b' '))
    wrong_cel = dict(cel, candidate={'kind': 'cel-bundle', 'ref': digest(cel_manifest)})
    wrong_signed = signing.signed('activation', signing.canonical(wrong_cel), 'a', scope, cel['function'])
    case('cel-raw-hash-is-not-bundle-ref', 'cel', 'candidate_mismatch', signed=signing.b64(signing.canonical(wrong_signed)))
    case('missing-manifest', 'cel', 'candidate_mismatch', manifest=None)
    case('requires-absent', 'content', 'requires_mismatch', active=[])
    case('requires-different', 'content', 'requires_mismatch', active=[dict(prerequisite, ref=fixture_ref('other hours'))])
    case('requires-ambiguous', 'content', 'requires_mismatch', active=[prerequisite, prerequisite])
    case('precedence-subject-before-head', 'content', 'subject_mismatch', subject=cel_subject, head=None, manifest=None, active=[])
    case('precedence-base-before-manifest', 'content', 'base_mismatch', head='', manifest=None, active=[])
    case('precedence-manifest-before-requires', 'content', 'candidate_mismatch', manifest=None, active=[])
    case('retired-compatible', 'content', 'ok', keyset=signing.b64(signing.canonical(retired)))
    case('revoked-key', 'content', 'revoked_key', keyset=signing.b64(signing.canonical(revoked)))
    case('unknown-key', 'content', 'unknown_key', keyset=signing.b64(signing.canonical(wrong)))
    bad = signing.signed('activation', signing.canonical(content), 'a', scope, content['function'])
    bad['signature'] = signing.b64(bytes(64))
    case('signature-before-subject', 'content', 'signature_invalid', signed=signing.b64(signing.canonical(bad)), subject=cel_subject)
    return {'format_version': 1, 'spec': 'ACTIVATION.md', 'cases': cases}


if __name__ == '__main__':
    (HERE / 'vectors' / 'consumer-cases.json').write_text(json.dumps(build(), indent=1) + '\n')
