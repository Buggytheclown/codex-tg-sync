import { screen, within } from "storybook/test";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { App } from "./App";
import { TypographyPreview, type FontSample } from "./storybook/TypographyPreview";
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

/** Use the real board to compare the section, PR lane and empty column. Expand or collapse a lane and use Show Done to inspect the archive. See ui/src/App.tsx. */
export const WithDetails: Story = {};

/** Compare the running arc on “Add a retry regression test” with its idle and unlinked neighbors. Drag a row to an insertion line, a status in the search slot, or Done. Escape cancels the move. */
export const AlignedRows: Story = {
  name: "Доска с выровненными строками",
};

function typographyStory(initial: FontSample): Story {
  return {
    parameters: { board: { longList: true } },
    decorators: [Story => <TypographyPreview initial={initial}><Story /></TypographyPreview>],
  };
}

export const FontYS: Story = { ...typographyStory("ys"), name: "Шрифт · YS Text" };
export const FontInter: Story = { ...typographyStory("inter"), name: "Шрифт · Inter" };
export const FontPlex: Story = { ...typographyStory("plex"), name: "Шрифт · IBM Plex Sans" };
export const FontSource: Story = { ...typographyStory("source"), name: "Шрифт · Source Sans 3" };
export const FontSystem: Story = { ...typographyStory("system"), name: "Шрифт · Системный" };

/** Use the same long titles and section hierarchy at desktop widths. Expand Assigned to compare its rows. */
export const DenseBoard: Story = { parameters: { board: { dense: true } } };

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
