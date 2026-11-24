import { render as renderReact, type RenderOptions } from "@testing-library/react";
import type { ReactNode } from "react";
import { BoardTheme } from "./theme";

export function render(element: ReactNode, options?: RenderOptions) {
  return renderReact(element, { wrapper: BoardTheme, ...options });
}
