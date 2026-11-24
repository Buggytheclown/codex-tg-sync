import { Button } from "@gravity-ui/uikit";
import { Fragment } from 'react';
import type { MouseEvent } from 'react';
import type { Polling } from './model';
import { BoardSelect } from "./controls";
export const eventLabels: Record<string, string> = { new_commit: 'Any new commit', all_answered: 'All tracked comments answered', all_resolved: 'All tracked issues resolved', request_changes: 'Request changes', merge_checks_failed: 'Required merge checks failed', pr_merged: 'PR merged' };
export function EventSummary({ groups, onClick, expanded, controls, label = 'Rule events' }: {
  groups: string[][]; onClick: (event: MouseEvent<HTMLButtonElement>) => void; expanded: boolean; controls?: string; label?: string;
}) {
  const block = (group: string[], key: number) => <Button key={key} type="button" view="outlined" size="s" className="rule-block rule-event-block" aria-label={label} selected={expanded} aria-expanded={expanded} aria-controls={expanded ? controls : undefined} onClick={onClick}>
    {group.length ? group.map((term, ti) => <Fragment key={ti}>{ti > 0 && <span className="event-operator"> AND </span>}<span>{term === 'merge_checks_failed' ? 'Merge checks failed' : eventLabels[term] || term}</span></Fragment>) : 'Choose event'}
  </Button>;
  return groups.length ? groups.map((group, gi) => <span className="rule-condition-group" key={gi}>{gi > 0 && <span className="event-operator">OR</span>}{block(group, gi)}</span>) : block([], 0);
}
export function EventGroups({ config, onChange, allowed = eventLabels }: { config: Polling['config']; onChange: (config: Polling['config']) => void; allowed?: Record<string, string> }) {
  const groups = config.condition_groups || (config.conditions || []).map(c => [c]);
  const update = (next: string[][]) => onChange({ ...config, conditions: undefined, condition_groups: next });
  const first = Object.keys(allowed)[0];
  return <div className="event-groups"><span className="field-label">Events</span>
    {groups.map((group, gi) => <div key={gi} className="event-group">
      {gi > 0 && <span className="event-operator">OR</span>}
      <div className="event-terms">{group.map((term, ti) => <div key={ti} className="event-term">
        {ti > 0 && <span className="event-operator">AND</span>}
        <BoardSelect label={`Event ${gi + 1}.${ti + 1}`} value={term} options={Object.entries(allowed).map(([value, label]) => ({ value, label }))}
          onChange={next => update(groups.map((g, i) => i === gi ? g.map((t, j) => j === ti ? next : t) : g))} />
        <Button type="button" aria-label={`Remove event ${gi + 1}.${ti + 1}`} onClick={() => update(groups.map((g, i) => i === gi ? g.filter((_, j) => j !== ti) : g).filter(g => g.length))}>×</Button>
      </div>)}<Button type="button" view="flat" onClick={() => update(groups.map((g, i) => i === gi ? [...g, first] : g))}>+ AND</Button></div>
    </div>)}
    <Button type="button" onClick={() => update([...groups, [first]])}>+ OR event</Button>
    <small className="note">AND must be true in the same check. Failed checks exclude Approved and Closed issues.</small>
  </div>;
}
