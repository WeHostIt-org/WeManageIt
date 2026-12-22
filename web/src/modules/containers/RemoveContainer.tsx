import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { ImpactGate } from "../../components/ImpactSummary";
import { TargetScope } from "../../components/ConfirmDialog";
import { Modal } from "../../components/ui";
import { targetTitle, type Target } from "../../lib/target";
import {
  api,
  message,
  type Container,
  type ContainerRemoval,
} from "../../lib/api";

import { removalOff, removePath, settingsLink } from "./removal";

// RemoveContainer confirms removing one standalone container: what it is
// and where, what happens to its volumes, and, when it runs, a stop first
// with the name typed to confirm.
export function RemoveContainer({
  environment,
  id,
  name,
  onClose,
  onRemoved,
}: {
  environment: string;
  id: string;
  name: string;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const base = `/environments/${environment}/containers/${id}`;
  const [about, setAbout] = useState<ContainerRemoval | null>(null),
    [error, setError] = useState(""),
    [volumes, setVolumes] = useState(false),
    [typed, setTyped] = useState(""),
    [busy, setBusy] = useState(false),
    [impactReady, setImpactReady] = useState(true);
  useEffect(() => {
    api<ContainerRemoval>(base + "/removal")
      .then(setAbout)
      .catch((e) => setError(message(e)));
  }, [base]);
  async function remove() {
    if (!about) return;
    setBusy(true);
    try {
      await api(removePath(base, about.running, volumes), "POST");
      onRemoved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const anonymous = about?.volumes.filter((v) => v.anonymous) ?? [],
    named = about?.volumes.filter((v) => !v.anonymous) ?? [],
    blocked = !about || !about.allowed || !!about.managedBy,
    confirmed = !about?.running || typed === about.name;
  return (
    <Modal
      title={targetTitle("Remove", { kind: "Container", names: [name] })}
      onClose={onClose}
    >
      {!about && !error && <LoadingPlaceholder label="Loading…" />}
      {about && (
        <>
          <dl className="removal-facts">
            <dt>Name</dt>
            <dd>{about.name}</dd>
            <dt>Image</dt>
            <dd className="mono">{about.image}</dd>
            <dt>Server</dt>
            <dd>{about.server}</dd>
            <dt>State</dt>
            <dd>{about.state}</dd>
          </dl>
          {about.origin && !about.managedBy && (
            <p className="notice" role="note">
              {about.origin.warning}
            </p>
          )}
          {about.managedBy ? (
            <p className="notice" role="note">
              {about.managedBy.reason}.
            </p>
          ) : !about.allowed ? (
            <p className="notice" role="note">
              <a href={settingsLink} onClick={onClose}>
                {removalOff}
              </a>
              .
            </p>
          ) : (
            <>
              <p>
                Deletes the container and its writable layer. Bind-mounted data
                is kept. This cannot be undone.
              </p>
              {about.running && (
                <p>
                  It is {about.state}. Stop and Remove sends its stop signal,
                  waits up to {about.stopTimeout} seconds for it to exit, then
                  stops it by force.
                </p>
              )}
              <label className="check">
                <input
                  type="checkbox"
                  checked={volumes}
                  disabled={!anonymous.length}
                  onChange={(e) => setVolumes(e.target.checked)}
                />
                Also remove anonymous volumes
                {anonymous.length
                  ? ` (${anonymous.length})`
                  : " (this container has none)"}
              </label>
              {(named.length > 0 || (anonymous.length > 0 && !volumes)) && (
                <div className="removal-volumes">
                  <p className="muted small">Volumes that are kept:</p>
                  <ul>
                    {named.map((v) => (
                      <li key={v.name}>
                        <span className="mono">{v.name}</span> at{" "}
                        <span className="mono">{v.destination}</span> · named,
                        kept
                      </li>
                    ))}
                    {!volumes &&
                      anonymous.map((v) => (
                        <li key={v.name}>
                          <span className="mono">{v.name.slice(0, 12)}</span> at{" "}
                          <span className="mono">{v.destination}</span> ·
                          anonymous, kept
                        </li>
                      ))}
                  </ul>
                </div>
              )}
              <ImpactGate
                route={{
                  method: "POST",
                  path: `/api/environments/${environment}/containers/${encodeURIComponent(name)}/remove`,
                }}
                name={name}
                onReady={(ok) => setImpactReady(ok)}
              />
              {about.running && (
                <label className="field">
                  <span>
                    Type <strong className="mono">{about.name}</strong> to
                    confirm
                  </span>
                  <input
                    value={typed}
                    autoComplete="off"
                    onChange={(e) => setTyped(e.target.value)}
                  />
                </label>
              )}
            </>
          )}
        </>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        {!blocked && (
          <button
            type="button"
            className="danger"
            disabled={busy || !impactReady || !confirmed}
            onClick={remove}
          >
            {busy
              ? "Removing…"
              : about?.running
                ? "Stop and Remove"
                : "Remove Container"}
          </button>
        )}
      </div>
    </Modal>
  );
}

type Outcome = { name: string; ok: boolean; message: string };

// RemoveContainers removes several standalone containers one by one and
// reports each result.
export function RemoveContainers({
  environment,
  environmentName,
  containers,
  onClose,
  onDone,
}: {
  environment: string;
  environmentName?: string;
  containers: Container[];
  onClose: () => void;
  onDone: () => void;
}) {
  const nameOf = (c: Container) =>
    c.Names[0]?.replace(/^\//, "") || c.Id.slice(0, 12);
  const target: Target = {
    kind: "Container",
    names: containers.map(nameOf),
    on: environmentName,
  };
  const running = containers.filter((c) =>
    ["running", "paused", "restarting"].includes(c.State),
  );
  const [stop, setStop] = useState(false),
    [volumes, setVolumes] = useState(false),
    [typed, setTyped] = useState(""),
    [busy, setBusy] = useState(false),
    [results, setResults] = useState<Outcome[] | null>(null);
  const count = String(containers.length),
    confirmed = !stop || !running.length || typed === count,
    // Tools that may still manage some of them, for one warning line.
    tools = [
      ...new Set(containers.flatMap((c) => (c.Origin ? [c.Origin.tool] : []))),
    ];
  async function removeAll() {
    setBusy(true);
    const out: Outcome[] = [];
    for (const c of containers) {
      const up = running.includes(c);
      if (up && !stop) {
        out.push({
          name: nameOf(c),
          ok: false,
          message: "Running; skipped",
        });
        continue;
      }
      try {
        await api(
          removePath(
            `/environments/${environment}/containers/${c.Id}`,
            up,
            volumes,
          ),
          "POST",
        );
        out.push({ name: nameOf(c), ok: true, message: "Removed" });
      } catch (e) {
        out.push({ name: nameOf(c), ok: false, message: message(e) });
      }
      setResults([...out]);
    }
    setResults(out);
    setBusy(false);
    onDone();
  }
  return (
    <Modal title={targetTitle("Remove", target)} onClose={onClose}>
      {results ? (
        <ul className="removal-results" aria-label="Results">
          {results.map((r) => (
            <li key={r.name} className={r.ok ? "good" : "bad"}>
              <strong>{r.name}</strong> · {r.message}
            </li>
          ))}
          {busy && <li className="muted">Working…</li>}
        </ul>
      ) : (
        <>
          <TargetScope target={target} />
          <p>
            Deletes these standalone containers and their writable layers. Named
            volumes and bind-mounted data are kept. This cannot be undone.
          </p>
          {tools.length > 0 && (
            <p className="notice" role="note">
              {tools.join(" and ")} may still manage some of these. While it
              runs, it can recreate them.
            </p>
          )}
          <ul className="removal-list">
            {containers.map((c) => (
              <li key={c.Id}>
                <strong>{nameOf(c)}</strong>{" "}
                <span className="mono muted">{c.Image}</span> · {c.State}
              </li>
            ))}
          </ul>
          {running.length > 0 && (
            <label className="check">
              <input
                type="checkbox"
                checked={stop}
                onChange={(e) => setStop(e.target.checked)}
              />
              Stop the {running.length} running container
              {running.length === 1 ? "" : "s"} first; otherwise they are
              skipped
            </label>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={volumes}
              onChange={(e) => setVolumes(e.target.checked)}
            />
            Also remove anonymous volumes
          </label>
          {stop && running.length > 0 && (
            <label className="field">
              <span>
                Type <strong className="mono">{count}</strong>, the number of
                containers, to confirm
              </span>
              <input
                value={typed}
                inputMode="numeric"
                autoComplete="off"
                onChange={(e) => setTyped(e.target.value)}
              />
            </label>
          )}
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose} disabled={busy}>
          {results ? "Close" : "Cancel"}
        </button>
        {!results && (
          <button
            type="button"
            className="danger"
            disabled={busy || !confirmed}
            onClick={removeAll}
          >
            {stop && running.length ? "Stop and Remove" : "Remove Containers"}
          </button>
        )}
      </div>
    </Modal>
  );
}
