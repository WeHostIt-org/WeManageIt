// The File Share page (docs/FILE-SHARING.md): a small app at /files/ for
// Share Users and everyone else with a grant, apart from the main shell.
import React from "react";
import { createRoot } from "react-dom/client";
import "../theme.css";
import "../styles.css";
import "../graphite.css";
import "../reading.css";
import "../evolution.css";
import { applyAppearance } from "../lib/theme";
import ErrorBoundary from "../components/ErrorBoundary";
import Portal from "./Portal";
applyAppearance();
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="File Share">
      <Portal />
    </ErrorBoundary>
  </React.StrictMode>,
);
