import { screen, within } from "storybook/test";
import { useRef, useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { CardFooter, CardHeading, CardPriority } from "./App";
import { TaskChatDialog } from "./forms";
import type { Priority as TaskPriority } from "./model";
import { exampleCard, exampleTask } from "./storybook/boardFixture";

const meta = {
  title: "Cards/Card parts",
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "These regions are rendered by TaskCard in `ui/src/App.tsx`. Inspect them in context in the [task card](?path=/story/cards-task-card--task-example)." } } },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;
const frame = { width: "var(--story-card-width)", maxWidth: "100%" };

/** Keep card identity and type alongside its primary title, with a separate priority control. */
export const Heading: Story = {
  render: () => <div className="card-with-link" style={frame}><div className="task-card">
    <CardHeading task={exampleTask({ card_type: "pr", title: "Review payment retries" })} sourceKind="feedback" />
  </div></div>,
};

/** Use card priority for urgency. Use the section column to communicate workflow state. */
export const Priority: Story = {
  render: function PriorityExample() {
    const [priority, setPriority] = useState<TaskPriority>("normal");
    const task = exampleTask({ priority });
    return <div className="card-with-link" style={frame}>
      <div className="task-card"><CardHeading task={task} /></div>
      <CardPriority task={task} onChange={setPriority} />
    </div>;
  },
};

function Footer({ linked, failOnce = false }: { linked: boolean; failOnce?: boolean }) {
  const [task, setTask] = useState(() => exampleTask(linked ? {
    thread_id: "storybook-example-thread", ticket_url: "https://st.yandex-team.ru/DEMO-42",
  } : {}));
  const [linking, setLinking] = useState(false);
  const rejectTicket = useRef(failOnce);
  const rejectChat = useRef(failOnce);
  const close = () => setLinking(false);
  return <div className="card-with-link" style={frame}>
    <CardFooter task={exampleCard(task)} disabled={false} linking={linking} onTicketEdit={() => {}}
      onToggleChat={() => setLinking(!linking)} onTicket={async (ticket_url, version) => {
        if (rejectTicket.current) {
          rejectTicket.current = false;
          throw new Error("The demo ticket could not be saved. Try again.");
        }
        const saved = { ...task, ticket_url, version: version + 1 };
        setTask(saved);
        return exampleCard(saved);
      }} />
    {linking && <TaskChatDialog task={task} busy={false} submitLabel={task.thread_id ? "Save chat" : "Link chat"}
        onClose={close} onLink={async (thread_id, version) => {
          if (rejectChat.current) {
            rejectChat.current = false;
            throw new Error("The demo chat could not be linked. Try again.");
          }
          const saved = { ...task, thread_id, version: version + 1 };
          setTask(saved);
          return saved;
        }} />}
  </div>;
}

/** Compare linked references and attachment actions. Use Tab to reach Edit ticket or Edit Codex chat. */
export const FooterOverview: Story = {
  render: () => <div style={{ display: "flex", flexWrap: "wrap", gap: "var(--space-16)" }}>
    <section style={frame}><h3>Linked</h3><Footer linked /></section>
    <section style={frame}><h3>Unlinked</h3><Footer linked={false} /></section>
  </div>,
};

/** The ticket draft is preserved after a failed save. Retry it or use the chat editor to exercise the same recovery. */
export const FooterEditErrors: Story = {
  render: () => <Footer linked failOnce />,
  parameters: { docs: { description: { story: "Open the [ticket save error](?path=/story/cards-card-parts--footer-edit-errors) to inspect the retained draft and retry. Edit the link and save to exercise the failure." } } },
  play: async ({ canvas, userEvent }) => {
    canvas.getByRole("button", { name: "Edit ticket" }).focus({ preventScroll: true });
    await userEvent.keyboard("{Enter}");
    const dialog = within(await screen.findByRole("dialog"));
    const field = dialog.getByRole("textbox", { name: "Ticket key or URL" });
    await userEvent.clear(field);
    await userEvent.type(field, "DEMO-78");
    await userEvent.click(dialog.getByRole("button", { name: "Save ticket" }));
    await dialog.findByRole("alert");
  },
};
