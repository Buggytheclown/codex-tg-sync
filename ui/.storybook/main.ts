import { fileURLToPath } from "node:url";
import type { StorybookConfig } from "@storybook/react-vite";

const config: StorybookConfig = {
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
