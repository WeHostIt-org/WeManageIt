import React from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import "./theme.css";
import "./styles.css";
import "./graphite.css";
import "./embed.css";
import "./reading.css";
import "./workspaces.css";
import "./automation-workspaces.css";
import "./websites.css";
import "./evolution.css";
import "./fleets.css";
import "./templates.css";
import "./swarm.css";
import "./upgrade.css";
import "./webviews.css";
import "./status.css";
import "./dashboard.css";
import "./inventory.css";
import "./loading.css";
import "./modules/observe/observe.css";
import "./modules/flows/builder/builder.css";
import { applyAppearance } from "./lib/theme";
import { installLoadingSignals } from "./lib/loading";
import { ApprovalPage } from "./modules/approvals/Approvals";
import { FormPage } from "./modules/routes/FormPage";
import { ChatPage } from "./modules/routes/ChatPage";
import AppHost from "./modules/apps/AppHost";
import ErrorBoundary from "./components/ErrorBoundary";
import { rememberDesktopRequest } from "./modules/desktop/handoff";
import { embedded } from "./lib/embed";
applyAppearance();
// The top bar and busy buttons follow clicks, submits and navigation.
installLoadingSignals();
// WeManageIt Desktop's sign-in request survives the sign-in page.
rememberDesktopRequest();
// The service worker makes the app installable; it never caches API data.
// Not inside WeManageIt Desktop, which serves the app itself.
if ("serviceWorker" in navigator && import.meta.env.PROD && !embedded())
  window.addEventListener("load", () => {
    void navigator.serviceWorker.register("/sw.js").catch(() => {});
  });
// Approval links, Flow forms and chats open their own pages, signed in or not.
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="App">
      {location.pathname.startsWith("/approve/") ? (
        <ApprovalPage />
      ) : location.pathname.startsWith("/form/") ? (
        <FormPage />
      ) : location.pathname.startsWith("/chat/") ? (
        <ChatPage />
      ) : location.pathname.startsWith("/apps/") ? (
        <AppHost />
      ) : (
        <App />
      )}
    </ErrorBoundary>
  </React.StrictMode>,
);
