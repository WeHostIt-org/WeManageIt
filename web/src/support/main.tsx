// The service desk's customer portal (docs/WORK.md, Service Desk): a small
// app at /support/ apart from the main shell. Customer accounts reach only
// this page and their own account.
import React from "react";
import { createRoot } from "react-dom/client";
import "../theme.css";
import "../styles.css";
import "../graphite.css";
import "../reading.css";
import "../accessibility.css";
import "../evolution.css";
import "../loading.css";
import { applyAppearance } from "../lib/theme";
import { setHelpGuides } from "../lib/help-docs";
import ErrorBoundary from "../components/ErrorBoundary";
import Support from "./Support";
applyAppearance();
setHelpGuides(false);
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="Support">
      <Support />
    </ErrorBoundary>
  </React.StrictMode>,
);
