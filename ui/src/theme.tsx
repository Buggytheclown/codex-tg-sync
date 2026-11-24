import type { ReactNode } from "react";
import { Provider } from "@gravity-ui/uikit";
import "@gravity-ui/uikit/styles/styles.css";
import "./theme.css";

export function BoardTheme({ children }: { children: ReactNode }) {
  return <Provider theme="dark" rootClassName="board-theme" lang="en">{children}</Provider>;
}
