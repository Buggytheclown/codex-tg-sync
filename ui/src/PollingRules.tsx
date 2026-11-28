import { Button, Card, Disclosure, Link } from "@gravity-ui/uikit";
import { useId, useRef, useState } from 'react';
import type { MouseEvent, ReactNode } from 'react';
import type { Polling, PollingRule } from './model';
import { defaultRule, pollingLaunchRequiresChat } from './model';
import { Field } from './forms';
import { EventGroups, EventSummary } from './EventGroups';
import { BoardInput, BoardSelect, BoardTextArea } from "./controls";

type Panel = 'source' | 'events' | 'run' | 'settings';
const launchOptions = [
  { value: 'none', label: 'No launch' },
  { value: 'manual', label: 'ТГ аппрув + промпт' },
  { value: 'auto', label: 'Автозапуск + промпт' },
] as const;
function scheduleLabel(config: Polling['config']) {
  const parts = (config.cron || '').trim().split(/\s+/);
  if (parts.length === 5 && /^\d+$/.test(parts[0]) && /^\d+$/.test(parts[1]) && parts[2] === '*' && parts[3] === '*') {
    const day = parts[4] === '*' ? 'Daily' : ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'][Number(parts[4])];
    if (day) return `${day} · ${parts[1].padStart(2, '0')}:${parts[0].padStart(2, '0')}`;
  }
  return config.cron || 'Configure schedule';
}
function RuleCard({ rule, index, onChange, onRemove, child, variables, promptSettings, sourcePR, sharedPrompt, firstPRTrust }: {
  rule: PollingRule; index: number; onChange: (r: PollingRule) => void; onRemove: () => void; child: boolean; variables: boolean; promptSettings?: ReactNode; sourcePR: boolean; sharedPrompt: boolean; firstPRTrust?: boolean;
}) {
  const [panel, setPanel] = useState<Panel | null>(() => rule.type === 'pr_wait' && !rule.config.pr_id ? 'source' : null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const editorID = useId();
  const toggle = (next: Panel, event: MouseEvent<HTMLButtonElement>) => {
    trigger.current = event.currentTarget;
    setPanel(current => current === next ? null : next);
  };
  const close = () => { setPanel(null); trigger.current?.focus(); };
  const cfg = (key: keyof Polling['config'], value: string | number) => onChange({ ...rule, config: { ...rule.config, [key]: value } });
  const action = rule.action;
  const needsChat = pollingLaunchRequiresChat(rule);
  const launch = action.type === 'resume_task' ? action.auto_start ? 'auto' : 'manual' : 'none';
  const column = action.type === 'resume_task' ? 'todo' : action.column === 'done' ? 'done' : 'inbox';
  const setColumn = (next: 'inbox' | 'todo' | 'done') => onChange({ ...rule, action: {
    ...action, type: next === 'todo' ? 'resume_task' : 'return_task', column: next,
    auto_start: next === 'todo' && action.auto_start === true,
  } });
  const setLaunch = (next: typeof launch) => onChange({ ...rule, action: {
    ...action, type: next === 'none' ? 'return_task' : 'resume_task',
    column: next === 'none' ? column === 'done' ? 'done' : 'inbox' : 'todo', auto_start: next === 'auto',
  } });
  const afterEvent = launch === "none" ? column === "done" ? "done" : "inbox" : launch;
  const afterEventOptions = [
    { value: "inbox", label: "Move to Inbox without launch" },
    { value: "done", label: "Move to Done without launch" },
    { value: "manual", label: "Move to TODO and request Start" },
    { value: "auto", label: "Move to TODO and launch automatically" },
  ] as const;
  const setAfterEvent = (next: typeof afterEvent) => {
    const run = next === "auto" || next === "manual";
    onChange({ ...rule, action: {
      ...action, type: run ? "resume_task" : "return_task",
      column: run ? "todo" : next, auto_start: next === "auto",
      pr_trusted_authors: next === "auto" ? action.pr_trusted_authors : undefined,
    } });
  };
  const boundPR = sourcePR && rule.type === "pr_wait";
  const groups = rule.config.condition_groups || (rule.config.conditions || []).map(term => [term]);
  const source = rule.type === 'release_prod' ? 'Production release' : rule.type === 'cron' ? 'Cron' : rule.config.pr_id === '{{pr_id}}' ? 'Source PR'
    : rule.config.pr_id ? `PR #${rule.config.pr_id}` : 'Configure PR';
  const title = { source: 'Source and check frequency', events: 'Events', run: 'Prompt action', settings: 'Rule settings' };
  return <Card view="outlined" role="region" className="polling-rule" aria-label={rule.title || `Rule ${index + 1}`} onKeyDown={event => {
    if (!panel || event.key !== 'Escape' || event.defaultPrevented || event.nativeEvent.isComposing) return;
    if (event.target instanceof Element && event.target.closest(".board-select-popup")) return;
    if (event.target instanceof Element && event.target.closest('[role="combobox"][aria-expanded="true"]')) {
      event.stopPropagation();
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    close();
  }}>
    <div className="rule-card-heading"><strong>{rule.title || `Rule ${index + 1}`}</strong>
      <Button type="button" view="flat" size="s" className="rule-settings-button" aria-label={`Settings for rule ${index + 1}`} aria-expanded={panel === 'settings'} aria-controls={panel === 'settings' ? editorID : undefined} onClick={e => toggle('settings', e)}>⋯</Button>
    </div>
    <div className="rule-card-body">
      <div className="rule-card-row"><span className="rule-row-label">When</span><div className="rule-blocks">
        <Button type="button" view="outlined" size="s" className="rule-block" title="Rule source" selected={panel === 'source'} aria-expanded={panel === 'source'} aria-controls={panel === 'source' ? editorID : undefined} onClick={e => toggle('source', e)}>{source}<span className="rule-chevron" aria-hidden="true">⌄</span></Button>
        {rule.type === 'release_prod' ? <Button type="button" view="outlined" size="s" className="rule-block" onClick={e => toggle('source', e)}>Production + {rule.config.delay_minutes ?? '…'} min</Button>
          : rule.type === 'cron' ? <Button type="button" view="outlined" size="s" className="rule-block" title={`${rule.config.cron || ''} · ${rule.config.timezone || ''}`} onClick={e => toggle('source', e)}>{scheduleLabel(rule.config)}</Button>
          : <EventSummary groups={groups} expanded={panel === 'events'} controls={editorID} onClick={e => toggle('events', e)} />}
      </div></div>
      <div className="rule-card-row rule-then"><span className="rule-row-label">Then</span><div className="rule-blocks">
        {sourcePR ? <>
          <BoardSelect label="Action after polling event" value={afterEvent} options={afterEventOptions} onChange={setAfterEvent} />
          {launch !== "none" && <Button type="button" view="outlined" size="s" className="rule-block"
            aria-expanded={panel === "run"} aria-controls={panel === "run" ? editorID : undefined}
            onClick={e => toggle("run", e)}>{sharedPrompt ? "Fix prompt" : "Edit prompt"}</Button>}
          {boundPR && launch === "auto" && firstPRTrust !== undefined &&
            <span className="note">{firstPRTrust ? "First run: Auto for trusted authors, Start for others." : "First run: Start in Telegram."}</span>}
          {boundPR && launch === "auto" && action.pr_trusted_authors &&
            <span className="note">Auto for trusted authors, Start for others.</span>}
        </> : <>
        <BoardSelect label="After-event status" value={column} options={[{ value: 'inbox', label: 'Inbox' }, { value: 'todo', label: 'TODO' }, { value: 'done', label: 'Done' }]} onChange={setColumn} className="rule-target" />
        <Button type="button" view="outlined" size="s" className="rule-block" title="Prompt action" selected={panel === 'run'} aria-expanded={panel === 'run'} aria-controls={panel === 'run' ? editorID : undefined} onClick={e => toggle('run', e)}>{launchOptions.find(option => option.value === launch)!.label}<span className="rule-chevron" aria-hidden="true">⌄</span></Button>
        </>}

      </div></div>
    </div>
    {panel && <div id={editorID} className="rule-editor" role="region" aria-label={title[panel]}>
      <div className="rule-editor-heading"><strong>{title[panel]}</strong><Button type="button" size="s" view="flat" onClick={close}>Done</Button></div>
      {panel === 'settings' && <>
        <Field label="Rule name"><BoardInput value={rule.title || ''} placeholder={`Rule ${index + 1}`} onChange={e => onChange({ ...rule, title: e.target.value })} /></Field>
        <Button type="button" aria-label={`Remove rule ${index + 1}`} onClick={onRemove}>Remove rule</Button>
      </>}
      {panel === 'source' && <>
        <BoardSelect label="Event source" value={rule.type} options={[{ value: 'pr_wait', label: 'Arcanum PR' }, { value: 'cron', label: 'Cron schedule' }, ...(!child ? [{ value: 'release_prod', label: 'Production release' }] : [])]} onChange={type => onChange({ ...rule, type, action: type === "pr_wait" ? rule.action : { ...rule.action, pr_trusted_authors: undefined }, config: type === 'cron'
          ? { cron: '0 9 * * 1', timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, max_lateness: '5m' } : type === 'release_prod' ? { delay_minutes: 5 } : sourcePR ? { ...defaultRule().config, pr_id: "{{pr_id}}" } : defaultRule().config })} />
        {rule.type === 'release_prod' ? <Field label="Minutes after production" hint="Follows the first production deployment of this task’s linked PR.">
          <BoardInput type="number" min={0} max={525600} step={1} required value={String(rule.config.delay_minutes ?? '')} onChange={e => onChange({ ...rule, config: { delay_minutes: e.target.value === '' ? undefined : Number(e.target.value) } })} />
        </Field> : rule.type === 'cron' ? <>
          <Field label="Cron schedule" hint="Daily or one weekday (0–6), for example 0 9 * * 1."><BoardInput value={rule.config.cron || ''} onChange={e => cfg('cron', e.target.value)} /></Field>
          <Field label="Timezone"><BoardInput value={rule.config.timezone || ''} onChange={e => cfg('timezone', e.target.value)} /></Field>
          <Field label="Maximum lateness"><BoardInput value={rule.config.max_lateness || ''} onChange={e => cfg('max_lateness', e.target.value)} /></Field>
        </> : <>
          {boundPR ? <p className="note">Source PR follows the PR on the new card.</p> : <div className="pr-id-row"><Field label="PR ID" hint={child && variables ? 'Use {{pr_id}} for the source PR, or enter a numeric PR ID.' : undefined}><BoardInput required pattern={child ? undefined : '[1-9][0-9]*'} value={rule.config.pr_id || ''} onChange={e => cfg('pr_id', e.target.value)} /></Field>
            {/^[1-9]\d*$/.test(rule.config.pr_id || '') && <Link className="pr-target-link" href={`https://a.yandex-team.ru/review/${rule.config.pr_id}`} target="_blank" rel="noreferrer" aria-label={`#${rule.config.pr_id} Open PR`}>#{rule.config.pr_id} Open PR ↗</Link>}</div>}
          <Field label="Arcanum refresh"><p>PR status: 30 seconds · comments and checks: 5 minutes when needed · metadata fallback: 10 minutes when needed.</p></Field>
          <Disclosure className="polling-author" summary="PR author (optional)"><Field label="PR author"><BoardInput value={rule.config.author || ''} onChange={e => cfg('author', e.target.value)} /></Field></Disclosure>
        </>}
      </>}
      {panel === 'events' && <EventGroups config={rule.config} onChange={config => onChange({ ...rule, config })} />}
      {panel === 'run' && <>
        {!sourcePR && <BoardSelect label="Prompt launch" value={launch} options={launchOptions} onChange={setLaunch} />}
        {launch !== 'none' && <>
          {sharedPrompt ? <p className="note">Edit Fix prompt in the source settings.</p> :
            <Field label={rule.type === "pr_wait" ? "Continuation prompt" : "Launch prompt"}><BoardTextArea rows={3} value={action.prompt || ''} onChange={e => onChange({ ...rule, action: { ...action, prompt: e.target.value } })} /></Field>}
          {boundPR && launch === "auto" && action.pr_trusted_authors &&
            <Field label="Trusted PR authors for this rule">
              <BoardInput value={action.pr_trusted_authors.join(",")} onChange={e => onChange({
                ...rule, action: { ...action, pr_trusted_authors: e.target.value.split(",") },
              })} />
            </Field>}
          {promptSettings}
          <p className="note">{launch === 'auto' ? 'Starts automatically when the chat is idle.' : 'Starts after Telegram approval.'} {!needsChat && 'Uses the linked chat or creates one at launch.'} The task moves to TODO.</p>
        </>}
      </>}
    </div>}
  </Card>;
}
export function PollingRules({ value, onChange, child = false, variables = true, promptSettings, sourcePR = false, sharedPromptRule, firstPRTrust }: { value: Polling; onChange: (p: Polling) => void; child?: boolean; variables?: boolean; promptSettings?: ReactNode; sourcePR?: boolean; sharedPromptRule?: string; firstPRTrust?: boolean }) {
  const rules = value.config.rules || [];
  const update = (next: PollingRule[]) => onChange({ ...value, config: { ...value.config, rules: next } });
  return <div className="polling-rules">
    <div className="polling-rules-heading"><h3>Rules <span>{rules.length}</span></h3><Button type="button" size="s" view="flat" disabled={rules.length >= 20} onClick={() => {
      const rule = defaultRule();
      if (sourcePR) rule.config.pr_id = "{{pr_id}}";
      update([...rules, rule]);
    }}>+ Add rule</Button></div>
    {sourcePR && !rules.length && <p className="note">No polling rules.</p>}
    {rules.map((rule, i) => <RuleCard key={rule.id} rule={rule} index={i} child={child} variables={variables} promptSettings={promptSettings}
      sourcePR={sourcePR} sharedPrompt={rule.id === sharedPromptRule} firstPRTrust={firstPRTrust}
      onChange={next => update(rules.map((old, j) => j === i ? next : old))} onRemove={() => update(rules.filter((_, j) => j !== i))} />)}
  </div>;
}
