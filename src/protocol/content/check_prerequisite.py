#!/usr/bin/env python3
"""Check the prerequisite vectors without a Host.

The checker applies the rules of PREREQUISITE.md to each case, on a model of
the events. A pass shows that the vectors, the schema and the rules agree.
It does not show that a Host agrees.
"""
import argparse
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import re

HERE=Path(__file__).resolve().parent

def load(name,path):
    spec=importlib.util.spec_from_file_location(name,path)
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
    return module

LAYER=load('content_check_rebase',HERE/'check_rebase.py')
SELECTION=load('supersession_check_spec',HERE.parent/'supersession'/'check_spec.py')
SPEC=(HERE/'PREREQUISITE.md').read_text()
MAX_ENTRIES=16
NAMED=('active','not-active-then-active','unknown-head','own-head','suspended-later')

def section(title):
    return SPEC.split('\n## '+title+'\n',1)[1].split('\n## ',1)[0]

def ref_of(text):
    return 'sha256:'+hashlib.sha256(text.encode('utf-8')).hexdigest()

def subject_of(entry):
    return 'content:%s/%s'%(entry['collection'],entry['partition'])

def judge(text):
    """The rules 1 to 16 of CONTENT.md, the layer rules 17 to 19 of REBASE.md, then the rules 20 and 21 of PREREQUISITE.md."""
    got=LAYER.judge_layer(text)
    if not got['valid']:return got
    doc=json.loads(text)
    heads=[(e['collection'],e['partition']) for e in doc.get('requires',[])]
    def bad(rule):return {'valid':False,'code':'invalid_content','rule':rule}
    if (doc['collection'],doc['partition']) in heads:return bad('requires_self')
    # Python compares the two strings of a pair by Unicode code point, the collection first.
    if any(a>=b for a,b in zip(heads,heads[1:])):return bad('requires_order')
    return got

def selects(events,subjects,refs,entry,date):
    """True if the head of the entry selects the ref of the entry at the date."""
    subject=subject_of(entry)
    if subject not in subjects:return False
    found=SELECTION.live(events.get(subject,[]),date)
    return len(found)==1 and refs[found[0]]==entry['ref']

def covered(events,subjects,refs,entry,start,until):
    """The two conditions of the activation check for one entry and one interval."""
    mine=events.get(subject_of(entry),[])
    dates={start}|{d for e in mine for d in (e['from'],e['until']) if start<=d<until}
    return all(selects(events,subjects,refs,entry,d) for d in sorted(dates))

def play(doc,case):
    """Run the steps of one case on a model. Give the result of each step, or None for a step with no result."""
    manifests,subjects=doc['manifests'],doc['subjects']
    refs={name:m['ref'] for name,m in manifests.items()}
    heads,proposals,events,marks,out={},{},{},{},[]
    def read(name):return json.loads(manifests[name]['text'])
    def listed(view,name,test):
        return [dict(e,selected=test(view,e)) for e in read(name).get('requires',[])]
    for n,step in enumerate(case['steps']):
        result=None
        if 'propose' in step:
            name=step['propose'];got=judge(manifests[name]['text'])
            if not got['valid']:
                result={k:v for k,v in (('error',got['code']),('rule',got.get('rule')),('field',got.get('field'))) if v is not None}
            else:
                manifest=read(name);subject=subject_of(manifest)
                if subject not in subjects:result={'error':'out_of_scope'}
                elif manifest['base']!=heads.get(subject,''):result={'error':'stale_base'}
                else:
                    heads[subject]=refs[name]
                    proposals[name]={'subject':subject,'from':step['from'],'until':step['until'],'approved':False}
                    result=name
        elif 'approve' in step:
            proposals[step['approve']]['approved']=True
        elif 'activate' in step:
            name=step['activate'];p=proposals[name]
            if not p['approved']:result={'error':'the model has no verdict for '+name}
            elif not all(covered(events,subjects,refs,e,p['from'],p['until']) for e in read(name).get('requires',[])):
                result={'error':'prerequisite_not_active'}
            else:
                new={'id':name,'kind':'enable','from':p['from'],'until':p['until'],'targets':step.get('targets',[]),'supersedes':[]}
                try:SELECTION.add(events.setdefault(p['subject'],[]),new);result=name
                except SELECTION.Refusal as e:result={'error':e.code}
        elif 'suspend' in step:
            new={'id':'suspend-%d'%n,'kind':'suspend','from':step['from'],'until':step['until'],'targets':step['targets'],'supersedes':[]}
            SELECTION.add(events.setdefault(step['suspend'],[]),new)
        elif 'mark' in step:
            marks[step['mark']]=copy.deepcopy(events)
        elif 'resolve' in step:
            view=marks[step['cursor']] if 'cursor' in step else events
            subject,date=step['resolve'],step['date']
            found=SELECTION.live(view.get(subject,[]),date) if subject in subjects else []
            if len(found)!=1:result={'error':'out_of_scope'}
            else:
                result={'candidate':found[0]}
                entries=listed(view,found[0],lambda v,e:selects(v,subjects,refs,e,date))
                if entries:result['requires']=entries
        elif 'proposal' in step:
            p=proposals[step['proposal']]
            result=listed(events,step['proposal'],lambda v,e:covered(v,subjects,refs,e,p['from'],p['until']))
        else:
            result={'error':'unknown step'}
        out.append(result)
    return out

def run(doc):
    errors=[]
    seen={'rule':set(),'code':set()}
    for name,m in doc['manifests'].items():
        if m['ref']!=ref_of(m['text']):errors.append('manifest '+name+': ref differs')
        got=judge(m['text'])
        if got['valid'] and got['ref']!=m['ref']:errors.append('manifest '+name+': the rules give a different ref')
    for case in doc['rule_cases']:
        got=judge(case['manifest'])
        if got!=case['expect']:errors.append('%s: expected %s, got %s'%(case['name'],json.dumps(case['expect'],sort_keys=True),json.dumps(got,sort_keys=True)))
        if case['expect'].get('rule'):seen['rule'].add(case['expect']['rule'])
        if case['expect'].get('valid') and len(json.loads(case['manifest']).get('requires',[]))>MAX_ENTRIES:errors.append(case['name']+': too many entries')
    for case in doc['cases']:
        try:results=play(doc,case)
        except Exception as e:  # A step that the model cannot run is an error of the vectors.
            errors.append('%s: %s: %s'%(case['name'],type(e).__name__,e));continue
        for n,(step,got) in enumerate(zip(case['steps'],results)):
            if ('expect' in step)!=(got is not None):errors.append('%s[%d]: a step with a result needs an expect'%(case['name'],n));continue
            if got is None:continue
            if got!=step['expect']:errors.append('%s[%d]: expected %s, got %s'%(case['name'],n,json.dumps(step['expect'],sort_keys=True),json.dumps(got,sort_keys=True)))
            if isinstance(step['expect'],dict) and 'error' in step['expect']:
                seen['code'].add(step['expect']['error'])
                if step['expect'].get('rule'):seen['rule'].add(step['expect']['rule'])
    rules=set(re.findall(r'^\| [0-9]+ \|.*\| `invalid_content`, rule `([a-z_]+)` \|$',section('Rules'),re.M))
    codes=set(re.findall(r'^\| `([a-z_]+)` \|',section('Activation check'),re.M))
    for label,want,got in (('rule',rules,seen['rule']-{'unknown_field','schema'}),('code',codes,seen['code']-{'invalid_content','out_of_scope'})):
        errors+=[label+' without a case: '+x for x in sorted(want-got)]
        errors+=[label+' not in PREREQUISITE.md: '+x for x in sorted(got-want)]
    if not rules or not codes:errors.append('the tables of PREREQUISITE.md give no rule or no code')
    names={c['name'] for c in doc['cases']}
    errors+=['case of the issue is absent: '+x for x in NAMED if x not in names]
    schema=LAYER.CONTENT.MANIFEST['properties'].get('requires',{})
    if schema.get('maxItems')!=MAX_ENTRIES or schema.get('minItems')!=1:errors.append('the manifest schema does not permit 1 to %d entries'%MAX_ENTRIES)
    return errors

def self_test(doc):
    """Change a copy of the vectors. The checker must report each change."""
    def case(d,n):return next(c for g in ('rule_cases','cases') for c in d[g] if c['name']==n)
    def step(d,n,key,index=0):return [s for s in case(d,n)['steps'] if key in s][index]
    def flip(ref):return ref[:-1]+('0' if ref[-1]!='0' else '1')
    def change_ref(d):e=d['manifests']['card-1'];e['ref']=flip(e['ref'])
    def change_text(d):e=d['manifests']['recipe-1'];e['text']=e['text'].replace('{"format"','{ "format"',1)
    def own_head_valid(d):c=case(d,'own-head');c['steps'][0]['expect']='card-self'
    def own_head_rule(d):case(d,'names-own-head')['expect']['rule']='requires_order'
    def order_accepted(d):c=case(d,'collections-not-ascending');c['expect']=case(d,'one-prerequisite')['expect']
    def twice_as_self(d):case(d,'one-head-two-times')['expect']['rule']='requires_self'
    def not_active_accepted(d):step(d,'not-active-then-active','activate')['expect']='card-1'
    def approved_is_active(d):step(d,'not-active-then-active','activate',1)['expect']='card-1'
    def active_refused(d):step(d,'active','activate',1)['expect']={'error':'prerequisite_not_active'}
    def unknown_head_selected(d):step(d,'unknown-head','proposal')['expect'][0]['selected']=True
    def unknown_head_accepted(d):step(d,'unknown-head','activate')['expect']='card-drinks'
    def suspended_selected(d):step(d,'suspended-later','resolve',1)['expect']['requires'][0]['selected']=True
    def earlier_cursor_changed(d):step(d,'suspended-later','resolve',4)['expect']['requires'][0]['selected']=False
    def suspend_changes_dependent(d):step(d,'suspended-later','resolve',1)['expect']={'error':'out_of_scope'}
    def suspended_before_accepted(d):step(d,'suspended-before','activate',1)['expect']='card-1'
    def other_candidate_accepted(d):step(d,'other-candidate','activate',1)['expect']='card-on-2'
    def longer_interval_accepted(d):step(d,'longer-interval','activate',1)['expect']='card-1'
    def one_of_two_accepted(d):step(d,'two-prerequisites','activate',1)['expect']='card-two'
    def later_activation_selected(d):step(d,'later-activation','resolve',1)['expect']['requires'][0]['selected']=True
    def requires_dropped(d):del step(d,'active','resolve')['expect']['requires']
    def drop_rule(d):
        d['rule_cases']=[c for c in d['rule_cases'] if c['expect'].get('rule')!='requires_order']
    def drop_code(d):
        for c in d['cases']:c['steps']=[s for s in c['steps'] if s.get('expect')!={'error':'prerequisite_not_active'}]
    def drop_named(d):d['cases']=[c for c in d['cases'] if c['name']!='unknown-head']
    missed=[]
    for f in (change_ref,change_text,own_head_valid,own_head_rule,order_accepted,twice_as_self,not_active_accepted,approved_is_active,active_refused,
              unknown_head_selected,unknown_head_accepted,suspended_selected,earlier_cursor_changed,suspend_changes_dependent,suspended_before_accepted,
              other_candidate_accepted,longer_interval_accepted,one_of_two_accepted,later_activation_selected,requires_dropped,drop_rule,drop_code,drop_named):
        d=copy.deepcopy(doc);f(d)
        if not run(d):missed.append(f.__name__)
    return ['self-test: no error for '+x for x in missed]

def main():
    p=argparse.ArgumentParser(description=__doc__);p.parse_args()
    doc=json.loads((HERE/'vectors'/'prerequisite-cases.json').read_text())
    errors=run(doc)+self_test(doc)
    print(json.dumps({'passed':not errors,'rule_cases':len(doc['rule_cases']),'cases':len(doc['cases']),'steps':sum(len(c['steps']) for c in doc['cases']),
                      'errors':errors,'scope':'Prerequisite vectors: the rules of the manifest field, the activation check and the two reads, on a model of the events. The Go tests of src/lifecycle-core run the same vectors on the Host.'},indent=1))
    return 1 if errors else 0

if __name__=='__main__':raise SystemExit(main())
