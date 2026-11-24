// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { render } from './testRender';
import { WorkflowForm } from './Workflow';
import { defaultPolling, emptyConfig, newRules } from './model';
import type { Task } from './model';
const task = (extra: Partial<Task> = {}): Task => ({ id: 'task', title: 'Review', description: '', column: 'todo', position: 1, thread_id: '', source_url: 'https://example.com/provenance', source_key: '', version: 1, config: emptyConfig(), requests: [], created_at: '', updated_at: '', ...extra });
const polling = () => ({ ...defaultPolling(), config: { ...defaultPolling().config, pr_id: '123' }, action: { type: 'resume_task' } });
afterEach(cleanup);
it('saves prompts without configuring waiting or requiring a PR', async () => {
  const t = task(); const save = vi.fn(async (input) => ({ ...t, ...input, version: 2 }));
  render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.change(screen.getByLabelText('Initial prompt'), { target: { value: 'Start here' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].config.initial_prompt).toBe('Start here');
  expect(save.mock.calls[0][0]).not.toHaveProperty('polling');
  expect(screen.queryByLabelText('PR ID')).toBeNull();
});
it('uses the configured PR target and saves config and waiting together before separate activation', async () => {
  const t = task({ thread_id: 'chat', config: { ...emptyConfig(), continuation_prompt: 'Continue' }, polling: polling() });
  const save = vi.fn(async (input) => ({ ...t, ...input, version: 2 })); const activate = vi.fn(async (saved) => ({ ...saved, version: 3, column: 'polling' as const }));
  const view = render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={activate} onLink={vi.fn()} />);
  fireEvent.change(ruleSource(), { target: { value: '456' } });
  expect(screen.getByRole('link', { name: '#456 Open PR' }).getAttribute('href')).toBe('https://a.yandex-team.ru/review/456');
  fireEvent.change(rulePrompt(), { target: { value: 'Follow up' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ expected_version: 1, polling: { config: { rules: [{ config: { pr_id: '456' }, action: { prompt: 'Follow up', column: 'todo' } }] } } });
  expect(activate).not.toHaveBeenCalled();
  view.rerender(<WorkflowForm task={await save.mock.results[0].value} busy={false} onSave={save} onActivate={activate} onLink={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: 'Activate waiting' }));
  await waitFor(() => expect(activate).toHaveBeenCalledOnce());
  expect(activate.mock.calls[0][0].version).toBe(2);
});
it('requires chat for continuation, offers attachment outside the settings form and switches to return action', async () => {
  const t = task({ polling: polling() }); const link = vi.fn(async () => ({ ...t, thread_id: 'chat', version: 2 }));
  render(<WorkflowForm task={t} busy={false} onSave={vi.fn()} onActivate={vi.fn()} onLink={link} />);
  expect((screen.getByRole('button', { name: 'Activate waiting' }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole('button', { name: 'Link chat' }));
  const chat = screen.getByLabelText('Chat ID or link');
  expect(chat.closest('form')!.parentElement!.closest('form')).toBeNull();
  fireEvent.change(chat, { target: { value: 'chat' } });
  fireEvent.click(screen.getByRole('button', { name: 'Attach chat' }));
  await waitFor(() => expect(link).toHaveBeenCalledWith('chat', 1));
  rulePrompt();
  fireEvent.click(screen.getByRole('combobox', { name: 'Prompt launch' }));
  fireEvent.click(screen.getByRole('option', { name: 'No launch' }));
  expect(screen.queryByText('Codex chat required')).toBeNull();
  expect(screen.getByRole('combobox', { name: 'After-event status' }).textContent).toContain('Inbox');
});
it('retains and fences the workflow draft after external changes', async () => {
  const t = task({ polling: polling() }); const save = vi.fn();
  const view = render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.change(ruleSource(), { target: { value: '456' } });
  view.rerender(<WorkflowForm task={{ ...t, version: 2, config: { ...t.config, initial_prompt: 'External' } }} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  expect(save).not.toHaveBeenCalled();
  expect((ruleSource() as HTMLInputElement).value).toBe('456');
  fireEvent.click(screen.getByRole('button', { name: 'Reload latest settings' }));
  expect((ruleSource() as HTMLInputElement).value).toBe('123');
});
it('saves an incomplete inactive continuation while activation stays blocked', async () => {
  const t = task({ polling: polling() }); const save = vi.fn(async (input) => ({ ...t, ...input, version: 2 }));
  render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  expect((rulePrompt() as HTMLTextAreaElement).required).toBe(false);
  fireEvent.change(ruleSource(), { target: { value: '789' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ polling: { config: { rules: [{ config: { pr_id: '789' }, action: { prompt: '' } }] } } });
  expect((screen.getByRole('button', { name: 'Activate waiting' }) as HTMLButtonElement).disabled).toBe(true);
});
it('preserves workflow drafts while attaching the required chat', async () => {
  const t = task({ polling: polling() }); const link = vi.fn(async () => ({ ...t, thread_id: 'chat', version: 2 }));
  const view = render(<WorkflowForm task={t} busy={false} onSave={vi.fn()} onActivate={vi.fn()} onLink={link} />);
  fireEvent.change(ruleSource(), { target: { value: '456' } });
  fireEvent.change(rulePrompt(), { target: { value: 'My follow up' } });
  fireEvent.click(screen.getByRole('button', { name: 'Link chat' }));
  fireEvent.change(screen.getByLabelText('Chat ID or link'), { target: { value: 'chat' } });
  fireEvent.click(screen.getByRole('button', { name: 'Attach chat' }));
  await waitFor(() => expect(link).toHaveBeenCalledOnce());
  view.rerender(<WorkflowForm task={await link.mock.results[0].value} busy={false} onSave={vi.fn()} onActivate={vi.fn()} onLink={link} />);
  expect((ruleSource() as HTMLInputElement).value).toBe('456');
  expect((rulePrompt() as HTMLTextAreaElement).value).toBe('My follow up');
  expect(screen.queryByText('Codex chat required')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Reload latest settings' })).toBeNull();
});
it('saves failed merge checks as an independent ANY condition', async () => {
  const t = task({ polling: polling() });
  const save = vi.fn(async input => ({ ...t, ...input, version: 2 }));
  render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  fireEvent.click(screen.getAllByRole('button', { description: 'Rule events' })[0]);
  fireEvent.click(screen.getByRole('button', { name: '+ OR event' }));
  fireEvent.click(screen.getByRole('combobox', { name: 'Event 3.1' }));
  fireEvent.click(screen.getByRole('option', { name: 'Required merge checks failed' }));
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].polling.config.rules[0].config.condition_groups).toContainEqual(['merge_checks_failed']);
  expect(save.mock.calls[0][0].polling.config.rules).toHaveLength(1);
});

function ruleSource() {
 const trigger=screen.getAllByRole('button',{description:'Rule source'})[0];
 if(trigger.getAttribute('aria-expanded')!=='true')fireEvent.click(trigger);
 return screen.getByLabelText('PR ID');
}
function rulePrompt() {
 const trigger=screen.getAllByRole('button',{description:'Prompt action'})[0];
 if(trigger.getAttribute('aria-expanded')!=='true')fireEvent.click(trigger);
 return screen.getByLabelText('Continuation prompt');
}

it('edits shared execution inside prompt actions and preserves hidden permissions', async () => {
  const rules = newRules();
  rules.config.rules![0].config.pr_id = '42';
  rules.config.rules![0].action = { type: 'resume_task', column: 'todo', prompt: 'Continue' };
  rules.config.rules!.push({ ...structuredClone(rules.config.rules![0]), id: 'second' });
  const execution = { ...emptyConfig().execution, approval_policy: 'untrusted', approvals_reviewer: 'user', sandbox_mode: 'read-only' };
  const t = task({ thread_id: 'chat', config: { ...emptyConfig(), execution }, polling: rules });
  const save = vi.fn(async input => ({ ...t, ...input, version: 2 }));
  render(<WorkflowForm task={t} busy={false} onSave={save} onActivate={vi.fn()} onLink={vi.fn()} />);
  expect(screen.queryByText('Execution settings for prompts')).toBeNull();
  expect(screen.queryByLabelText('Model')).toBeNull();
  rulePrompt();
  const panel = screen.getByRole('region', { name: 'Prompt action' });
  expect(within(panel).getByText('Execution settings')).toBeTruthy();
  expect(screen.queryByText('Permissions')).toBeNull();
  for (const label of ['Approval policy', 'Approval reviewer', 'Sandbox']) expect(screen.queryByLabelText(label)).toBeNull();
  fireEvent.click(within(panel).getByRole('button', { name: 'Execution settings' }));
  fireEvent.change(within(panel).getByLabelText('Model'), { target: { value: 'chosen-model' } });
  fireEvent.click(within(panel).getByRole('combobox', { name: 'Reasoning' }));
  fireEvent.click(screen.getByRole('option', { name: 'high' }));
  fireEvent.click(within(panel).getByRole('button', { name: 'Done' }));
  fireEvent.click(screen.getAllByRole('button', { description: 'Prompt action' })[1]);
  expect((screen.getByLabelText('Model') as HTMLInputElement).value).toBe('chosen-model');
  fireEvent.click(screen.getByRole('combobox', { name: 'Prompt launch' }));
  fireEvent.click(screen.getByRole('option', { name: 'No launch' }));
  expect(screen.queryByLabelText('Model')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].config.execution).toEqual({ ...execution, model: 'chosen-model', reasoning_effort: 'high' });
});

it('keeps the chat dialog draft when a refresh supplies another chat', () => {
  const t = task({ polling: polling() });
  const props = { busy: false, onSave: vi.fn(), onActivate: vi.fn(), onLink: vi.fn() };
  const view = render(<WorkflowForm task={t} {...props} />);
  fireEvent.click(screen.getByRole('button', { name: 'Link chat' }));
  const input = screen.getByRole<HTMLInputElement>('textbox', { name: 'Chat ID or link' });
  fireEvent.change(input, { target: { value: 'my-draft' } });
  view.rerender(<WorkflowForm task={{ ...t, thread_id: 'another-chat', version: 2 }} {...props} />);
  expect(input.value).toBe('my-draft');
  fireEvent.click(screen.getByRole('button', { name: 'Attach chat' }));
  expect(props.onLink).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Reload latest chat' }));
  expect(input.value).toBe('another-chat');
});
