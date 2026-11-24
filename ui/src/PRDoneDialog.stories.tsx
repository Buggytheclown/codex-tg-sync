import { Feedback } from "./controls";
import { Button } from "@gravity-ui/uikit";
import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { PRDoneDialog } from "./PRDoneDialog";
import { demoPR } from "./storybook/boardFixture";
import { createBoardSession, loadMockNetwork } from "./storybook/mockNetwork";

const meta = {
  title: "Details/Move PR to Done",
  component: PRDoneDialog,
  tags: ["!autodocs"],
  loaders: [async context => {
    const session = createBoardSession({});
    const network = await loadMockNetwork({ ...context, parameters: { ...context.parameters, msw: session.handlers } });
    return { session, ...network };
  }],
  beforeEach({ loaded }) {
    const { session } = loaded as { session: ReturnType<typeof createBoardSession> };
    return () => {
      session.stop();
      loaded.releaseNetwork();
    };
  },
} satisfies Meta<typeof PRDoneDialog>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Preview the active cards before confirming a group transition into Done. See ui/src/PRDoneDialog.tsx. */
export const Confirmation: Story = {
  args: { id: demoPR.merged, onClose: () => {}, onMoved: () => {}, onConflict: () => {} },
  render: function ConfirmationStory(args) {
    const [open, setOpen] = useState(true);
    const [moved, setMoved] = useState(0);
    return <>
      {!open && (moved
        ? <Feedback className="info-note" role="status">{moved} example cards moved to Done.</Feedback>
        : <Button type="button" onClick={() => setOpen(true)}>Move all to Done</Button>)}
      {open && <PRDoneDialog {...args} onClose={() => setOpen(false)} onMoved={cards => setMoved(cards.length)} />}
    </>;
  },
};
