import { BoardInput, BoardTextArea } from "./controls";
import { Button, Link } from "@gravity-ui/uikit";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { useEffect, useRef, useState } from "react";
import { CardSample } from "./storybook/CardSample";
import { withInspectorBody } from "./storybook/inspectorBody";
import { Field } from "./forms";
import { exampleCard, exampleTask } from "./storybook/boardFixture";

const meta = {
  title: "Elements/Visual foundations",
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "Start here for the board’s surfaces, primary and secondary actions, selected state, typography and spacing. Each example uses the board theme. See the [dense board](?path=/story/board-task-board--dense-board) for the same components together." } } },
} satisfies Meta;
export default meta;
type Story = StoryObj<typeof meta>;

/** Choose a surface by role. The task footer has its own quieter surface. */
export const Surfaces: Story = {
  render: () => <div style={{ display: "grid", gap: 12, maxWidth: 440 }}>
    {[
      ["--background", "Page"],
      ["--surface", "Task surface"],
      ["--footer", "Compact footer"],
    ].map(([variable, label]) => <div key={variable} style={{
      background: `var(${variable})`, border: "1px solid var(--border)", borderRadius: "var(--radius)", padding: 12,
    }}>
      <h3>{label} <code>{variable}</code></h3>
      <div style={{ display: "flex", flexWrap: "wrap", gap: 12, paddingTop: 8 }}>
        <span style={{ color: "var(--text)" }}>Main text</span>
        <span style={{ color: "var(--secondary)" }}>Secondary text</span>
        <span style={{ color: "var(--muted)" }}>Muted text</span>
      </div>
    </div>)}
  </div>,
};

/** Compare action and link accents. Press Tab to inspect the shared focus outline on the button, link and field. */
export const SemanticColors: Story = {
  render: () => <div style={{ maxWidth: 440 }}>
    <div className="form-actions">
      <Button type="button" view="action">Main action</Button>
      <Button type="button">Cancel</Button>
      <Button type="button" size="s" view="outlined" selected>Selected rule</Button>
      <Link href="#example-reference">Reference link</Link>
    </div>
    <Field label="Task title"><BoardInput defaultValue="Review payment retries" /></Field>
    <div style={{ display: "grid", gap: 8, marginTop: 16 }}>
      {["--border", "--border-soft", "--border-hover"].map(variable => <div key={variable} style={{
        border: `1px solid var(${variable})`, borderRadius: "var(--radius)", padding: 8,
      }}><code>{variable}</code></div>)}
    </div>
  </div>,
};

/** Keep metadata at the compact scale while giving the inspector title its own hierarchy. */
export const Typography: Story = {
  render: () => <div style={{ maxWidth: 420 }}>
    <header className="app-header"><div className="brand"><strong>Codex</strong></div></header>
    <CardSample initial={exampleCard(exampleTask({ thread_id: "storybook-example-thread" }))} />
    <div className="detail-heading"><h2 className="detail-title">Inspect a payment retry</h2></div>
    <div className="panel-body"><Field label="Description" hint="Use a persistent hint when the field needs clarification."><BoardTextArea rows={2} /></Field></div>
  </div>,
};

const spacingSamples = [
  ["Label to control", ".field", "gap"],
  ["Between fields", ".field", "marginBottom"],
  ["Between actions", ".form-actions", "gap"],
] as const;

function SpacingExample() {
  const ref = useRef<HTMLDivElement>(null);
  const [values, setValues] = useState<{ label: string; value: string }[]>([]);
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const update = () => setValues(spacingSamples.flatMap(([label, selector, property]) => {
      const element = root.querySelector(selector);
      return element ? [{ label, value: getComputedStyle(element)[property] }] : [];
    }));
    update();
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, []);
  return <div ref={ref}>
    <Field label="Name"><BoardInput defaultValue="Payment review" /></Field>
    <Field label="Description" hint="Explain what the reviewer should check."><BoardTextArea rows={2} /></Field>
    <div className="form-actions"><Button type="button" view="action">Save settings</Button><Button type="button">Cancel</Button></div>
    <dl className="metadata">{values.map(({ label, value }) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
  </div>;
}

/** Field and action spacing measured in the inspector layout. */
export const Spacing: Story = { decorators: [withInspectorBody], render: () => <SpacingExample /> };
