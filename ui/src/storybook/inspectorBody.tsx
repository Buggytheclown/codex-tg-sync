import type { Decorator } from "@storybook/react-vite";

export const withInspectorBody: Decorator = Story => (
  <div className="detail-panel" style={{ maxWidth: "var(--inspector-width)" }}>
    <div className="panel-body"><Story /></div>
  </div>
);
