import { useEffect, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import { useLive } from "../../lib/live";
import { HelpTip } from "../../components/HelpTip";

type Limit = {
  scope: "server" | "policy" | "repository";
  target: string;
  name: string;
  uploadKiB: number;
  downloadKiB: number;
};
type Effective = {
  repositoryId: string;
  repository: string;
  uploadKiB: number;
  uploadFrom: string;
  downloadKiB: number;
  downloadFrom: string;
};
type Named = { id: string; name: string; environmentId?: string };

const rate = (kib: number, from: string) =>
  kib ? `${kib.toLocaleString()} KiB/s (${from})` : "unlimited";

// Bandwidth sets upload and download limits for servers, policies and
// repositories, and shows which limit applies to each repository.
export function Bandwidth() {
  const [limits, setLimits] = useState<Limit[]>([]),
    [effective, setEffective] = useState<Effective[]>([]),
    [servers, setServers] = useState<Environment[]>([]),
    [policies, setPolicies] = useState<Named[]>([]),
    [repositories, setRepositories] = useState<Named[]>([]),
    [form, setForm] = useState<Limit>({
      scope: "server",
      target: "",
      name: "",
      uploadKiB: 0,
      downloadKiB: 0,
    }),
    [preview, setPreview] = useState({ environmentId: "", policyId: "" }),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const q = preview.environmentId
        ? `?environmentId=${preview.environmentId}${preview.policyId ? "&policyId=" + preview.policyId : ""}`
        : "";
      const res = await api<{ limits: Limit[]; effective: Effective[] }>(
        "/backup-limits" + q,
      );
      setLimits(res.limits);
      setEffective(res.effective);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  function loadChoices() {
    void api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => {});
    void api<Named[]>("/backup-policies")
      .then(setPolicies)
      .catch(() => {});
    void api<Named[]>("/backup-repositories")
      .then(setRepositories)
      .catch(() => {});
  }
  useEffect(loadChoices, []);
  useEffect(() => {
    void load();
  }, [preview]);
  // Limits, and the Servers, policies and repositories they name, follow
  // changes made elsewhere; the new-limit form keeps its input.
  useLive(
    [
      "api:/backup-limits",
      "api:/backup-policies",
      "api:/backup-repositories",
      "api:/environments",
    ],
    () => {
      loadChoices();
      return load();
    },
  );
  const targets: Named[] =
    form.scope === "server"
      ? servers
      : form.scope === "policy"
        ? policies
        : repositories;
  async function save(l: Limit) {
    try {
      await api("/backup-limits", "PUT", {
        scope: l.scope,
        target: l.target,
        uploadKiB: l.uploadKiB,
        downloadKiB: l.downloadKiB,
      });
      setNotice(
        l.uploadKiB || l.downloadKiB ? "Limit saved." : "Limit removed.",
      );
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel" aria-label="Bandwidth limits">
      <h3>Bandwidth</h3>
      <p className="muted">
        Limits are in KiB/s; the lowest limit set applies.{" "}
        <HelpTip as="span" doc="backups">
          A Server&apos;s limit applies to everything its agent does; a
          policy&apos;s to its backups; a repository&apos;s to all work with it.
        </HelpTip>
      </p>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {limits.length > 0 && (
        <TableWrap>
          <table aria-label="Limits set">
            <thead>
              <tr>
                <th>FOR</th>
                <th>UPLOAD</th>
                <th>DOWNLOAD</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {limits.map((l) => (
                <tr key={l.scope + l.target}>
                  <td>
                    {l.name} <small className="muted">{l.scope}</small>
                  </td>
                  <td>{l.uploadKiB ? l.uploadKiB + " KiB/s" : "—"}</td>
                  <td>{l.downloadKiB ? l.downloadKiB + " KiB/s" : "—"}</td>
                  <td>
                    <button
                      className="text-button"
                      onClick={() =>
                        void save({ ...l, uploadKiB: 0, downloadKiB: 0 })
                      }
                    >
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <form
        aria-label="Set a limit"
        onSubmit={(e) => {
          e.preventDefault();
          void save(form);
        }}
      >
        <div className="form-grid">
          <Field label="Limit for">
            <select
              value={form.scope}
              onChange={(e) =>
                setForm({
                  ...form,
                  scope: e.target.value as Limit["scope"],
                  target: "",
                })
              }
            >
              <option value="server">A Server</option>
              <option value="policy">A policy</option>
              <option value="repository">A repository</option>
            </select>
          </Field>
          <Field label="Which">
            <select
              value={form.target}
              onChange={(e) => setForm({ ...form, target: e.target.value })}
            >
              <option value="">Choose…</option>
              {targets.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Upload (KiB/s)" hint="0 is no limit.">
            <input
              type="number"
              min={0}
              value={form.uploadKiB}
              onChange={(e) =>
                setForm({ ...form, uploadKiB: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Download (KiB/s)" hint="0 is no limit.">
            <input
              type="number"
              min={0}
              value={form.downloadKiB}
              onChange={(e) =>
                setForm({ ...form, downloadKiB: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        <div className="form-actions">
          <button className="primary" type="submit" disabled={!form.target}>
            Save Limit
          </button>
        </div>
      </form>
      <h4>Effective Limits</h4>
      <div className="form-grid">
        <Field label="Server">
          <select
            value={preview.environmentId}
            onChange={(e) =>
              setPreview({ ...preview, environmentId: e.target.value })
            }
          >
            <option value="">Choose…</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Policy (backups)">
          <select
            value={preview.policyId}
            onChange={(e) =>
              setPreview({ ...preview, policyId: e.target.value })
            }
          >
            <option value="">Any work, no policy</option>
            {policies
              .filter(
                (p) =>
                  !preview.environmentId ||
                  p.environmentId === preview.environmentId,
              )
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
          </select>
        </Field>
      </div>
      {effective.length > 0 && (
        <ul aria-label="Effective limits">
          {effective.map((e) => (
            <li key={e.repositoryId}>
              <strong>{e.repository}</strong>: upload{" "}
              {rate(e.uploadKiB, e.uploadFrom)}, download{" "}
              {rate(e.downloadKiB, e.downloadFrom)}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
