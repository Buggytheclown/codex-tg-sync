import { Feedback } from "./controls";
import { Button } from "@gravity-ui/uikit";
import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { http, HttpResponse } from "msw";
import { AddChat } from "./App";
import { loadMockNetwork } from "./storybook/mockNetwork";

function AddChatExample() {
  const [added, setAdded] = useState<{ id: string; title: string }>();
  return <aside className="detail-panel" style={{ maxWidth: "var(--inspector-width)" }}>
    <div className="panel-header"><span className="eyebrow">LINK A CHAT</span></div>
    {added ? <div className="panel-body">
      <Feedback role="status" className="info-note">Added {added.title || added.id} to TODO.</Feedback>
      <Button type="button" onClick={() => setAdded(undefined)}>Add another chat</Button>
    </div> : <AddChat busy={false} onSave={async (id, title) => setAdded({ id, title })} />}
  </aside>;
}

const meta = {
  title: "Details/Add chat",
  tags: ["!autodocs"],
  loaders: [loadMockNetwork],
  beforeEach: ({ loaded }) => loaded.releaseNetwork,
  parameters: { msw: { handlers: [
    http.get("/v1/threads", ({ request }) => new URL(request.url).searchParams.get("cursor")
      ? HttpResponse.json({ threads: [{ id: "demo-chat-earlier", title: "Prepare settlement report" }] })
      : HttpResponse.json({
        threads: [
          { id: "demo-chat-retry", title: "Review payment retries" },
          { id: "demo-chat-invoice", title: "Investigate an invoice mismatch" },
        ],
        next_cursor: "demo-next-page",
      })),
  ] } },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

/** Pick a recent chat, load the next page, or paste codex://threads/demo-chat-example. The new card is simulated. */
export const Form: Story = { render: () => <AddChatExample /> };
