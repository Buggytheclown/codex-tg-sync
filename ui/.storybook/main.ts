import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import type { StorybookConfig } from "@storybook/react-vite";

const config: StorybookConfig = {
  // The manager is a separate document and does not load the application's CSS.
  managerHead: head => head + `<style>${readFileSync(new URL("../src/tokens.css", import.meta.url), "utf8")}</style>`,
  framework: {
    name: "@storybook/react-vite",
    options: {
      builder: { viteConfigPath: fileURLToPath(new URL("./vite.config.ts", import.meta.url)) },
    },
  },
  stories: ["../src/**/*.stories.tsx"],
  addons: ["@storybook/addon-docs"],
  staticDirs: [{ from: "./static", to: "/" }],
};

export default config;
