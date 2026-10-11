import React from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import "./theme.css";
import "./styles.css";
import "./graphite.css";
import "./reading.css";
import "./workspaces.css";
import "./automation-workspaces.css";
import { applyAppearance } from "./lib/theme";
import { ApprovalPage } from "./modules/approvals/Approvals";
applyAppearance();
// Approval links open their own page, signed in or not.
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    {location.pathname.startsWith("/approve/") ? <ApprovalPage /> : <App />}
  </React.StrictMode>,
);
