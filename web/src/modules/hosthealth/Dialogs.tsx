// The two dialogs of host health: what a server's agent reads, and
// ready-made alert rules (docs/HOST-HEALTH.md).
import { useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import "./hosthealth.css";
import {
  collectorState,
  counted,
  fixed,
  needsFolders,
  settingsBody,
  type CollectorChoice,
  type CollectorList,
  type CollectorReport,
  type CollectSettings,
  type HostHealth,
  type Starter,
} from "./model";

/** CollectorsDialog chooses what a server's agent reads. */
export function CollectorsDialog({
  server,
  health,
  onClose,
}: {
  server: string;
  health?: HostHealth;
  onClose: () => void;
}) {
  const list = useList<CollectorList>("/observe/host-collectors", {
    isEmpty: () => false,
  });
  const own = useList<HostHealth>(
    health ? null : "/observe/host-health/" + server,
    { isEmpty: () => false },
  );
  const saved = list.data?.servers.find((s) => s.environmentId === server);
  return (
    <Modal
      title={saved ? "Collectors on " + saved.name : "Collectors"}
      onClose={onClose}
      wide
    >
      <ListState read={list} loading="Loading collectors…" empty={null}>
        {list.data && saved && (
          <CollectorsForm
            key={saved.version}
            list={list.data}
            saved={saved}
            reports={(health ?? own.data)?.collectors ?? []}
            onClose={onClose}
            onSaved={() => {
              void list.reload();
              onClose();
            }}
          />
        )}
      </ListState>
    </Modal>
  );
}

function CollectorsForm({
  list,
  saved,
  reports,
  onClose,
  onSaved,
}: {
  list: CollectorList;
  saved: CollectSettings;
  reports: CollectorReport[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [s, setS] = useState(saved),
    [folders, setFolders] = useState(saved.certificatePaths.join("\n")),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const readOnly = !saved.editable;
  const change = (name: string, to: Partial<CollectorChoice>) =>
    setS({
      ...s,
      collectors: s.collectors.map((c) =>
        c.name === name ? { ...c, ...to } : c,
      ),
    });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(
        "/observe/host-collectors/" + s.environmentId,
        "PUT",
        settingsBody(s, folders),
      );
      onSaved();
    } catch (x) {
      setError(message(x));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form onSubmit={save}>
      <p>
        Collectors only read. Turn off what should not be read on this Server.
      </p>
      <fieldset className="hosthealth-collectors" disabled={readOnly}>
        <legend className="sr-only">Collectors</legend>
        {list.collectors.map((c) => {
          const choice = s.collectors.find((x) => x.name === c.name);
          if (!choice) return null;
          const report = reports.find((x) => x.name === c.name);
          const [tone, words] = collectorState(choice.on, report?.state);
          return (
            <div key={c.name} className="hosthealth-collector">
              <label className="check">
                <input
                  type="checkbox"
                  checked={choice.on}
                  aria-describedby={"reads-" + c.name}
                  onChange={(e) => change(c.name, { on: e.target.checked })}
                />
                {c.title}
              </label>
              <Status tone={tone}>{words}</Status>
              <div id={"reads-" + c.name} className="hosthealth-reads">
                <p>Reads: {c.reads}</p>
                {c.needs && <p>Needs: {c.needs}.</p>}
                {!!report?.droppedSeries && (
                  <p>
                    {fixed(report.droppedSeries)} series are left out: this
                    collector sends at most {c.maxSeries}.
                  </p>
                )}
              </div>
              <label className="hosthealth-every">
                Every (Seconds)
                <input
                  type="number"
                  min={c.minIntervalSeconds}
                  max={86400}
                  placeholder={String(c.intervalSeconds)}
                  aria-label={c.title + ": Every (Seconds)"}
                  value={choice.intervalSeconds || ""}
                  onChange={(e) =>
                    change(c.name, { intervalSeconds: Number(e.target.value) })
                  }
                />
              </label>
            </div>
          );
        })}
      </fieldset>
      <Field
        label="Certificate Folders"
        hint="One absolute path per line. Only administrators add folders."
        keepHint
        error={
          needsFolders(s, folders)
            ? "Certificate Files is on but has no folder to look in."
            : undefined
        }
      >
        <textarea
          rows={3}
          disabled={readOnly}
          value={folders}
          onChange={(e) => setFolders(e.target.value)}
        />
      </Field>
      <Field
        label="CPU Limit (Percent of One CPU)"
        hint="What all collectors may use together. Above it they wait longer between readings."
      >
        <input
          type="number"
          min={1}
          max={50}
          required
          disabled={readOnly}
          value={s.cpuPercent || ""}
          onChange={(e) => setS({ ...s, cpuPercent: Number(e.target.value) })}
        />
      </Field>
      <ErrorBox error={error} />
      <div className="button-row">
        {!readOnly && (
          <button type="submit" className="primary" disabled={busy}>
            Save
          </button>
        )}
        <button type="button" onClick={onClose}>
          {readOnly ? "Close" : "Cancel"}
        </button>
      </div>
    </form>
  );
}

/** StartersDialog adds ready-made alert rules for host metrics. */
export function StartersDialog({ onClose }: { onClose: () => void }) {
  const list = useList<Starter[]>("/observe/rules/host-starters");
  const [off, setOff] = useState<string[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const rules = list.data ?? [];
  const chosen = rules.filter((s) => !s.ruleUid && !off.includes(s.key));
  async function add(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/observe/rules/host-starters", "POST", {
        keys: chosen.map((s) => s.key),
      });
      setError("");
      setNotice(counted(chosen.length, "rule") + " added.");
      await list.reload();
    } catch (x) {
      setError(message(x));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Add Alert Rules" onClose={onClose} medium>
      <form onSubmit={add}>
        <p>
          These rules cover every Server you may read. Change or delete them
          later under Alert Rules.
        </p>
        <ListState read={list} loading="Loading rules…" empty={null}>
          <ul className="hosthealth-starters">
            {rules.map((s) => (
              <li key={s.key}>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={!!s.ruleUid || !off.includes(s.key)}
                    disabled={!!s.ruleUid}
                    onChange={(e) =>
                      setOff(
                        e.target.checked
                          ? off.filter((k) => k !== s.key)
                          : [...off, s.key],
                      )
                    }
                  />
                  <span>
                    {s.title}
                    {s.ruleUid && " (added)"}
                    <small>{s.description}</small>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        </ListState>
        <ErrorBox error={error} />
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        <div className="button-row">
          <button
            type="submit"
            className="primary"
            disabled={busy || chosen.length === 0}
          >
            Add Rules
          </button>
          <button type="button" onClick={onClose}>
            Close
          </button>
        </div>
      </form>
    </Modal>
  );
}
