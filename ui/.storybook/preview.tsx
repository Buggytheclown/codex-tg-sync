import type { MouseEvent } from "react";
import type { Preview } from "@storybook/react-vite";
import { createCatalogTheme } from "./theme";
import { BoardTheme } from "../src/theme";
import "../src/style.css";
import "../src/boardRows.css";
import "./catalog.css";

function previewLink(event: MouseEvent) {
  if (!(event.target instanceof Element)) return;
  const link = event.target.closest<HTMLAnchorElement>("a[href]");
  if (!link) return;
  // Service links retain their real appearance and accessible names in the catalog.
  if (link.protocol === "codex:" || link.origin !== window.location.origin) event.preventDefault();
}

const preview: Preview = {
  decorators: [Story => <BoardTheme>
    <div style={{ display: "contents" }} onClickCapture={previewLink} onAuxClickCapture={previewLink}>
      <Story />
    </div>
  </BoardTheme>],
  parameters: {
    docs: { theme: createCatalogTheme() },
    options: { storySort: { order: ["Board", "Elements", "Cards", "Polling", "Details"] } },
  },
};

export default preview;
