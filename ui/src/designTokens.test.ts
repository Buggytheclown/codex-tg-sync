import { expect, it } from "vitest";
import board from "./style.css?raw";
import gravity from "./theme.css?raw";
import tokens from "./tokens.css?raw";

it("resolves board token references in the theme and component styles", () => {
  const css = [tokens, board, gravity].join("\n");
  const definitions = new Set(Array.from(css.matchAll(/(--[\w-]+)\s*:/g), match => match[1]));
  const references = Array.from(css.matchAll(/var\((--[\w-]+)/g), match => match[1]);
  expect([...new Set(references.filter(name => !name.startsWith("--g-") && !definitions.has(name)))]).toEqual([]);
});

it.each([["board", board], ["Gravity", gravity]])("%s uses the shared palette and spacing scale", (_, css) => {
  const rules = css.replace(/\/\*[\s\S]*?\*\//g, "");
  expect(rules).not.toMatch(/#[\da-f]{3,8}\b|\b(?:rgb|hsl)a?\(/i);
  // Component geometry can define a local token (e.g. priority width or editor indent).
  expect(rules).not.toMatch(/(?:^|[;{])\s*(?:gap|(?:margin|padding)(?:-[\w-]+)?|border-radius)\s*:[^;}]*?\b\d+px\b/m);
});
