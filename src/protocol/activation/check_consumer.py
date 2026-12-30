"""Independent #317 consumer check of signed records and local facts."""
import base64
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import re

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('signed_reference_check', HERE.parent / 'signed' / 'check_spec.py')
signed_check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(signed_check)
CONTENT_NAME = re.compile(r'^[A-Za-z0-9._-]{1,128}$')
REF = re.compile(r'^sha256:[0-9a-f]{64}$')


def judge(input, activation_rule, suspension_rule):
    raw_keyset = base64.b64decode(input['keyset'], validate=True)
    raw_signed = base64.b64decode(input['signed'], validate=True)
    keys = signed_check.strict_object(raw_keyset)
    signed = signed_check.strict_object(raw_signed)
    verified = signed_check.judge(signed, keys)
    if not verified['valid']:
        return {'code': verified['code']}
    kind = verified['record_kind']
    raw = signed_check.decode64(signed['record']).decode('utf-8')
    rule = suspension_rule if kind == 'suspension' else activation_rule
    shape = rule(kind, raw)
    if not shape['valid']:
        return {'code': shape['code']}
    record = json.loads(raw)
    subject = input['subject']
    collection, partition, function = subject.get('collection', ''), subject.get('partition', ''), subject.get('function', '')
    if collection or partition:
        subject_ok = (not function and CONTENT_NAME.fullmatch(collection) and CONTENT_NAME.fullmatch(partition)
            and record['function'] == 'content:'+collection+'/'+partition
            and (kind == 'suspension' or (record['candidate']['kind'] == 'content' and record['collection'] == collection and record['partition'] == partition)))
    else:
        subject_ok = (function and not function.startswith('content:') and record['function'] == function
            and (kind == 'suspension' or record['candidate']['kind'] == 'cel-bundle'))
    if not subject_ok or not subject['scope'] or record['scope'] != subject['scope']:
        return {'code': 'subject_mismatch'}
    history = input.get('events')
    if not isinstance(history, list):
        return {'code': 'invalid_consumer_state'}
    events = {}
    for entry in history:
        if not isinstance(entry, dict):
            return {'code': 'invalid_consumer_state'}
        event_ref, record_ref, record_kind = entry.get('event_ref'), entry.get('record_ref'), entry.get('record_kind')
        if (not isinstance(event_ref, str) or not REF.fullmatch(event_ref) or not isinstance(record_ref, str) or not REF.fullmatch(record_ref)
                or record_kind not in ('activation', 'suspension') or event_ref in events):
            return {'code': 'invalid_consumer_state'}
        events[event_ref] = (record_ref, record_kind)
    if record['event_ref'] in events:
        if events[record['event_ref']] != (verified['record_ref'], kind):
            return {'code': 'event_conflict'}
        return {'code': 'replayed'}
    if kind == 'activation':
        if input['head'] is None:
            return {'code': 'head_unknown'}
        if record['base'] != input['head']:
            return {'code': 'base_mismatch'}
        if input['manifest'] is None:
            return {'code': 'candidate_mismatch'}
        manifest = base64.b64decode(input['manifest'], validate=True)
        if record['candidate']['kind'] == 'cel-bundle':
            manifest = b'application/vnd.cel-handoff.bundle+json\0' + manifest
        if record['candidate']['ref'] != 'sha256:' + hashlib.sha256(manifest).hexdigest():
            return {'code': 'candidate_mismatch'}
        for required in record.get('requires', []):
            matching = [active['ref'] for active in input['active'] if active['collection'] == required['collection'] and active['partition'] == required['partition']]
            if matching != [required['ref']]:
                return {'code': 'requires_mismatch'}
    elif any(target not in events for target in record['targets']):
        return {'code': 'target_mismatch'}
    return {'code': 'ok', 'record': record, 'record_kind': kind, 'record_ref': verified['record_ref']}


def run(doc, activation_rule, suspension_rule):
    errors = []
    names = set()
    codes = set()
    if doc.get('format_version') != 1:
        errors.append('consumer format_version must be 1')
    for case in doc['cases']:
        name = case['name']
        if name in names:
            errors.append(name + ': duplicate consumer case')
        names.add(name)
        got = judge(case['input'], activation_rule, suspension_rule)
        if got != case['expect']:
            errors.append(name + ': got ' + json.dumps(got, sort_keys=True))
        codes.add(case['expect']['code'])
    required = {'ok', 'subject_mismatch', 'head_unknown', 'base_mismatch', 'candidate_mismatch', 'requires_mismatch', 'revoked_key', 'unknown_key', 'signature_invalid', 'invalid_consumer_state', 'event_conflict', 'replayed', 'target_mismatch'}
    for code in sorted(required-codes):
        errors.append('missing consumer code: '+code)
    return errors


def self_test(doc, activation_rule, suspension_rule):
    changed = copy.deepcopy(doc)
    case = next(c for c in changed['cases'] if c['name'] == 'content-ok')
    case['expect'] = {'code': 'candidate_mismatch'}
    errors = run(changed, activation_rule, suspension_rule)
    if not any(error.startswith('content-ok: got ') for error in errors):
        return ['changed consumer expectation passed']
    changed = copy.deepcopy(doc)
    case = next(c for c in changed['cases'] if c['name'] == 'content-ok')
    changed['cases'].append(case)
    errors = run(changed, activation_rule, suspension_rule)
    if 'content-ok: duplicate consumer case' not in errors:
        return ['duplicate consumer case passed']
    changed = copy.deepcopy(doc)
    changed['cases'] = [c for c in changed['cases'] if c['expect']['code'] != 'replayed']
    errors = run(changed, activation_rule, suspension_rule)
    if 'missing consumer code: replayed' not in errors:
        return ['missing consumer replay code passed']
    changed = copy.deepcopy(doc)
    case = next(c for c in changed['cases'] if c['name'] == 'suspension-target-lost-after-truncation')
    case['expect'] = {'code': 'ok'}
    errors = run(changed, activation_rule, suspension_rule)
    if not any(error.startswith('suspension-target-lost-after-truncation: got ') for error in errors):
        return ['changed consumer target expectation passed']
    return []
