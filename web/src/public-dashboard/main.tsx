// The public dashboard page (docs/DASHBOARDS.md#public-dashboards): a
// read-only dashboard opened from a public link at /public/dashboards/<key>,
// without the app shell or a session. The same bundle draws a dashboard
// for the Renderer add-on at /render/jobs/<id>.
import React from "react";
import { createRoot } from "react-dom/client";
import "../theme.css";
import "../styles.css";
import "../graphite.css";
import "../reading.css";
import "../accessibility.css";
import "../workspaces.css";
import "../evolution.css";
import "../dashboard.css";
import "../tables.css";
import "../loading.css";
import "../modules/observe/observe.css";
import "./public-dashboard.css";
import { applyAppearance } from "../lib/theme";
import { setHelpGuides } from "../lib/help-docs";
import ErrorBoundary from "../components/ErrorBoundary";
import PublicDashboard from "./PublicDashboard";

applyAppearance();
setHelpGuides(false);

const link = /^\/public\/dashboards\/([^/]+)\/?$/.exec(location.pathname);
const job = /^\/render\/jobs\/([^/]+)\/?$/.exec(location.pathname);
const base = link
  ? `/public/api/dashboards/${encodeURIComponent(decodeURIComponent(link[1]))}`
  : job
    ? `/render/api/jobs/${encodeURIComponent(decodeURIComponent(job[1]))}`
    : "";

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="Dashboard">
      <PublicDashboard base={base} render={!!job} />
    </ErrorBoundary>
  </React.StrictMode>,
);
