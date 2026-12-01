import { expect, screen, waitFor, within } from "storybook/test";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { App } from "./App";
import { createBoardSession, loadMockNetwork, setBoardStorySelection } from "./storybook/mockNetwork";
import type { BoardOptions } from "./storybook/mockNetwork";

const meta = {
  title: "Board/Task board",
  component: App,
  tags: ["!autodocs"],
  parameters: { layout: "fullscreen", controls: { disable: true } },
  render: (args, { loaded }) => {
    const { session } = loaded as { session: ReturnType<typeof createBoardSession> };
    return <App {...args} key={session.id} getViewStorage={session.getViewStorage} />;
  },
  loaders: [async context => {
    const session = createBoardSession(context.parameters.board as BoardOptions | undefined ?? {});
    const network = await loadMockNetwork({ ...context, parameters: { ...context.parameters, msw: session.handlers } });
    return { session, ...network };
  }],
  beforeEach({ loaded }) {
    const { session } = loaded as { session: ReturnType<typeof createBoardSession> };
    const restore = setBoardStorySelection(session.selectedID);
    return () => {
      session.stop();
      loaded.releaseNetwork();
      restore();
    };
  },
} satisfies Meta<typeof App>;

export default meta;
type Story = StoryObj<typeof App>;

/** Use the real board to compare the section headings, PR lanes and task rows. Expand or collapse a lane and use Done to open the archive. See ui/src/App.tsx. */
export const WithDetails: Story = {};

export const ConfigurePRAutomation: Story = {
  parameters: { board: { prSections: true, details: "empty" } },
  play: async ({ canvas, userEvent }) => {
    for (const [section, name, from, to] of [
      ["Outgoing", "Configure PR feedback", "Create in Polling", "Create in TODO and request launch"],
      ["Assigned", "Configure PR review", "Create in TODO and request launch", "Create in Polling"],
    ]) {
      const region = within(await canvas.findByRole("region", { name: section }));
      const toggle = region.getByRole("button", { name: section });
      await userEvent.click(toggle);
      await expect(toggle).toHaveAttribute("aria-expanded", "false");
      const gear = await region.findByRole("button", { name });
      gear.focus();
      await userEvent.keyboard("{Enter}");
      const timing = await canvas.findByRole("combobox", { name: "Action when PR appears" });
      await expect(timing).toHaveTextContent(from);
      if (section === "Assigned") {
        await expect(canvas.getByText("Other authors require Start in Telegram.")).toBeVisible();
      }
      await expect(toggle).toHaveAttribute("aria-expanded", "false");
      await userEvent.click(timing);
      await userEvent.click(await screen.findByRole("option", { name: to }));
      const polling = canvas.getByRole("combobox", { name: "Action after polling event" });
      await expect(polling).toHaveTextContent("Move to TODO and request Start");
      if (section === "Outgoing") {
        await expect(canvas.getByText("Uses Fix prompt.")).toBeVisible();
        await userEvent.click(polling);
        await userEvent.click(await screen.findByRole("option", { name: "Move to Done without launch" }));
      }
      await userEvent.click(canvas.getByRole("button", { name: "Save source" }));
      await canvas.findByText("Source saved. Changes apply to future tasks.");
      await userEvent.keyboard("{Escape}");
      await expect(gear).toHaveFocus();
      await userEvent.click(gear);
      await expect(await canvas.findByRole("combobox", { name: "Action when PR appears" })).toHaveTextContent(to);
      await expect(canvas.getByRole("combobox", { name: "Action after polling event" })).toHaveTextContent(
        section === "Outgoing" ? "Move to Done without launch" : "Move to TODO and request Start",
      );
      await userEvent.keyboard("{Escape}");
    }
  },
};

export const PRLaunchHints: Story = {
  parameters: ConfigurePRAutomation.parameters,
  play: async ({ canvas, userEvent }) => {
    await userEvent.click(await canvas.findByRole("button", { name: "Configure PR review" }));
    const card = within(await canvas.findByRole("region", { name: "Create PR card" }));
    const hint = card.getByText("Other authors require Start in Telegram.");
    const actions = card.getByText("Task template").closest(".rule-blocks")!;
    const verifySpacing = async () => {
      await expect(hint).toBeVisible();
      await expect(hint.getBoundingClientRect().left).toBeCloseTo(actions.getBoundingClientRect().left);
      await expect(hint.getBoundingClientRect().top - actions.getBoundingClientRect().bottom).toBeCloseTo(8);
    };
    await verifySpacing();
    await userEvent.click(card.getByRole("button", { name: /Automatic.*trusted PR authors/ }));
    await expect(card.getByRole("textbox", { name: "Initial review prompt" })).toBeVisible();
    await verifySpacing();
  },
};

export const RunPRProcess: Story = {
  play: async ({ canvas, userEvent }) => {
    const trigger = await canvas.findByRole("button", { name: "Actions for PR #9101" });
    await expect(within(trigger.closest<HTMLElement>(".pr-lane")!).getByRole("img", { name: "PR watch active" })).toBeVisible();
    await userEvent.click(trigger);
    await userEvent.click(await screen.findByRole("menuitem", { name: "PR review" }));
    await canvas.findByRole("button", { name: /PR review · PR #9101/ });
    await userEvent.click(trigger);
    await userEvent.click(await screen.findByRole("menuitem", { name: "PR review" }));
    await screen.findByRole("button", { name: "Open existing card" });
  },
};

export const ConfigurePRProcesses: Story = {
  play: async ({ canvas, userEvent }) => {
    const trigger = await canvas.findByRole("button", { name: "Actions for PR #9101" });
    const selected = (await canvas.findByRole("textbox", { name: "Title" }) as HTMLTextAreaElement).value;
    await userEvent.click(trigger);
    await screen.findByRole("menuitem", { name: "Configure processes" });
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu", { name: "Actions for PR #9101" })).toBeNull());
    await expect(canvas.getByRole("textbox", { name: "Title" })).toHaveValue(selected);
    await userEvent.click(trigger);
    await userEvent.click(await screen.findByRole("menuitem", { name: "Configure processes" }));
    await userEvent.click(await screen.findByRole("button", { name: "Add process" }));
    await userEvent.type(screen.getByRole("textbox", { name: "Menu name" }), "Verify rollout");
    await userEvent.type(screen.getByRole("textbox", { name: "First prompt" }), "Check the latest rollout.");
    const settings = () => screen.getByRole("button", { name: "Execution settings" });
    await expect(settings()).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(settings());
    const cwd = screen.getByRole("textbox", { name: "Working directory" });
    await expect(cwd).toHaveValue("");
    await screen.findByText(/External launch default.*workspace\/tools/);
    await userEvent.type(cwd, "/workspace/rollouts");
    await userEvent.type(screen.getByRole("textbox", { name: "Model" }), "example-model");
    await userEvent.click(screen.getByRole("combobox", { name: "Reasoning" }));
    await userEvent.click(await screen.findByRole("option", { name: "high" }));
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await userEvent.click(await screen.findByRole("button", { name: "Verify rollout" }));
    await expect(settings()).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(settings());
    await expect(screen.getByRole("textbox", { name: "Working directory" })).toHaveValue("/workspace/rollouts");
    await expect(screen.getByRole("textbox", { name: "Model" })).toHaveValue("example-model");
    await expect(screen.getByRole("combobox", { name: "Reasoning" })).toHaveTextContent("high");
    const back = screen.getByRole("button", { name: "Back" });
    const save = screen.getByRole("button", { name: "Save" });
    await expect(back.getBoundingClientRect().top).toBeCloseTo(save.getBoundingClientRect().top);
    await userEvent.click(back);
    await userEvent.keyboard("{Escape}");
    await expect(await canvas.findByRole("textbox", { name: "Title" })).toHaveValue(selected);
    await userEvent.click(trigger);
    await expect(await screen.findByRole("menuitem", { name: "Verify rollout" })).toBeVisible();
  },
};

/** Compare the running arc on “Add a retry regression test” with its idle and unlinked neighbors. Drag a row to an insertion line, a status in the search slot, or Done. Escape cancels the move. */
export const AlignedRows: Story = {
  name: "Реестр",
  parameters: { board: { longList: true } },
};

/** Use the same long titles and section hierarchy at desktop widths. Expand Assigned to compare its rows. */
export const DenseBoard: Story = {
  parameters: { board: { dense: true } },
  play: async ({ canvas, userEvent }) => {
    if (window.innerWidth > 420) return;
    const expand = await canvas.findByRole("button", { name: "Expand sources" });
    const add = canvas.getByRole("button", { name: "Add source" });
    const source = canvas.getByRole("button", { name: "Incoming review requests · Polling" });
    const list = source.closest<HTMLElement>(".source-list")!;
    await expect(list.scrollWidth).toBeGreaterThan(list.clientWidth);
    const middle = (button: HTMLElement) => {
      const { top, height } = button.getBoundingClientRect();
      return top + height / 2;
    };
    await expect(middle(expand)).toBeCloseTo(middle(add));
    await expect(middle(expand)).toBeCloseTo(middle(source));
    await expect(middle(expand.querySelector<HTMLElement>(".g-button__text")!)).toBeCloseTo(middle(expand));
    await expect(middle(add.querySelector<HTMLElement>(".g-button__text")!)).toBeCloseTo(middle(add));
    expand.focus();
    await userEvent.tab();
    await expect(add).toHaveFocus();
    await userEvent.tab();
    await expect(list.contains(document.activeElement)).toBe(true);
    document.activeElement instanceof HTMLElement && document.activeElement.blur();
  },
};

const incompletePRLists = "PR auto-linking paused while the personal PR lists are incomplete.";
export const SyncAttention: Story = {
  parameters: { board: { syncNotice: incompletePRLists } },
  play: async ({ canvas, userEvent }) => {
    const status = await canvas.findByRole("img", { name: "Board sync needs attention" });
    await expect(canvas.queryByText(incompletePRLists)).toBeNull();
    await expect(canvas.queryByText("Live")).toBeNull();
    await userEvent.hover(status);
    await expect(await screen.findByRole("tooltip")).toHaveTextContent(incompletePRLists);
  },
};

/** Follow the pause marker from either collapsed section to its PR and card. Return the card to Polling to clear the markers. */
export const PausedPRWatch: Story = { name: "Paused PR watch", parameters: { board: { pausedWatch: true, details: "empty" } } };

/** Show the static inspector placeholder before selecting a card. */
export const NoSelection: Story = { parameters: { board: { details: "empty" } } };

/** Show details while the first card's request is pending. Select another card to proceed. */
export const LoadingDetails: Story = { parameters: { board: { details: "loading" } } };

/** Retry the selected task after a simulated detail-loading error. */
export const RetryDetails: Story = { parameters: { board: { details: "failOnce" } } };

/** The delayed demo save shows the real Saving overview feedback and allows switching stories mid-save. */
export const SavingOverview: Story = { parameters: { board: { slowOverview: true } } };

/** The Assigned row changes after a separate invalidation of the PR snapshot. */
export const LiveUpdate: Story = { parameters: { board: { refresh: true } } };

async function openConnection(canvas: Pick<typeof screen, "findByRole">, userEvent: { click: (element: Element) => Promise<void> }, action: string, dialog: string) {
  const card = await canvas.findByRole("button", { name: /TASK Verify merged changes/i });
  const footer = within(card.closest<HTMLElement>(".card-with-link")!);
  await userEvent.click(footer.getByRole("button", { name: action }));
  await screen.findByRole("dialog", { name: dialog });
}

export const LinkChat: Story = {
  play: ({ canvas, userEvent }) => openConnection(canvas, userEvent, "Link Codex: no chat linked", "Link chat"),
};

export const AddTicket: Story = {
  play: ({ canvas, userEvent }) => openConnection(canvas, userEvent, "Add ticket", "Add ticket"),
};

export const AssemblingRelease: Story = {
  parameters: { board: { release: "assembling", details: "empty" } },
  play: async ({ canvas, userEvent }) => {
    const releases = await canvas.findByRole("region", { name: "Releases" });
    for (const name of ["Outgoing", "Assigned"]) {
      const prSection = canvas.getByRole("region", { name });
      await expect(releases.compareDocumentPosition(prSection) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
    const header = await canvas.findByRole("heading", { name: "Payments release" });
    const group = within(header.closest<HTMLElement>(".release-group")!);
    await expect(group.getByRole("link", { name: "Payments release" })).toHaveAttribute("href", "https://a.yandex-team.ru/services/example/ci/releases/timeline?id=release");
    await expect(header).toHaveAccessibleDescription("Assembling release");
    await expect(group.queryByRole("img", { name: "Release watch active" })).toBeNull();
    const card = (await group.findByRole("button", { name: /TASK Verify merged changes/i })).querySelector(".card-title strong")!;
    const pr = header.closest(".release-group")!.querySelector(".pr-lane-title strong")!;
    await expect(getComputedStyle(card).fontWeight).toBe("400");
    await expect(Number(getComputedStyle(pr).fontWeight)).toBeGreaterThan(400);
    await userEvent.click(await canvas.findByRole("button", { name: /TASK Verify merged changes/i }));
    await userEvent.click(await canvas.findByRole("tab", { name: "Polling" }));
    await userEvent.click(await canvas.findByRole("button", { name: "Production + 15 min" }));
    const delay = await canvas.findByRole("spinbutton", { name: "Minutes after production" });
    await expect(delay).toHaveValue(15);
    await userEvent.clear(delay);
    await userEvent.type(delay, "20");
    await userEvent.click(canvas.getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(canvas.getByRole("button", { name: "Save settings" })).toBeDisabled());
    await canvas.findByRole("button", { name: "Production + 20 min" });
    await userEvent.click(canvas.getByRole("button", { name: "Автозапуск + промпт" }));
    await expect(canvas.getByRole("textbox", { name: "Launch prompt" })).toHaveValue("Verify the feature in production.");
    await expect(canvas.getByText(/creates one at launch/)).toBeVisible();
    await userEvent.click(within(canvas.getByRole("region", { name: "Prompt action" })).getByRole("button", { name: "Done" }));
    const activate = canvas.getByRole("button", { name: "Activate waiting" });
    await waitFor(() => expect(activate).toBeEnabled());
    await userEvent.click(activate);
    await expect(await group.findByRole("img", { name: "Release watch active" })).toBeVisible();
    await expect(group.queryByRole("img", { name: "PR watch active" })).toBeNull();
  },
};

export const CronWithoutChat: Story = {
  parameters: { board: { details: "empty" } },
  play: async ({ canvas, userEvent }) => {
    await userEvent.click(await canvas.findByRole("button", { name: /Check the weekly report/ }));
    await userEvent.click(await canvas.findByRole("tab", { name: "Polling" }));
    await userEvent.click(canvas.getByRole("button", { name: "No launch" }));
    await userEvent.click(canvas.getByRole("combobox", { name: "Prompt launch" }));
    await userEvent.click(await screen.findByRole("option", { name: "Автозапуск + промпт" }));
    await userEvent.type(canvas.getByRole("textbox", { name: "Launch prompt" }), "Check the weekly report.");
    await expect(canvas.getByText(/creates one at launch/)).toBeVisible();
    await userEvent.click(canvas.getByRole("button", { name: "Save settings" }));
    const activate = canvas.getByRole("button", { name: "Activate waiting" });
    await waitFor(() => expect(activate).toBeEnabled());
    await userEvent.click(activate);
    await canvas.findByText("Waiting is active.");
  },
};

export const ReleasedPR: Story = {
  parameters: { board: { release: "released", details: "empty" } },
  play: async ({ canvas, userEvent }) => {
    const release = await canvas.findByRole("link", { name: "Payments release #28" });
    await expect(release).toHaveAttribute("href", "https://a.yandex-team.ru/services/example/ci/releases/flow?id=release&version=28");
    await within(release.closest<HTMLElement>(".release-group")!).findByText("In production");
    await canvas.findByRole("link", { name: "Payments release #27 · Canceled" });
    const lane = (await canvas.findByRole("button", { name: "Actions for PR #9103" })).closest<HTMLElement>(".pr-lane")!;
    await userEvent.click(within(lane).getByRole("button", { name: "Move all to Done" }));
    const dialog = await screen.findByRole("dialog", { name: "Move PR #9103 cards to Done" });
    await within(dialog).findByText("Close the rollout checklist");
    await expect(within(dialog).queryByText("Verify merged changes")).toBeNull();
    await userEvent.click(within(dialog).getByRole("button", { name: "Move to Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Move PR #9103 cards to Done" })).toBeNull());
    await expect(canvas.getAllByRole("button", { name: /TASK Verify merged changes/i })).toHaveLength(1);
    await expect(canvas.queryByRole("button", { name: /Close the rollout checklist/i })).toBeNull();
  },
};

export const AddTaskToPR: Story = {
  parameters: { board: { release: "released", details: "empty" } },
  play: async ({ canvas, userEvent }) => {
    await canvas.findByRole("link", { name: "Payments release #28" });
    const trigger = await canvas.findByRole("button", { name: "Actions for PR #9101" });
    await userEvent.click(trigger);
    await userEvent.click(await screen.findByRole("menuitem", { name: "Add task" }));
    const inspector = within(await canvas.findByRole("complementary", { name: "Task details and settings" }));
    await inspector.findByRole("link", { name: "#9101" });
    await userEvent.type(inspector.getByRole("textbox", { name: "Title" }), "Check the new rollout in production");
    await userEvent.click(inspector.getByRole("button", { name: /create task/i }));
    const group = trigger.closest(".pr-lane")!;
    await within(group as HTMLElement).findByRole("button", { name: /Check the new rollout in production/ });
  },
};

export const ReleasePromptRetry: Story = {
  parameters: { board: { release: "retry" } },
  play: async ({ canvas, userEvent, step }) => {
    const error = await canvas.findByRole("alert");
    await within(error).findByText("Синк прервался до отправки промпта");
    await step("Retry the same release launch", async () => {
      const retry = within(error).getByRole("button", { name: "Retry" });
      await userEvent.click(retry);
      await waitFor(() => expect(retry).toBeDisabled());
    });
  },
};

/** Open the separate archive, find an older card and return it through the inspector. */
export const DoneArchive: Story = {
  parameters: { board: { release: "archive", details: "empty" } },
  play: async ({ canvas, userEvent }) => {
    const release = (await canvas.findByRole("link", { name: "Payments release #28" })).closest<HTMLElement>(".release-group")!;
    await within(release).findByText("Release PR without cards");
    await expect(within(release).queryByText("PR outside monitored releases")).toBeNull();
    await userEvent.click(await canvas.findByRole("button", { name: /^Done$/ }));
    const archive = within(await canvas.findByRole("main", { name: "Done archive" }));
    await userEvent.type(archive.getByRole("textbox", { name: "Search Done" }), "previous rollout");
    await userEvent.click(await archive.findByRole("button", { name: "Record the previous rollout" }));
    const details = within(canvas.getByRole("complementary", { name: "Task details and settings" }));
    await userEvent.click(await details.findByRole("combobox", { name: "Move task" }));
    await userEvent.click(await screen.findByRole("option", { name: /^TODO$/i }));
    await waitFor(() => expect(archive.queryByRole("button", { name: "Record the previous rollout" })).toBeNull());
    await userEvent.click(canvas.getByRole("button", { name: "Back to board" }));
    await canvas.findByRole("button", { name: /TASK Record the previous rollout/i });
  },
};

export const BoardHistory: Story = {
  play: async ({ canvas, userEvent }) => {
    const trigger = await canvas.findByRole("button", { name: "Board history" });
    const inspector = within(canvas.getByRole("complementary", { name: "Task details and settings" }));
    await inspector.findByRole("tab", { name: "Overview", selected: true });
    await userEvent.click(trigger);
    const dialog = within(await screen.findByRole("dialog", { name: "Board history" }));
    await dialog.findByText("Status changed");
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(trigger).toHaveFocus());
    await inspector.findByRole("tab", { name: "Overview", selected: true });

    await userEvent.click(trigger);
    const history = within(await screen.findByRole("dialog", { name: "Board history" }));
    const reveal = await history.findByRole("button", { name: "Show details" });
    reveal.focus();
    await userEvent.keyboard("{Enter}");
    await expect(await history.findByText("Old scope Include the payment flow.")).toBeVisible();
    const cardLinks = history.getAllByRole("button", { name: /^(Source|Result) · / });
    for (const link of cardLinks) {
      const range = document.createRange();
      range.selectNodeContents(link);
      const text = range.getBoundingClientRect();
      const bounds = link.getBoundingClientRect();
      await expect(text.top).toBeGreaterThanOrEqual(bounds.top);
      await expect(text.bottom).toBeLessThanOrEqual(bounds.bottom);
    }

    const filter = history.getByRole("combobox", { name: "Event type" });
    filter.focus();
    await userEvent.keyboard("{Enter}{ArrowDown}{Enter}");
    await expect(await history.findByRole("button", { name: "Source · Incoming review requests" })).toBeVisible();
    await expect(history.queryByText("Status changed")).not.toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(trigger).toHaveFocus());
    await inspector.findByRole("tab", { name: "Overview", selected: true });

    await userEvent.click(trigger);
    const sourceEvents = within(await screen.findByRole("dialog", { name: "Board history" }));
    await userEvent.click(await sourceEvents.findByRole("button", { name: "Source · Incoming review requests" }));
    await inspector.findByRole("heading", { name: "Incoming review requests" });
    await inspector.findByRole("tab", { name: "History", selected: true });

    await userEvent.click(trigger);
    const allEvents = within(await screen.findByRole("dialog", { name: "Board history" }));
    await userEvent.click(await allEvents.findByRole("button", { name: "Result · Record the previous rollout" }));
    await inspector.findByRole("heading", { name: "Record the previous rollout" });
    await inspector.findByRole("tab", { name: "History", selected: true });
    await expect(canvas.getByRole("button", { name: /^Done$/ })).toBeVisible();
  },
};
