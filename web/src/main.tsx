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
applyAppearance();
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
