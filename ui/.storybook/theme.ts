import { create } from "storybook/theming";

export function createCatalogTheme() {
  // Storybook derives more colors in JS and requires resolved color values.
  const tokens = getComputedStyle(document.documentElement);
  const value = (name: string) => tokens.getPropertyValue(name).trim();
  const background = value("--background");
  return create({
    base: "dark",
    fontBase: value("--board-font-family"),
    brandTitle: "Codex TG",
    appBg: background,
    appContentBg: background,
    appPreviewBg: background,
    barBg: value("--footer"),
    inputBg: value("--surface"),
    colorSecondary: value("--blue-hover"),
  });
}
