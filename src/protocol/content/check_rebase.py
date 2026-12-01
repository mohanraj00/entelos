#!/usr/bin/env python3
"""Check the rebase vectors without a Host.

The checker applies the rules of REBASE.md to each case. A pass shows that
the vectors, the schemas and the rules agree. It does not show that a Host agrees.
"""
import argparse
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import re

HERE=Path(__file__).resolve().parent
_CONTENT=importlib.util.spec_from_file_location('content_check_spec',HERE/'check_spec.py')
CONTENT=importlib.util.module_from_spec(_CONTENT);_CONTENT.loader.exec_module(CONTENT)
validate,SchemaError=CONTENT.validate,CONTENT.SchemaError

LAYER=json.loads((HERE/'schema'/'layer.schema.json').read_text())
REBASE=json.loads((HERE/'schema'/'rebase.schema.json').read_text())
SPEC=(HERE/'REBASE.md').read_text()
# The manifest schema with the two layer fields. The content checker reads it for the rules 1 to 16.
MANIFEST=copy.deepcopy(CONTENT.MANIFEST)
MANIFEST['$defs'].update(LAYER['$defs'])
MANIFEST['properties']['upstream']={'$ref':'#/$defs/upstream'}
MANIFEST['$defs']['item']['properties']['depends_on']={'$ref':'#/$defs/depends_on'}
CONTENT.MANIFEST=MANIFEST

INPUTS=('item_id','media_type','depends_on','changed','removed','upstream_changes')
APPROVAL={'stale':'stale_verdict','rejected':'proposal_rejected','lacking':'verdicts_required'}

def section(title):
    return SPEC.split('\n## '+title+'\n',1)[1].split('\n## ',1)[0]

def table_codes(title):
    """The code and the optional rule or reason of each numbered row of one table of REBASE.md."""
    return re.findall(r'^\| [0-9]+ \|.*\| `([a-z_]+)`(?:, (?:rule|reason) `([a-z_]+)`)? \|$',section(title),re.M)

def judge_layer(text):
    """The rules 1 to 16 of CONTENT.md, then the layer rules 17 to 19 of REBASE.md."""
    got=CONTENT.judge({'kind':'content','manifest':text})
    if not got['valid']:return got
    doc=json.loads(text)
    def bad(rule):return {'valid':False,'code':'invalid_content','rule':rule}
    up=doc.get('upstream')
    if up is not None and (up['collection'],up['partition'])==(doc['collection'],doc['partition']):return bad('upstream')
    lists=[i['depends_on'] for i in doc['items'] if 'depends_on' in i]
    if lists and up is None:return bad('depends_on')
    if any(a>=b for l in lists for a,b in zip(l,l[1:])):return bad('depends_order')
    return got

def admit(text,head_ref):
    """The upstream check of propose. head_ref is the candidate ref of the upstream head, or None."""
    up=json.loads(text).get('upstream')
    return 'ok' if up is None or up['ref']==head_ref else {'error':'stale_upstream'}

def canonical(doc):
    return CONTENT.canonical(doc)

def ref_of(text):
    return 'sha256:'+hashlib.sha256(text.encode('utf-8')).hexdigest()

def input_digest(inputs):
    """The input digest of CONTRACTS.md: the media type, a NUL byte and the canonical record bytes."""
    return 'sha256:'+hashlib.sha256(b'application/json\0'+canonical(inputs).encode('utf-8')+b'\n').hexdigest()

def rebased_text(layer,layer_ref,new_ref):
    """The canonical text of the layer manifest with the new base and the new upstream ref."""
    doc=copy.deepcopy(layer);doc['base']=layer_ref;doc['upstream']['ref']=new_ref
    return canonical(doc)

def item_values(item,old,new):
    """The value of each input of the inputs table for one item."""
    a={i['item_id']:i for i in old['items']};b={i['item_id']:i for i in new['items']}
    deps=item.get('depends_on',[])
    return {'item_id':item['item_id'],'media_type':item.get('media_type',''),'depends_on':deps,
            'changed':[d for d in deps if d in a and d in b and a[d]!=b[d]],'removed':[d for d in deps if d not in b],
            'upstream_changes':sum(1 for k in set(a)|set(b) if a.get(k)!=b.get(k))}

def check_state(configured,check):
    """The check rules 1 to 5. They give the same result for each item of one rebase."""
    if not configured:return 'no_check'
    if check is None:return 'check_inactive'
    if check.get('suspended') is not False:return 'check_suspended'
    try:validate(REBASE['$defs']['check'],check,'check',REBASE['$defs'])
    except SchemaError:return 'invalid_check'
    if any(n not in INPUTS for n in check['inputs']):return 'unknown_field'
    return None

def judge_item(state,check,values,call):
    """The check rules for one item. call is the stated result of the call."""
    out={'item_id':values['item_id'],'result':'conflict','reason':state,'inputs_ref':None,'output':None,'error':None}
    if state:return out
    out['inputs_ref']=input_digest({n:values[n] for n in check['inputs']})
    if 'error' in call:return dict(out,reason='check_error',error=call['error'])
    out['output']=call['output']
    if call['output'] not in ('clean','conflict'):return dict(out,reason='invalid_output')
    return dict(out,result=call['output'],reason='check_output')

def settle(doc,case):
    c=dict(doc['defaults'],**case)
    m=doc['manifests']
    return c,m

def rebase(doc,case):
    """Apply the request checks and the check rules to one case. Return the result in the vector shape."""
    c,m=settle(doc,case)
    if c['layer'] is None:return {'error':'unsupported_candidate_kind'}
    layer=json.loads(m[c['layer']]['text']);layer_ref=m[c['layer']]['ref']
    if 'upstream' not in layer:return {'error':'not_layered'}
    if c['approval']!='approved':return {'error':APPROVAL[c['approval']]}
    new_ref=m[c['upstream']]['ref']
    if new_ref!=m[c['head']]['ref']:return {'error':'stale_upstream'}
    if new_ref==layer['upstream']['ref']:return {'error':'already_current'}
    old=next(json.loads(x['text']) for x in m.values() if x['ref']==layer['upstream']['ref'])
    new=json.loads(m[c['upstream']]['text'])
    text=rebased_text(layer,layer_ref,new_ref)
    state=check_state(c['configured'],c['check'])
    if state and 'calls' in case:return {'error':'the case has calls, and the rules stop before the call'}
    items=[judge_item(state,c['check'],item_values(i,old,new),case.get('calls',{}).get(i['item_id'])) for i in layer['items']]
    check=None if state else {k:c['check'][k] for k in ('function','activation_ref','snapshot_ref','bundle_ref','engine_build')}
    record={'format':'entelos.rebase/1','date':c['date'],'from':{'snapshot_ref':c['from_snapshot_ref'],'candidate':{'kind':'content','ref':layer_ref}},
            'candidate':{'kind':'content','ref':ref_of(text)},
            'upstream':dict({k:layer['upstream'][k] for k in ('collection','partition')},from_ref=layer['upstream']['ref'],ref=new_ref),
            'decisions':c['decisions'],'check':check,'items':items}
    return {'text':text,'clean':[i['item_id'] for i in items if i['result']=='clean'],
            'conflicts':[i['item_id'] for i in items if i['result']=='conflict'],'record':record}

def replay(record,store_check,build,calls):
    """The replay checks of REBASE.md for a stored record."""
    check=record['check']
    if check is None:return {'replay':'same'}
    if store_check is None or store_check['bundle_ref']!=check['bundle_ref']:return {'replay':'refused','code':'artifact_unavailable'}
    if build!=check['engine_build']:return {'replay':'refused','code':'implementation_unavailable'}
    differs=[]
    for item in record['items']:
        call=calls[item['item_id']]
        got=('conflict','check_error',None,call['error']) if 'error' in call else \
            (call['output'],'check_output',call['output'],None) if call['output'] in ('clean','conflict') else ('conflict','invalid_output',call['output'],None)
        if got!=(item['result'],item['reason'],item['output'],item['error']):differs.append(item['item_id'])
    return {'replay':'differs','items':differs} if differs else {'replay':'same'}

def run(doc):
    errors=[];names=set();seen={'rule':set(),'reason':set(),'code':set(),'replay':set()}
    if doc.get('format_version')!=1:errors.append('format_version must be 1')
    m=doc['manifests']
    for group in ('layer_cases','admissions','cases','replays'):
        for case in doc[group]:
            if case['name'] in names:errors.append(case['name']+': duplicate case name')
            names.add(case['name'])
    for name,entry in m.items():
        if ref_of(entry['text'])!=entry['ref']:errors.append('manifest '+name+': ref is not the digest of the text')
        if not judge_layer(entry['text'])['valid']:errors.append('manifest '+name+': not valid')
    def differ(name,expect,got):
        if got!=expect:errors.append(name+': expected '+json.dumps(expect,sort_keys=True)+', got '+json.dumps(got,sort_keys=True))
    for case in doc['layer_cases']:
        differ(case['name'],case['expect'],judge_layer(case['manifest']))
        if case['expect'].get('rule'):seen['rule'].add(case['expect']['rule'])
    for case in doc['admissions']:
        head=m[case['upstream_head']]['ref'] if case['upstream_head'] else None
        differ(case['name'],case['expect'],admit(m[case['manifest']]['text'],head))
        if isinstance(case['expect'],dict):seen['code'].add(case['expect']['error'])
    records={}
    for case in doc['cases']:
        name,expect=case['name'],case['expect']
        got=rebase(doc,case)
        if 'error' in expect:
            differ(name,expect,got);seen['code'].add(expect['error']);continue
        if 'error' in got:
            errors.append(name+': got '+got['error']);continue
        try:validate(REBASE,expect['record'],name+'.record',REBASE['$defs'])
        except SchemaError as e:errors.append(e.message)
        entry=m[expect['manifest']]
        if got['text']!=entry['text']:errors.append(name+': the rebased text is not the text of manifest '+expect['manifest'])
        differ(name,{k:expect[k] for k in ('clean','conflicts','record')},{k:got[k] for k in ('clean','conflicts','record')})
        seen['reason']|={i['reason'] for i in expect['record']['items']}
        records[name]=expect['record']
    for case in doc['replays']:
        got=replay(records[case['of']],case['store_check'],case['build'],case.get('calls',{})) if case['of'] in records else {'error':'unknown case '+case['of']}
        differ(case['name'],case['expect'],got)
        seen['replay'].add(case['expect'].get('code',case['expect']['replay']))
    layer_rules={r for _,r in table_codes('Layer rules')}
    reasons={r for _,r in table_codes('Check rules')}|{'check_output'}
    codes={c for c,_ in table_codes('Request checks')}|{'stale_upstream'}
    replays={c for c,_ in table_codes('Replay')}|{'same','differs'}
    for label,want,got in (('layer rule',layer_rules,seen['rule']-{'unknown_field','schema'}),('reason',reasons,seen['reason']),('code',codes,seen['code']),('replay result',replays,seen['replay'])):
        errors+=[label+' without a case: '+x for x in sorted(want-got)]
        errors+=[label+' not in REBASE.md: '+x for x in sorted(got-want)]
    if set(REBASE['$defs']['item']['properties']['reason']['enum'])!=reasons:errors.append('the reasons of the schema are not the reasons of REBASE.md')
    table=set(re.findall(r'^\| `([a-z_]+)` \|',section('Check inputs'),re.M))
    if table!=set(INPUTS):errors.append('the inputs of the checker are not the inputs of REBASE.md')
    return errors

def self_test(doc):
    """Change a copy of the vectors. The checker must report each change."""
    def case(d,n):return next(c for g in ('layer_cases','admissions','cases','replays') for c in d[g] if c['name']==n)
    def flip(ref):return ref[:-1]+('0' if ref[-1]!='0' else '1')
    def change_ref(d):e=d['manifests']['notes-on-soup'];e['ref']=flip(e['ref'])
    def change_text(d):e=d['manifests']['notes-on-soup'];e['text']=e['text'].replace('{"base"','{ "base"',1)
    def keep_old_upstream(d):e=d['manifests']['notes-on-soup'];e['text']=e['text'].replace(d['manifests']['menu-soup']['ref'],d['manifests']['menu-1']['ref'])
    def conflict_as_clean(d):
        e=case(d,'one-conflict')['expect'];e['clean'].append('note-soup');e['conflicts']=[]
    def clean_after_error(d):i=case(d,'check-fails')['expect']['record']['items'][2];i['result'],i['reason']='clean','check_output'
    def change_inputs(d):i=case(d,'one-conflict')['expect']['record']['items'][2];i['inputs_ref']=flip(i['inputs_ref'])
    def call_before_check(d):case(d,'no-check')['calls']={'note-bread':{'output':'clean'}}
    def suspended_calls(d):case(d,'check-suspended')['expect']['record']['items'][0]['reason']='check_output'
    def moved_head_accepted(d):case(d,'head-moved-again')['expect']={'error':'already_current'}
    def stale_layer_admitted(d):case(d,'layer-on-an-old-head')['expect']='ok'
    def unordered_accepted(d):case(d,'depends-not-ascending')['expect']['rule']='depends_on'
    def drop_reason(d):d['cases']=[c for c in d['cases'] if c['name']!='invalid-output']
    def drop_code(d):d['cases']=[c for c in d['cases'] if c['name']!='not-layered']
    def other_build_same(d):case(d,'replay-other-build')['expect']={'replay':'same'}
    def differs_as_same(d):case(d,'replay-differs')['expect']={'replay':'same'}
    def drop_decisions(d):case(d,'all-clean')['expect']['record']['decisions']=[]
    missed=[]
    for f in (change_ref,change_text,keep_old_upstream,conflict_as_clean,clean_after_error,change_inputs,call_before_check,suspended_calls,
              moved_head_accepted,stale_layer_admitted,unordered_accepted,drop_reason,drop_code,other_build_same,differs_as_same,drop_decisions):
        d=copy.deepcopy(doc);f(d)
        if not run(d):missed.append(f.__name__)
    return ['self-test: no error for '+x for x in missed]

def main():
    p=argparse.ArgumentParser(description=__doc__);p.parse_args()
    doc=json.loads((HERE/'vectors'/'rebase-cases.json').read_text())
    errors=run(doc)+self_test(doc)
    print(json.dumps({'passed':not errors,'layer_cases':len(doc['layer_cases']),'admissions':len(doc['admissions']),'cases':len(doc['cases']),'replays':len(doc['replays']),
                      'errors':errors,'scope':'Rebase vectors: layer rules, the upstream check of propose, request checks, check rules, the rebased text, input digests and replay checks. No Host ran.'},indent=1))
    return 1 if errors else 0

if __name__=='__main__':raise SystemExit(main())
