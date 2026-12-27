// A Work form's public page (docs/WORK.md, Public Forms), opened from its
// link at /public/forms/<key> without the app shell or an account.
import React from "react";
import { createRoot } from "react-dom/client";
import "../theme.css";
import "../styles.css";
import "../graphite.css";
import "../reading.css";
import "../accessibility.css";
import "../evolution.css";
import "../loading.css";
import "./public-form.css";
import { applyAppearance } from "../lib/theme";
import { setHelpGuides } from "../lib/help-docs";
import ErrorBoundary from "../components/ErrorBoundary";
import PublicForm from "./PublicForm";

applyAppearance();
setHelpGuides(false);

const key = /^\/public\/forms\/([\w-]+)\/?$/.exec(location.pathname)?.[1] ?? "";

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <ErrorBoundary label="Form">
      <PublicForm formKey={key} />
    </ErrorBoundary>
  </React.StrictMode>,
);
