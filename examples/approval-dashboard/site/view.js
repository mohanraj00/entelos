// Pure functions that turn API results into mugham fills. They make no DOM node and no API call.
// The kit shows each value as text, never as markup.

// The version of each catalog contract that the page fills. The kit v1.1.0 gives each catalog contract the
// version 1.0.0. A fill agrees with a contract of the same major version and a minor version that is not larger.
export const CONTRACT_VERSION = '1.0.0';

// A fill of contract format 2. Only an outer fill has slots. A fill has no actions key: the page binds
// each action in code.
export const fill = (component, data, author) => (author
  ? { component, version: CONTRACT_VERSION, data, slots: { authorship: author } }
  : { component, version: CONTRACT_VERSION, data });

// A source attester is a person, a producer is an agent, and a qualification runner is the system.
// A verdict card uses the decision record. A missing id shows as unknown.
const actor = (type, id) => ({ type, id: typeof id === 'string' && id ? clip(id, 128) : 'unknown' });
export const reviewerActor = (id) => actor('human', id);
export const producerActor = (id) => actor('agent', id);
export const systemActor = (id) => actor('system', id);
// The page itself writes the form of the verdict reason.
export const PAGE_ACTOR = Object.freeze(systemActor('approval-dashboard'));

// put binds the actor of the fill to the element, then gives the fill. The page makes each fill from the
// API result, so the authorship slot and the bound actor come from the same record.
export function put(node, value) {
  node.actor = value?.slots?.authorship ?? null;
  node.fill = value;
  return node;
}
export const fact = (label, value) => fill('fact', { label: clip(label, 40), value: clip(String(value), 200) });

// clip keeps the first max code points. The contracts count code points.
export function clip(value, max) {
  const points = [...String(value)];
  return points.length <= max ? points.join('') : points.slice(0, max - 1).join('') + '…';
}

// A long text keeps its first max code points and says how much it omits.
export function excerpt(value, max) {
  const points = [...String(value)];
  if (points.length <= max) return { text: points.join(''), omitted: 0 };
  return { text: points.slice(0, max).join(''), omitted: points.length - max };
}

export function shortRef(ref) {
  return typeof ref === 'string' && ref.startsWith('sha256:') ? ref.slice(0, 19) + '…' : String(ref ?? '');
}

// The wait time in days, hours and minutes. A negative value shows that the clock went back.
export function waitText(seconds) {
  if (typeof seconds !== 'number' || !Number.isInteger(seconds)) return 'unknown';
  if (seconds < 0) return `clock went back by ${-seconds} s`;
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return `${days} d ${hours} h`;
  if (hours) return `${hours} h ${minutes} min`;
  return `${minutes} min`;
}

// The proposal read gives decision records. A policy reference takes priority over the kind field.
export function verdictKind(record) {
  if (record && Object.hasOwn(record, 'policy_verdict_ref')) return 'policy';
  return typeof record?.kind === 'string' ? record.kind : 'not stated';
}

// The verdict status of a proposal item: what verdict the proposal has or needs.
// A stale report or a superseded snapshot is "stale", because a new qualification or proposal is necessary.
export function verdictStatus(item) {
  if (item.state === 'superseded') return { kind: 'stale', text: 'Stale: a newer proposal replaces this one' };
  if (item.refusal === 'stale_qualification') return { kind: 'stale', text: 'Stale: the report needs a new qualification' };
  switch (item.state) {
    case 'accepted': return { kind: 'recorded', text: 'Accepted' };
    case 'rejected': return { kind: 'recorded', text: 'Rejected' };
    case 'awaiting_qualification': return { kind: 'none', text: 'Waits for a qualification report' };
    case 'awaiting_verdict': return { kind: 'none', text: 'Waits for a verdict' };
    case 'not_approvable': return { kind: 'none', text: `Not approvable: ${item.refusal}` };
  }
  return { kind: 'none', text: `Unknown state: ${item.state}` };
}

const date = (time) => (typeof time === 'string' && /^\d{4}-\d{2}-\d{2}(T|$)/.test(time) ? time.slice(0, 10) : undefined);

function dated(data, time, label) {
  const day = date(time);
  return day ? { ...data, date: day, date_label: label } : data;
}

// One card of the list. The card shows the wait time and the verdict status as facts.
export function listCard(item) {
  const status = verdictStatus(item);
  return fill('card', dated({
    title: clip(item.function, 120),
    summary: clip(item.reason ?? '', 1000),
    facts: [
      fact('Wait', waitText(item.wait_seconds)),
      fact('Verdict', status.text),
      fact('State', item.state),
      fact('Reports', String(item.report_refs?.length ?? 0)),
      fact('Verdicts', String(item.decision_refs?.length ?? 0)),
      fact('Snapshot', shortRef(item.snapshot_ref)),
    ],
  }, item.submitted_at, 'Submitted'), producerActor(item.producer));
}

// The list shows at most 100 cards. Each card is a separate element, because a card grid gives one author
// to all of its cards, and each proposal has its own producer.
export const listCards = (items) => items.slice(0, 100).map(listCard);

// The evidence card of one proposal.
export function proposalCard(item, snapshot) {
  return fill('card', dated({
    title: clip(item.function, 120),
    summary: clip(item.reason ?? '', 1000),
    facts: [
      fact('Wait', waitText(item.wait_seconds)),
      fact('Verdict', verdictStatus(item).text),
      fact('Producer', item.producer ?? snapshot?.producer ?? ''),
      fact('Interval', `${item.from} to ${item.until}`),
      fact('Scope', item.scope),
      fact('Snapshot', shortRef(item.snapshot_ref)),
    ],
  }, item.submitted_at, 'Submitted'), producerActor(item.producer ?? snapshot?.producer));
}

// The attester of a source is the reviewer that wrote it.
export function sourceCard(source) {
  return fill('card', {
    title: 'Source',
    summary: clip(source?.text ?? '', 1000),
    facts: [fact('Reason', source?.reason ?? ''), fact('Interval', `${source?.from} to ${source?.until}`)],
  }, reviewerActor(source?.attester));
}

export function reportCard(entry, index) {
  const report = entry.report ?? {};
  const cases = Array.isArray(report.outcome?.cases) ? report.outcome.cases : [];
  return fill('card', {
    title: `Report ${index + 1}: ${report.status ?? 'unknown'}`,
    facts: [
      fact('Status', report.status ?? 'unknown'),
      fact('Report refusal', entry.refusal || 'none'),
      fact('Runner', report.runner ?? 'unknown'),
      fact('Cases passed', `${cases.filter((c) => c.passed === true).length} of ${cases.length}`),
      fact('Report', shortRef(entry.report_ref)),
    ],
  }, systemActor(report.runner));
}

export function verdictCard(record, ref) {
  const kind = verdictKind(record);
  const disposition = record.disposition ?? 'accept';
  const reason = record.reason ?? '';
  const label = ['human', 'model', 'policy'].includes(kind) ? `${kind[0].toUpperCase()}${kind.slice(1)} verdict` : 'Verdict';
  let author = producerActor;
  if (kind === 'human') author = reviewerActor;
  if (kind === 'policy') author = systemActor;
  const summary = kind === 'policy' ? `A policy verdict does not count as a human verdict. ${reason}`.trimEnd() : reason;
  return fill('card', dated({
    title: clip(`${label}: ${disposition}`, 120),
    summary: clip(summary, 1000),
    facts: [fact('Kind', kind), fact('Actor', record.actor), fact('Disposition', disposition),
      fact('Decided at', record.decided_at ?? 'unknown'), fact('Verdict', shortRef(ref))],
  }, record.decided_at, 'Decided'), author(record.actor));
}

// Each verdict is a separate card, because each verdict has its own author.
export const verdictCards = (entries) => entries.slice(0, 100).map((e) => verdictCard(e.decision, e.decision_ref));

// The text of an API refusal. The receipt message of the kit has at most 200 characters.
export function refusalText(response) {
  const d = response?.diagnostic ?? {};
  return clip(`${d.code ?? response?.status ?? 'error'} (${d.stage ?? 'unknown stage'}): ${d.message ?? 'no message'}`, 200);
}
