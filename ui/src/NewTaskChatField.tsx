import { Button } from "@gravity-ui/uikit";
import { useRef, useState } from "react";
import { api } from "./api";
import { BoardInput, BoardSelect, Feedback } from "./controls";
import { Field } from "./forms";

type RecentChat = { id: string; title?: string; name?: string; preview?: string };
type ChatPage = { threads?: RecentChat[]; data?: RecentChat[]; next_cursor?: string; nextCursor?: string };
const chatTitle = (chat: RecentChat) => chat.name || chat.title || "";

export function NewTaskChatField({ busy, onChange }: {
  busy: boolean;
  onChange: (raw: string, title: string) => void;
}) {
  const [choice, setChoice] = useState("");
  const [pasted, setPasted] = useState("");
  const [chats, setChats] = useState<RecentChat[]>([]);
  const [cursor, setCursor] = useState<string | null>("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const pending = useRef(false);

  async function load() {
    if (cursor === null || pending.current) return;
    pending.current = true;
    setLoading(true);
    setError("");
    try {
      const page = await api<ChatPage>(`/v1/threads?limit=100&cursor=${encodeURIComponent(cursor)}`);
      const rows = page.threads || page.data || [];
      setChats(previous => [...new Map([...previous, ...rows].map(chat => [chat.id, chat])).values()]);
      const next = page.next_cursor || page.nextCursor;
      setCursor(next && next !== cursor ? next : null);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      pending.current = false;
      setLoading(false);
    }
  }

  return <div className="new-task-chat">
    <Field label="Codex chat">
      <BoardSelect value={choice} disabled={busy} filterable
        options={[
          { value: "", label: "No chat" }, { value: "paste", label: "Paste ID or link…" },
          ...chats.map(chat => ({ value: `chat:${chat.id}`, label: chatTitle(chat) || chat.preview?.trim().split("\n")[0] || chat.id })),
        ]}
        onOpenChange={open => { if (open && cursor === "" && !error) void load(); }}
        onChange={value => {
          setChoice(value);
          const chat = chats.find(item => `chat:${item.id}` === value);
          onChange(chat?.id ?? (value === "paste" ? pasted : ""), chat ? chatTitle(chat) : "");
        }} />
    </Field>
    {choice === "paste" && <Field label="Chat ID or link">
      <BoardInput required value={pasted} placeholder="codex://threads/…"
        onChange={event => { setPasted(event.target.value); onChange(event.target.value, ""); }} />
    </Field>}
    {loading && <small role="status">Loading chats…</small>}
    {error && <Feedback actions={<Button onClick={() => void load()}>Retry</Button>}>{error}</Feedback>}
    {cursor && !loading && !error && <Button type="button" onClick={() => void load()}>Load more chats</Button>}
    {choice && <small>If the chat already has a matching card, that card opens.</small>}
  </div>;
}
