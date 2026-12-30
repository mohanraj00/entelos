"""Independent #317 consumer check of signed records and local facts."""
import base64
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import re

import make_consumer_vectors

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('signed_reference_check', HERE.parent / 'signed' / 'check_spec.py')
signed_check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(signed_check)
CONTENT_NAME = re.compile(r'^[A-Za-z0-9._-]{1,128}$')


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
    required = {'ok', 'subject_mismatch', 'head_unknown', 'base_mismatch', 'candidate_mismatch', 'requires_mismatch', 'revoked_key', 'unknown_key', 'signature_invalid'}
    for code in sorted(required-codes):
        errors.append('missing consumer code: '+code)
    if doc != make_consumer_vectors.build():
        errors.append('consumer vector set differs from its fixture generator')
    return errors


def self_test(doc, activation_rule, suspension_rule):
    changed = copy.deepcopy(doc)
    case = next(c for c in changed['cases'] if c['name'] == 'content-ok')
    case['expect'] = {'code': 'candidate_mismatch'}
    if not run(changed, activation_rule, suspension_rule):
        return ['changed consumer expectation passed']
    changed = copy.deepcopy(doc)
    changed['cases'].append(changed['cases'][0])
    if not run(changed, activation_rule, suspension_rule):
        return ['duplicate consumer case passed']
    return []
