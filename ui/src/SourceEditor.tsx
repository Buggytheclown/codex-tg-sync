import { Button, Card, Checkbox, Disclosure, Label } from "@gravity-ui/uikit";
import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, KeyboardEvent, MouseEvent } from "react";
import type { Definition, Polling, Task } from "./model";
import { defaultPolling, emptyConfig, pollingProblem, asRules } from "./model";
import { ExecutionSettingsSection, Field, SourceFields } from "./forms";
import { PollingDiagnostics } from "./PollingDiagnostics";
import { PollingRules } from "./PollingRules";
import { EventGroups, EventSummary } from "./EventGroups";
import { BoardInput, BoardSelect, BoardTextArea, Feedback } from "./controls";

type Panel = 'source' | 'events' | 'template' | 'run';
const launchLabels = { none: 'No launch', manual: 'ТГ аппрув + промпт', trusted_authors: 'Automatic · trusted PR authors', auto: 'Автозапуск + промпт' };
const creationOptions = [
  { value: "polling", label: "Create in Polling" },
  { value: "launch", label: "Create in TODO and request launch" },
  { value: "create", label: "Create without launch" },
] as const;

const parseAuthors = (value: string) => value.split(",").map(login => login.trim()).filter(Boolean);


function childWaiting(type: string): Polling {
  return {
    ...defaultPolling(),
    config: {
      complete_on_merge: type !== "cron",
      pr_id: type === "cron" ? "" : "{{pr_id}}",
      author: type === "cron" ? "" : "{{author}}",
      condition_groups: type === "pr_changes_source" ? [["all_resolved"], ["request_changes"]] : [["new_commit"], ["all_answered"]],
      interval_seconds: 60,
    },
    action: { type: "resume_task" },
  };
}
export function SourceEditor({
  task,
  busy,
  onSave,
  onToggle,
}: {
  task?: Task;
  busy: boolean;
  onSave: (
    polling: Polling,
    enabled: boolean,
    version: number,
    name: string,
  ) => Promise<Task>;
  onToggle?: (enabled: boolean, version: number) => Promise<Task>;
}) {
  const [panel, setPanel] = useState<Panel | null>(task ? null : 'template');
  const trigger = useRef<HTMLButtonElement | null>(null);
  const editorID = useId();
  const toggle = (next: Panel, event: MouseEvent<HTMLButtonElement>) => {
    trigger.current = event.currentTarget;
    setPanel(current => current === next ? null : next);
  };
  const close = () => { setPanel(null); trigger.current?.focus(); };
  const escapePanel = (event: KeyboardEvent<HTMLElement>) => {
    if (!panel || event.key !== 'Escape' || event.defaultPrevented || event.nativeEvent.isComposing) return;
    if (event.target instanceof Element && event.target.closest(".board-select-popup")) return;
    if (event.target instanceof Element && event.target.closest('[role="combobox"][aria-expanded="true"]')) {
      event.stopPropagation();
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    close();
  };
  const initial = task?.polling || defaultPolling("pr_review_source");
  const [polling, setPolling] = useState<Polling>({ ...initial, action: { ...initial.action, column: initial.action.column || (initial.action.initial_launch?.mode === "none" ? "inbox" : "todo") } });
  const [definition, setDefinition] = useState<Definition>(
    initial.action.child_definition || {
      title: "",
      description: "",
      config: emptyConfig(),
    },
  );
  const [enabled, setEnabled] = useState(task?.column === "polling");
  const [name, setName] = useState(task?.title || "");
  const [version, setVersion] = useState(task?.version || 0);
  const [repeat, setRepeat] = useState(
    !!initial.action.child_definition?.polling,
  );
  const [waiting, setWaiting] = useState(
    asRules(initial.action.child_definition?.polling || childWaiting(initial.type), initial.action.child_definition?.config.continuation_prompt || ""),
  );
  const [waitingConfigured, setWaitingConfigured] = useState(
    !!initial.action.child_definition?.polling,
  );
  const [feedback, setFeedback] = useState<{ text: string; role: "alert" | "status" }>();
  const fail = (text: string) => setFeedback({ text, role: "alert" });
  const report = (text: string) => setFeedback({ text, role: "status" });
  const [trustedAuthors, setTrustedAuthors] = useState(
    (initial.action.initial_launch?.authors || []).join(", "),
  );
  const [pollingAuthors, setPollingAuthors] = useState((initial.action.pr_trusted_authors || []).join(", "));
  const [baseline, setBaseline] = useState(initial);
  const [saving, setSaving] = useState(false);
  const submitting = useRef(false);
  const busyNow = busy || saving;
  const stale = !!task && task.version > version;
  const editable = (p: Polling) => JSON.stringify({ type: p.type, mode: p.mode, config: p.config, action: p.action });
  useEffect(() => {
    if (task && task.version > version && editable(task.polling!) === editable(baseline)) { setVersion(task.version); setBaseline(task.polling!); }
  }, [task, version, baseline]);
  const config = definition.config;
  const managed = !!polling.config.on_discovery;
  const feedbackSection = managed && polling.type === "pr_changes_source";
  const feedbackRule = feedbackSection && repeat ? waiting.config.rules?.find(rule => rule.id === "feedback" && rule.type === "pr_wait") : undefined;
  const reviewSection = managed && polling.type === "pr_review_source";
  const creation = polling.config.on_discovery === "wait_for_event" ? "polling"
    : polling.action.initial_launch?.mode === "none" ? "create" : "launch";
  const sharedFix = feedbackSection && (creation === "launch" || feedbackRule?.action.type === "resume_task");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busyNow || submitting.current) return;
    if (stale) { fail("Reload latest source before saving. Your draft has been preserved."); return; }
    const savedWaiting: Polling = !managed ? waiting : {
      ...waiting, config: {
        ...waiting.config, rules: waiting.config.rules?.map(rule => ({
          ...rule,
          action: {
            ...rule.action,
            ...(rule.id === feedbackRule?.id && rule.action.type === "resume_task" ? { prompt: config.initial_prompt } : {}),
            ...(rule.action.pr_trusted_authors ? { pr_trusted_authors: rule.action.pr_trusted_authors.map(login => login.trim()).filter(Boolean) } : {}),
          },
        })),
      },
    };
    const next: Polling = {
      ...polling,
      mode: "repeat",
      action: {
        type: "create_task",
        column: polling.action.column || (polling.action.initial_launch?.mode === "none" ? "inbox" : "todo"),
        initial_launch: polling.action.initial_launch?.mode === "trusted_authors" ||
          (reviewSection && polling.action.initial_launch?.mode === "auto")
            ? { mode: "trusted_authors", authors: parseAuthors(trustedAuthors) }
            : polling.action.initial_launch || { mode: "manual" },
        ...(reviewSection ? { pr_trusted_authors: parseAuthors(pollingAuthors) } : {}),
        child_definition: {
          ...definition,
          card_type: polling.type === "cron" ? "schedule" : "pr",
          polling: repeat ? savedWaiting : undefined,
        },
      },
    };
    const problem = pollingProblem(next);
    if (problem) {
      if (!definition.title.trim()) setPanel('template');
      else if (polling.action.initial_launch?.mode !== 'none' && !config.initial_prompt.trim()) setPanel('run');
      fail(problem);
      return;
    }
    setSaving(true); submitting.current = true;
    try {
      const saved = await onSave(next, enabled, version, name);
      const savedVersion = saved.version;
      if (savedVersion > version + 1 && editable(saved.polling!) !== editable(next)) {
        setVersion(version + 1); setBaseline(next);
        fail("This source changed after saving. Reload latest source before saving again.");
      } else {
        setVersion(savedVersion); setBaseline(saved.polling!);
        const authoritative = saved.polling!;
        const savedDefinition = authoritative.action.child_definition!;
        const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
        setPolling(current => same(current, polling) ? authoritative : current);
        setDefinition(current => ({
          ...savedDefinition,
          title: current.title === definition.title ? savedDefinition.title : current.title,
          description: current.description === definition.description ? savedDefinition.description : current.description,
          config: {
            initial_prompt: current.config.initial_prompt === config.initial_prompt ? savedDefinition.config.initial_prompt : current.config.initial_prompt,
            continuation_prompt: current.config.continuation_prompt === config.continuation_prompt ? savedDefinition.config.continuation_prompt : current.config.continuation_prompt,
            execution: Object.fromEntries(Object.entries(current.config.execution).map(([key, value]) => [key,
              value === config.execution[key as keyof typeof config.execution] ? savedDefinition.config.execution[key as keyof typeof config.execution] : value,
            ])) as typeof config.execution,
          },
        }));
        if (savedDefinition.polling) setWaiting(current => same(current, waiting) ? savedDefinition.polling! : current);
        setTrustedAuthors(current => current === trustedAuthors ? (authoritative.action.initial_launch?.authors || []).join(", ") : current);
        setPollingAuthors(current => current === pollingAuthors ? (authoritative.action.pr_trusted_authors || []).join(", ") : current);
        report("Source saved. Changes apply to future tasks.");
      }
    } catch (err) {
      fail((err as Error).message);
    } finally { setSaving(false); submitting.current = false; }
  };
  const executionSettings = <ExecutionSettingsSection value={config.execution}
    onChange={execution => setDefinition({ ...definition, config: { ...config, execution } })}>
    <p className="note">Shared by the new task’s initial and continuation prompts.</p>
  </ExecutionSettingsSection>;
  const launch = polling.action.initial_launch?.mode || 'manual';
  const column = launch === 'none' ? polling.action.column === 'done' ? 'done' : 'inbox' : 'todo';
  const setLaunch = (mode: keyof typeof launchLabels) => setPolling({ ...polling, action: {
    ...polling.action, column: mode === 'none' ? column === 'done' ? 'done' : 'inbox' : 'todo',
    initial_launch: { mode, authors: polling.action.initial_launch?.authors || [] },
  } });
  const setColumn = (next: 'inbox' | 'todo' | 'done') => setPolling({ ...polling, action: {
    ...polling.action, column: next, initial_launch: { ...polling.action.initial_launch,
      mode: next === 'todo' ? launch === 'none' ? 'manual' : launch : 'none',
    },
  } });
  const eventConfig = { ...polling.config, condition_groups: polling.config.condition_groups || (polling.config.check_merge_failures ? [['request_changes'], ['merge_checks_failed']] : [['request_changes']]) };
  const setFeedbackEvents = (config: Polling["config"]) => setPolling({
    ...polling, config: { ...config, check_merge_failures: undefined },
  });
  const setCreation = (next: typeof creation) => {
    setPanel(current => current === "run" ? null : current);
    setPolling({
      ...polling,
      config: { ...polling.config, on_discovery: next === "polling" ? "wait_for_event" : "immediate" },
      action: next === "polling" ? polling.action : {
        ...polling.action,
        column: next === "launch" ? "todo" : column === "done" ? "done" : "inbox",
        initial_launch: next === "launch" && launch !== "none"
          ? polling.action.initial_launch
          : { mode: next === "launch" ? "manual" : "none", authors: polling.action.initial_launch?.authors },
      },
    });
  };
  const creationPolicy = reviewSection && launch === "auto" ? "trusted_authors" : launch;
  const launchDisplay = creationPolicy === "manual" ? "Start in Telegram" : launchLabels[creationPolicy];
  const taskTemplate = <>
    <Field label="Task title"><BoardInput required value={definition.title} onChange={e => setDefinition({ ...definition, title: e.target.value })} placeholder="Review PR {{pr_id}}" /></Field>
    <Field label="Description"><BoardTextArea rows={2} value={definition.description} onChange={e => setDefinition({ ...definition, description: e.target.value })} /></Field>
  </>;
  const panelTitles = { source: 'Source and check frequency', events: 'Source events', template: 'Task template', run: 'Initial prompt action' };
  return (
    <form className="source-editor workflow-editor" onSubmit={(e) => void submit(e)}>
      {!task && <Field label="Source name"><BoardInput required value={name} onChange={e => setName(e.target.value)} placeholder="PR source" /></Field>}
      {task ? <div className="source-state"><Label size="s" theme={task.column === "polling" ? "success" : "normal"}>{task.column === 'polling' ? 'Source enabled' : 'Source paused'}</Label>
        <Button type="button" disabled={busyNow || stale || !onToggle} onClick={async () => {
          try {
            const saved = await onToggle!(!(task.column === 'polling'), version);
            if (editable(saved.polling!) !== editable(baseline)) {
              setVersion(version + 1); setBaseline(saved.polling!);
              fail('This source changed. Reload latest source before saving again.'); return;
            }
            setVersion(saved.version);
            report(task.column === 'polling' ? 'Source paused.' : 'Source enabled.');
          } catch (err) { fail((err as Error).message); }
        }}>{task.column === 'polling' ? 'Pause source' : 'Enable source'}</Button>
      </div> : <Checkbox className="check-line" checked={enabled} onUpdate={setEnabled}>Source enabled</Checkbox>}
      {managed && <>
        <Card view="outlined" role="region" className="polling-rule source-workflow-card" aria-label="Create PR card" onKeyDown={escapePanel}>
          <div className="rule-card-heading"><h3>Create PR card</h3></div>
          <div className="rule-card-body">
            <div className="rule-card-row"><span className="rule-row-label">When</span><div className="rule-blocks">
              <strong>PR appears</strong><span className="source-card-hint">{feedbackSection ? "Published PR you authored" : "Published PR assigned to you"}</span>
            </div></div>
            <div className="rule-card-row">
              <span className="rule-row-label">Then</span>
              <div className="rule-blocks">
                <BoardSelect label="Action when PR appears" value={creation} options={creationOptions} onChange={setCreation}
                  selectedText={creation === "launch" && polling.action.column && polling.action.column !== "todo"
                    ? `Create in ${polling.action.column === "done" ? "Done" : "Inbox"} and request launch` : undefined} />
                {creation === "create" && <BoardSelect label="New card column" value={column === "done" ? "done" : "inbox"}
                  options={[{ value: "inbox", label: "Inbox" }, { value: "done", label: "Done" }]} onChange={setColumn} />}
                {creation === "launch" && <Button type="button" view="outlined" size="s" className="rule-block"
                  aria-expanded={panel === "run"} aria-controls={panel === "run" ? editorID : undefined}
                  onClick={e => toggle("run", e)}>{launchDisplay}<span className="rule-chevron" aria-hidden="true">⌄</span></Button>}
                <Button type="button" view="outlined" size="s" className="rule-block" aria-expanded={panel === "template"}
                  aria-controls={panel === "template" ? editorID : undefined} onClick={e => toggle("template", e)}>Task template</Button>
              </div>
              {creation === "launch" && (creationPolicy === "trusted_authors" || feedbackSection) &&
                <div className="rule-card-notes">
                  {creationPolicy === "trusted_authors" && <p className="note">Other authors require Start in Telegram.</p>}
                  {feedbackSection && <p className="note">Uses Fix prompt.</p>}
                </div>}
            </div>
          </div>
          {panel === "template" && <div id={editorID} className="rule-editor">{taskTemplate}</div>}
          {panel === "run" && creation === "launch" && <div id={editorID} className="rule-editor">
            <Field label="Launch when PR appears"><BoardSelect label="Launch when PR appears" value={creationPolicy}
              options={[
                { value: "manual", label: "Start in Telegram" },
                { value: "trusted_authors", label: "Automatic · trusted PR authors" },
                ...(feedbackSection ? [{ value: "auto" as const, label: "Automatic" }] : []),
              ]} onChange={setLaunch} /></Field>
            {creationPolicy === "trusted_authors" && <Field label="Trusted PR authors at creation">
              <BoardInput value={trustedAuthors} onChange={e => setTrustedAuthors(e.target.value)} />
            </Field>}
            {reviewSection && <Field label="Initial review prompt">
              <BoardTextArea rows={3} value={config.initial_prompt} onChange={e => setDefinition({ ...definition, config: { ...config, initial_prompt: e.target.value } })} />
            </Field>}
          </div>}
        </Card>
        <div className="source-child-rules">
          <div className="source-child-heading"><h3>Card polling</h3></div>
          <p className="note">Rules run while the card is in Polling.</p>
          <PollingRules child sourcePR value={repeat ? waiting : { ...waiting, config: { ...waiting.config, rules: [] } }}
            sharedPromptRule={feedbackRule?.id} firstPRTrust={reviewSection ? !!parseAuthors(pollingAuthors).length : undefined}
            onChange={next => { setWaiting(next); setRepeat(!!next.config.rules?.length); }} />
          {reviewSection && repeat && waiting.config.rules?.some(rule => rule.type === "pr_wait" && rule.action.auto_start) &&
            <Field label="Trusted PR authors for the first PR event" hint="Other authors require Start in Telegram.">
              <BoardInput value={pollingAuthors} onChange={e => setPollingAuthors(e.target.value)} />
            </Field>}
        </div>
        {sharedFix && <Field label="Fix prompt">
          <BoardTextArea rows={3} value={config.initial_prompt} onChange={e => setDefinition({ ...definition, config: { ...config, initial_prompt: e.target.value } })} />
        </Field>}
        {executionSettings}
      </>}
      {!managed && <>
      <Card view="outlined" role="region" className="polling-rule source-workflow-card" aria-label="Source workflow" onKeyDown={escapePanel}>
        <div className="rule-card-heading"><h3>Source</h3><span className="source-card-hint">Continuous polling</span></div>
        <div className="rule-card-body">
          <div className="rule-card-row"><span className="rule-row-label">When</span><div className="rule-blocks">
            <Button type="button" view="outlined" size="s" className="rule-block" title="Source settings" selected={panel === 'source'} aria-expanded={panel === 'source'} aria-controls={panel === 'source' ? editorID : undefined} onClick={e => toggle('source', e)}>{polling.type === 'cron' ? 'Cron' : 'Arcanum PR'}<span className="rule-chevron" aria-hidden="true">⌄</span></Button>
            {polling.type === 'pr_changes_source' ? <EventSummary label="Source events" groups={eventConfig.condition_groups || []} expanded={panel === 'events'} controls={editorID} onClick={e => toggle('events', e)} />
              : <Button type="button" view="outlined" size="s" className="rule-block" title="Source events" selected={panel === 'events'} aria-expanded={panel === 'events'} aria-controls={panel === 'events' ? editorID : undefined} onClick={e => toggle('events', e)}>{polling.type === 'cron' ? 'Scheduled time reached' : 'Assigned as reviewer'}</Button>}
          </div></div>
          <div className="rule-card-row"><span className="rule-row-label">Then</span><div className="rule-blocks">
            <Button type="button" view="outlined" size="s" className="rule-block" title="Task template" selected={panel === 'template'} aria-expanded={panel === 'template'} aria-controls={panel === 'template' ? editorID : undefined} onClick={e => toggle('template', e)}>Create task<span className="rule-chevron" aria-hidden="true">⌄</span></Button>
            <BoardSelect className="rule-target" label="New task status" value={column} options={[{ value: 'inbox', label: 'Inbox' }, { value: 'todo', label: 'TODO' }, { value: 'done', label: 'Done' }]} onChange={setColumn} />
            <Button type="button" view="outlined" size="s" className="rule-block" title="Initial prompt action" selected={panel === 'run'} aria-expanded={panel === 'run'} aria-controls={panel === 'run' ? editorID : undefined} onClick={e => toggle('run', e)}>{launchLabels[launch]}<span className="rule-chevron" aria-hidden="true">⌄</span></Button>
          </div></div>
        </div>
        {panel && <div id={editorID} className="rule-editor" role="region" aria-label={panelTitles[panel]}>
          <div className="rule-editor-heading"><strong>{panelTitles[panel]}</strong><Button type="button" size="s" view="flat" onClick={close}>Done</Button></div>
          {panel === 'source' && <SourceFields value={polling} onChange={setPolling} />}
          {panel === 'events' && (polling.type === 'pr_changes_source'
            ? <EventGroups allowed={{ request_changes: 'Request changes', merge_checks_failed: 'Required merge checks failed' }} config={eventConfig} onChange={setFeedbackEvents} />
            : <><p className="note">{polling.type === 'cron' ? 'Creates a task when the scheduled time is reached.' : 'Creates a task when you are assigned as reviewer.'}</p><Button type="button" onClick={() => setPanel('source')}>Edit source settings</Button></>)}
          {panel === 'template' && <>
            <Field label="Task title" hint="Prefixed by source name; schedules include the scheduled time."><BoardInput required value={definition.title} onChange={e => setDefinition({ ...definition, title: e.target.value })} placeholder="Review PR {{pr_id}}" /></Field>
            <Field label="Description"><BoardTextArea rows={2} value={definition.description} onChange={e => setDefinition({ ...definition, description: e.target.value })} /></Field>
          </>}
          {panel === 'run' && <>
            <BoardSelect label="Initial launch" value={launch} options={Object.entries(launchLabels).filter(([key]) => polling.type !== 'cron' || key !== 'trusted_authors' ).map(([value, label]) => ({ value: value as keyof typeof launchLabels, label }))} onChange={setLaunch} />
            {launch !== 'none' && <>
              <Field label="Initial prompt"><BoardTextArea rows={3} value={config.initial_prompt} onChange={e => setDefinition({ ...definition, config: { ...config, initial_prompt: e.target.value } })} placeholder="What should Codex do?" /></Field>
              {launch === 'trusted_authors' && <Field label="Trusted PR authors" hint="Comma-separated Arcanum logins. Other authors require Telegram Start."><BoardInput value={trustedAuthors} onChange={e => setTrustedAuthors(e.target.value)} /></Field>}
              {executionSettings}
              <Disclosure className="form-section" summary="Prompt variables"><p className="note section-content">PR: {"{{pr_title}}, {{pr_id}}, {{pr_url}}, {{author}}, {{login}}"}. Schedule: {"{{date}}, {{scheduled_at}}"}.</p></Disclosure>
            </>}
          </>}
        </div>}
      </Card>
      <p className="note source-continuous-note">The source keeps creating tasks. Each child’s rules choose how to continue its chat.</p>
      <div className="source-child-heading"><h3>In new tasks</h3><Checkbox className="check-line" checked={repeat} onUpdate={checked => {
        setRepeat(checked);
        if (checked && !waitingConfigured) { setWaiting(asRules(childWaiting(polling.type), config.continuation_prompt)); setWaitingConfigured(true); }
      }}>Copy waiting rules</Checkbox></div>
      {repeat && <div className="source-child-rules">
        {polling.type === 'cron' && <p className="note">For scheduled repeat work, choose an explicit numeric PR ID. PR placeholders are unavailable.</p>}
        <PollingRules child variables={polling.type !== 'cron'} value={waiting} onChange={setWaiting} promptSettings={executionSettings} />
        <p className="note">Copied. Activate manually later.</p>
      </div>}
      </>}
      {task && <Disclosure className="form-section" summary="Polling status"><PollingDiagnostics task={task} /></Disclosure>}
      {feedback && <Feedback role={feedback.role} className={feedback.role === "alert" ? "error-note" : "info-note"}>{feedback.text}</Feedback>}
      {stale && <Feedback role="status" theme="warning" className="readiness-notice" actions={<Button type="button" disabled={busyNow} onClick={() => {
        const latest = task!.polling!; const child = latest.action.child_definition!;
        setPolling(latest); setBaseline(latest); setDefinition(child); setWaiting(asRules(child.polling || childWaiting(latest.type), child.config.continuation_prompt));
        setRepeat(!!child.polling); setWaitingConfigured(!!child.polling); setTrustedAuthors((latest.action.initial_launch?.authors || []).join(", ")); setPollingAuthors((latest.action.pr_trusted_authors || []).join(", ")); setVersion(task!.version); setFeedback(undefined);
      }}>Reload latest source</Button>}>This source changed. Your draft has been preserved.</Feedback>}
      <div className="source-footer workflow-footer"><p className="future-notice">Changes apply only to future tasks</p>
      <Button view="action" type="submit" disabled={busyNow}>
        {task ? "Save source" : "Create source"}
      </Button></div>
    </form>
  );
}
