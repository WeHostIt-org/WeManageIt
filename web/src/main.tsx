import React, { lazy, Suspense } from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import "./theme.css";
import "./styles.css";
import "./graphite.css";
import "./embed.css";
import "./reading.css";
import "./accessibility.css";
import "./quickaccess.css";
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
import "./tables.css";
import "./modules/observe/observe.css";
import "./modules/flows/builder/builder.css";
// The top bar's layout, last so it wins over older rules (shell.css).
import "./shell.css";
import "./modules/onboarding/onboarding.css";
import { applyAppearance } from "./lib/theme";
import { installLoadingSignals } from "./lib/loading";
import { installAnnouncer } from "./lib/announcer";
import { installErrorReporting } from "./lib/report";
import ErrorBoundary from "./components/ErrorBoundary";
import { RouteLoading } from "./components/TopProgress";
import { ConfirmHost } from "./components/ConfirmDialog";
import { rememberDesktopRequest } from "./modules/desktop/handoff";
import { embedded } from "./lib/embed";
import { startTableCards } from "./lib/tableCards";
import { followFriendlyPath } from "./lib/workspaces";
import { keepPlace } from "./lib/place";
// Pages opened by their own link load on first use, so they stay out of the
// workspace's first load.
const ApprovalPage = lazy(() =>
  import("./modules/approvals/Approvals").then((m) => ({
    default: m.ApprovalPage,
  })),
);
const FormPage = lazy(() =>
  import("./modules/routes/FormPage").then((m) => ({ default: m.FormPage })),
);
const ChatPage = lazy(() =>
  import("./modules/routes/ChatPage").then((m) => ({ default: m.ChatPage })),
);
const SharedAnalytics = lazy(() => import("./modules/webanalytics/SharedPage"));
const AppHost = lazy(() => import("./modules/apps/AppHost"));
const OAuthConsent = lazy(() => import("./modules/ai/OAuthConsent"));
const ConnectApp = lazy(() => import("./modules/auth/ConnectApp"));
const SiteSignIn = lazy(() => import("./modules/docs/SiteSignIn"));
applyAppearance();
// /welcome and /tour/<id> are links people can pass on.
keepPlace(history);
followFriendlyPath();
// Uncaught errors are reported to Core while someone is signed in.
installErrorReporting();
// The top bar and busy buttons follow clicks, submits and navigation.
installLoadingSignals();
// Screen readers hear of loading, its end and what was done.
installAnnouncer();
// List tables restack as cards on a phone.
startTableCards();
// WeManageIt Desktop's sign-in request survives the sign-in page.
rememberDesktopRequest();
// The service worker makes the app installable; it never caches API data.
// Not inside WeManageIt Desktop, which serves the app itself.
if ("serviceWorker" in navigator && import.meta.env.PROD && !embedded())
  window.addEventListener("load", () => {
    void navigator.serviceWorker.register("/sw.js").catch(() => {});
  });
// Approval links, Flow forms, chats and shared analytics open their own
// pages, signed in or not.
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="App">
      <Suspense fallback={<RouteLoading label="Loading…" kind="detail" />}>
        {location.pathname.startsWith("/approve/") ? (
          <ApprovalPage />
        ) : location.pathname.startsWith("/form/") ? (
          <FormPage />
        ) : location.pathname.startsWith("/chat/") ? (
          <ChatPage />
        ) : location.pathname.startsWith("/analytics/") ? (
          <SharedAnalytics />
        ) : location.pathname.startsWith("/apps/") ? (
          <AppHost />
        ) : location.pathname === "/oauth/consent" ? (
          <OAuthConsent />
        ) : location.pathname === "/oauth/apps/authorize" ? (
          <ConnectApp />
        ) : location.pathname === "/site-sign-in" ? (
          <SiteSignIn />
        ) : (
          <App />
        )}
      </Suspense>
      {/* The one confirm dialog (confirmAction) for every page. */}
      <ConfirmHost />
    </ErrorBoundary>
  </React.StrictMode>,
);
