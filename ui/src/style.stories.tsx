import { BoardInput, BoardTextArea } from "./controls";
import { Button, Link } from "@gravity-ui/uikit";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { useEffect, useRef, useState } from "react";
import { CardHeading } from "./App";
import { Field } from "./forms";
import { exampleTask } from "./storybook/boardFixture";

const meta = {
  title: "Elements/Visual foundations",
  tags: ["autodocs"],
  parameters: { docs: { description: { component: "These samples use the live tokens and rules in `ui/src/style.css`. The composed board shows them in context." } } },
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
      <Button type="button" className="primary">Main action</Button>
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
    <div className="card-with-link"><div className="task-card"><CardHeading task={exampleTask()} /></div></div>
    <div className="detail-heading"><h2 className="detail-title">Inspect a payment retry</h2></div>
    <div className="panel-body"><Field label="Description" hint="Use a persistent hint when the field needs clarification."><BoardTextArea rows={2} /></Field></div>
  </div>,
};

const spacingSamples = [
  ["Header actions", ".header-board-tools"],
  ["Card content", ".task-card"],
  ["Field label and input", ".field"],
  ["Form actions", ".form-actions"],
] as const;

function SpacingExample() {
  const ref = useRef<HTMLDivElement>(null);
  const [values, setValues] = useState<{ label: string; value: string }[]>([]);
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const update = () => setValues(spacingSamples.flatMap(([label, selector]) => {
      const sample = root.querySelector(selector);
      return sample ? [{ label, value: getComputedStyle(sample).gap }] : [];
    }));
    update();
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, []);
  return <div ref={ref} style={{ maxWidth: 420 }}>
    <header className="app-header"><div className="header-board-tools">
      <Button type="button">Show Done</Button><Button type="button" className="primary">New task</Button>
    </div></header>
    <div className="card-with-link"><div className="task-card"><CardHeading task={exampleTask()} /></div></div>
    <div className="panel-body">
      <Field label="Name"><BoardInput defaultValue="Payment review" /></Field>
      <div className="form-actions"><Button type="button" className="primary">Save settings</Button><Button type="button">Cancel</Button></div>
    </div>
    <dl>{values.map(({ label, value }) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
  </div>;
}

/** Use the existing spacing for each context. The values shown here are resolved from the live stylesheet. */
export const Spacing: Story = { render: () => <SpacingExample /> };
