import { create } from "storybook/theming";

export const catalogTheme = create({
  base: "dark",
  fontBase: 'var(--board-font-family, "YS Text", "Helvetica Neue", Arial, sans-serif)',
  brandTitle: "Codex TG",
  appBg: "#2d2c33",
  appContentBg: "#2d2c33",
  appPreviewBg: "#2d2c33",
  barBg: "#323138",
  inputBg: "#38373e",
  colorSecondary: "#6ea0f2",
});
