// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { render } from './testRender';
import { SourceEditor } from './SourceEditor';
import { defaultPolling, emptyConfig } from './model';
import type { Polling, Task } from './model';

afterEach(cleanup);
function source(type = 'pr_changes_source'): Task {
  const polling = defaultPolling(type);
  polling.action.child_definition = { title: 'Fix {{pr_title}}', description: 'Keep description', config: { ...emptyConfig(), initial_prompt: 'Fix the feedback' } };
  return { id: 'source', title: 'PR fixes', description: '', column: 'polling', position: 1, thread_id: '', source_url: '', source_key: '', version: 3, config: emptyConfig(), requests: [], created_at: '', updated_at: '', polling };
}
function panel(description: string) {
  const trigger = screen.getAllByRole('button', { description })[0];
  if (trigger.getAttribute('aria-expanded') !== 'true') fireEvent.click(trigger);
}
function choose(label: string, option: string) {
  fireEvent.click(screen.getByRole('combobox', { name: label }));
  fireEvent.click(screen.getByRole('option', { name: option }));
}
it('separates Arcanum PR, explicit events, template, status and prompt controls', async () => {
  const t = source(); t.polling!.config.check_merge_failures = true;
  const save = vi.fn(async (polling: Polling) => ({ ...t, polling, version: 4 }));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  expect(screen.queryByText('Workflow steps')).toBeNull();
  expect(screen.getByRole('button', { description: 'Source settings' }).textContent).toContain('Arcanum PR');
  expect(screen.getByRole('button', { name: 'Request changes', description: 'Source events' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Merge checks failed', description: 'Source events' })).toBeTruthy();
  expect(screen.queryByLabelText('Initial prompt')).toBeNull();
  panel('Source settings');
  expect(screen.getByText(/PR status: 30 seconds/)).toBeTruthy();
  expect(screen.queryByLabelText('Check every · seconds')).toBeNull();
  panel('Source events');
  fireEvent.click(screen.getAllByRole('button', { name: '+ AND' })[0]);
  choose('Event 1.2', 'Required merge checks failed');
  fireEvent.click(screen.getByRole('button', { name: 'Remove event 2.1' }));
  panel('Task template');
  fireEvent.change(screen.getByLabelText('Task title'), { target: { value: 'Updated {{pr_title}}' } });
  panel('Initial prompt action');
  const launch = screen.getByRole('region', { name: 'Initial prompt action' });
  expect(within(launch).getByText('Execution settings')).toBeTruthy();
  expect(screen.queryByText('Permissions')).toBeNull();
  fireEvent.change(screen.getByLabelText('Initial prompt'), { target: { value: 'Updated instruction' } });
  fireEvent.click(within(launch).getByRole('button', { name: 'Execution settings' }));
  fireEvent.change(screen.getByLabelText('Model'), { target: { value: 'chosen-model' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ type: 'pr_changes_source', config: { interval_seconds: 60, condition_groups: [['request_changes', 'merge_checks_failed']] }, action: { column: 'todo', initial_launch: { mode: 'manual' }, child_definition: { title: 'Updated {{pr_title}}', description: 'Keep description', config: { initial_prompt: 'Updated instruction', execution: { model: 'chosen-model', approval_policy: 'on-request' } } } } });
  expect(save.mock.calls[0][0].config.check_merge_failures).toBeUndefined();
});
it('keeps destinations and launch modes valid while retaining drafts', async () => {
  const t = source(); const save = vi.fn(async (polling: Polling) => ({ ...t, polling, version: 4 }));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  panel('Initial prompt action');
  choose('Initial launch', 'Automatic · trusted PR authors');
  fireEvent.change(screen.getByLabelText('Trusted PR authors'), { target: { value: 'alice, bob' } });
  choose('New task status', 'Done');
  expect(screen.queryByLabelText('Initial prompt')).toBeNull();
  choose('Initial launch', 'ТГ аппрув + промпт');
  expect((screen.getByLabelText('Initial prompt') as HTMLTextAreaElement).value).toBe('Fix the feedback');
  expect(screen.getByRole('combobox', { name: 'New task status' }).textContent).toContain('TODO');
  choose('Initial launch', 'No launch');
  expect(screen.getByRole('combobox', { name: 'New task status' }).textContent).toContain('Inbox');
  choose('New task status', 'Done');
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].action).toMatchObject({ column: 'done', initial_launch: { mode: 'none' }, child_definition: { config: { initial_prompt: 'Fix the feedback' } } });
});
it('preserves the exact legacy feedback setting until event edits', async () => {
  const t = source(); const save = vi.fn(async (polling: Polling) => ({ ...t, polling, version: 4 }));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  expect(screen.getAllByRole('button', { description: 'Source events' }).map(b => b.textContent)).toEqual(['Request changes']);
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].config).toEqual(t.polling!.config);
});
it('selects PR scope separately and preserves the template when switching to Cron', async () => {
  const t = source('pr_review_source');
  t.polling!.action.initial_launch = { mode: 'trusted_authors', authors: ['alice'] };
  const save = vi.fn(async (polling: Polling) => ({ ...t, polling, version: 4 }));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  expect(screen.getByRole('button', { description: 'Source events' }).textContent).toBe('Assigned as reviewer');
  panel('Source settings');
  choose('PR selection', 'PRs I authored');
  expect(screen.getByRole('button', { description: 'Source events' }).textContent).toBe('Request changes');
  choose('Event source', 'Cron schedule');
  fireEvent.change(screen.getByRole('textbox', { name: 'Cron schedule' }), { target: { value: '0 10 * * 2' } });
  expect(screen.getByRole('button', { description: 'Source events' }).textContent).toContain('Scheduled time');
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ type: 'cron', config: { cron: '0 10 * * 2' }, action: { initial_launch: { mode: 'manual' }, child_definition: { title: 'Fix {{pr_title}}', config: { initial_prompt: 'Fix the feedback' } } } });
});
it('closes the source menu and settings locally, restoring trigger focus', () => {
  render(<SourceEditor task={source()} busy={false} onSave={vi.fn()} />);
  const bubbled = vi.fn(); window.addEventListener('keydown', bubbled);
  const trigger = screen.getByRole('button', { description: 'Source settings' }); panel('Source settings');
  const select = screen.getByRole('combobox', { name: 'Event source' });
  fireEvent.click(select); fireEvent.keyDown(select, { key: 'Escape' });
  expect(screen.queryByText(/PR status: 30 seconds/)).toBeTruthy();
  fireEvent.keyDown(select, { key: 'Escape' });
  expect(screen.queryByText(/PR status: 30 seconds/)).toBeNull();
  expect(document.activeElement).toBe(trigger); expect(bubbled).not.toHaveBeenCalled();
  window.removeEventListener('keydown', bubbled);
});
it('opens missing template and prompt fields when saving a new source', () => {
  const save = vi.fn(); render(<SourceEditor busy={false} onSave={save} />);
  fireEvent.change(screen.getByLabelText('Source name'), { target: { value: 'Reviews' } });
  fireEvent.submit(document.querySelector('form')!);
  expect(screen.getByLabelText('Task title')).toBeTruthy();
  fireEvent.change(screen.getByLabelText('Task title'), { target: { value: 'Review {{pr_id}}' } });
  fireEvent.submit(document.querySelector('form')!);
  expect(screen.getByLabelText('Initial prompt')).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
});

it('preserves a failed source draft across panel switches and retries only on save', async () => {
  const t = source();
  const save = vi.fn(async (polling: Polling) => ({ ...t, polling, version: 4 }));
  save.mockRejectedValueOnce(new Error('Temporary failure'));
  render(<SourceEditor task={t} busy={false} onSave={save} />);
  panel('Initial prompt action');
  fireEvent.change(screen.getByLabelText('Initial prompt'), { target: { value: 'Keep failed draft' } });
  expect(save).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await screen.findByText('Temporary failure');
  panel('Task template'); panel('Initial prompt action');
  expect((screen.getByLabelText('Initial prompt') as HTMLTextAreaElement).value).toBe('Keep failed draft');
  fireEvent.click(screen.getByRole('button', { name: 'Save source' }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(save.mock.calls[1][0].action.child_definition!.config.initial_prompt).toBe('Keep failed draft');
});

it.each([
  ['pr_review_source', 'Other authors require Start in Telegram.'],
  ['pr_changes_source', 'Uses Fix prompt.'],
])('keeps the %s launch hint with its creation actions', (type, hint) => {
  const task = source(type);
  task.polling!.config.on_discovery = 'immediate';
  task.polling!.action.initial_launch = type === 'pr_review_source'
    ? { mode: 'trusted_authors', authors: ['reviewer'] } : { mode: 'manual' };
  render(<SourceEditor task={task} busy={false} onSave={vi.fn()} />);
  const card = within(screen.getByRole('region', { name: 'Create PR card' }));
  const action = card.getByRole('combobox', { name: 'Action when PR appears' });
  expect(action.closest('.rule-card-row')?.contains(card.getByText(hint))).toBe(true);
});

it('closes only the creation subpanel on Escape and restores its trigger', () => {
  const t = source('pr_review_source');
  t.polling!.config.on_discovery = "immediate";
  render(<SourceEditor task={t} busy={false} onSave={vi.fn()} />);
  const bubbled = vi.fn();
  window.addEventListener('keydown', bubbled);
  try {
    const template = screen.getByRole('button', { name: 'Task template' });
    fireEvent.click(template);
    const title = screen.getByLabelText('Task title');
    fireEvent.change(title, { target: { value: 'Draft title' } });
    fireEvent.keyDown(title, { key: 'Escape' });
    expect(screen.queryByLabelText('Task title')).toBeNull();
    expect(document.activeElement).toBe(template);
    expect(bubbled).not.toHaveBeenCalled();

    fireEvent.click(template);
    expect((screen.getByLabelText('Task title') as HTMLInputElement).value).toBe('Draft title');
    const launch = screen.getByRole('button', { name: /Start in Telegram/ });
    fireEvent.click(launch);
    fireEvent.keyDown(screen.getByLabelText('Initial review prompt'), { key: 'Escape' });
    expect(document.activeElement).toBe(launch);
    expect(bubbled).not.toHaveBeenCalled();
    fireEvent.keyDown(launch, { key: 'Escape' });
    expect(bubbled).toHaveBeenCalledOnce();
  } finally {
    window.removeEventListener('keydown', bubbled);
  }
});
