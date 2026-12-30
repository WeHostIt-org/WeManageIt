import { useState } from "react";
import { ArrowLeft, ExternalLink, Save, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field } from "../../components/ui";
import { Tabs } from "../../components/workspace";
import { JobDialog } from "../jobs/Executions";
import { Reports, WorkspaceStart } from "./Reports";
import { AppSettings, Builds } from "./Settings";
import type { App, Build } from "./types";
import "./builder/builder.css";

// AppSettingsPage holds what is about a drag-and-drop app rather than on
// its page: who uses it, its reports and its builds.
export function AppSettingsPage({
  app: initial,
  builds,
  servers,
  secrets,
  busy,
  error,
  notice,
  onBack,
  onSave,
  onChanged,
  onDeleted,
}: {
  app: App;
  builds: Build[];
  servers: Environment[];
  secrets: string[];
  busy: boolean;
  error: string;
  notice: string;
  onBack: () => void;
  onSave: (a: App) => Promise<void>;
  onChanged: (a: App) => void;
  onDeleted: () => void;
}) {
  const [app, setApp] = useState(initial),
    [tab, setTab] = useState<"access" | "reports" | "builds">("access"),
    [job, setJob] = useState(""),
    [failed, setFailed] = useState("");
  return (
    <div className="va-page">
      <header className="va-title">
        <button
          type="button"
          className="va-icon"
          aria-label="Back to the App Builder"
          title="Back to the App Builder"
          onClick={onBack}
        >
          <ArrowLeft size={18} aria-hidden="true" />
        </button>
        <div>
          <h1>{initial.name} Settings</h1>
          <p className="muted">/apps/{initial.path}</p>
        </div>
        {initial.deployed && (
          <a
            className="button"
            href={"/apps/" + initial.path}
            target="_blank"
            rel="noreferrer"
          >
            <ExternalLink size={16} aria-hidden="true" /> Open App
          </a>
        )}
      </header>
      <ErrorBox error={failed || error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <Tabs
        label="App settings"
        tabs={[
          { id: "access", label: "Access" },
          { id: "reports", label: "Reports" },
          { id: "builds", label: "Builds" },
        ]}
        active={tab}
        onChange={(id) => setTab(id as typeof tab)}
      >
        <div className="panel apps-editor">
          {tab === "access" && (
            <>
              <div className="form-grid">
                <Field label="Name">
                  <input
                    value={app.name}
                    onChange={(e) => setApp({ ...app, name: e.target.value })}
                  />
                </Field>
                <Field label="Path" hint={"/apps/" + app.path}>
                  <input
                    value={app.path}
                    spellCheck={false}
                    onChange={(e) => setApp({ ...app, path: e.target.value })}
                  />
                </Field>
              </div>
              <Field label="Description">
                <input
                  value={app.description}
                  onChange={(e) =>
                    setApp({ ...app, description: e.target.value })
                  }
                />
              </Field>
              <AppSettings
                app={app}
                setApp={setApp}
                servers={servers}
                secrets={secrets}
              />
              <WorkspaceStart
                app={app}
                onChanged={(a) => {
                  setApp(a);
                  onChanged({ ...initial, default: a.default });
                }}
              />
              <div className="form-actions">
                <button
                  type="button"
                  className="danger"
                  onClick={async () => {
                    if (
                      !(await confirmAction({
                        title: `Delete “${initial.name}”?`,
                        body: "The app moves to the trash, and its address stops working.",
                        confirmLabel: "Delete App",
                        danger: true,
                      }))
                    )
                      return;
                    try {
                      await api(`/apps/${app.id}`, "DELETE", {
                        version: initial.version,
                      });
                      onDeleted();
                    } catch (e) {
                      setFailed(message(e));
                    }
                  }}
                >
                  <Trash2 size={16} aria-hidden="true" /> Delete App
                </button>
                <Button
                  type="button"
                  className="primary"
                  busy={busy}
                  busyLabel="Saving…"
                  onClick={() => void onSave(app)}
                >
                  <Save size={16} aria-hidden="true" /> Save Settings
                </Button>
              </div>
            </>
          )}
          {tab === "reports" && <Reports app={initial} />}
          {tab === "builds" && (
            <Builds app={initial} builds={builds} onOutput={setJob} />
          )}
        </div>
      </Tabs>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </div>
  );
}
