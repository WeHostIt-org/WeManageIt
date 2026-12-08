// The File Share page (docs/FILE-SHARING.md): a small app at /files/ for
// Share Users and everyone else with a grant, apart from the main shell;
// the same bundle serves public links' pages at /s/<token>.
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
import Portal from "./Portal";
import LinkPage from "./LinkPage";
applyAppearance();
setHelpGuides(false);
// /s/<token> is a public link's page, opened without signing in.
const link = /^\/s\/([^/]+)\/?$/.exec(location.pathname);
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="File Share">
      {link ? <LinkPage token={decodeURIComponent(link[1])} /> : <Portal />}
    </ErrorBoundary>
  </React.StrictMode>,
);
