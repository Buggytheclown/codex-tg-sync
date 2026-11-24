import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { BoardTheme } from "./theme";
import "./style.css";
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BoardTheme><App /></BoardTheme>
  </StrictMode>,
);
