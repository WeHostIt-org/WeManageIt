import { useEffect, useState } from "react";
import { HelpTip } from "../../components/HelpTip";
import { Badge, ErrorBox, TableWrap } from "../../components/ui";
import { bytes } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { parseBlock } from "../agents/agentOptions";
import { PackagePlans } from "./PackagePlans";

type UpdateCheck = {
  distribution: string;
  manager: string;
  updates: {
    name: string;
    current: string;
    available: string;
    repository: string;
    security: boolean;
    /** What Windows Update says beyond that; name is the KB number there. */
    title?: string;
    severity?: string;
    sizeBytes?: number;
    restart?: string;
    cves?: string[];
    published?: string;
  }[];
  family?: string;
  leftOut?: string[];
  security: number;
  rebootRequired: boolean;
  rebootReasons: string[];
  metadataAt: string | null;
  checkedAt: string;
  command: string;
  evidence: string;
  error?: string;
};

const refresh: Record<string, string> = {
  apt: "apt update",
  dnf: "dnf makecache",
  apk: "apk update",
  zypper: "zypper refresh",
};

// PackageUpdates lists a server's pending package updates, as its package
// manager reports them from its cached package lists, with how old those
// lists are.
export function PackageUpdates({ environment }: { environment: string }) {
  const [check, setCheck] = useState<UpdateCheck | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    setCheck(null);
    void api<UpdateCheck>(`/environments/${environment}/host/updates`)
      .then(setCheck)
      .catch(() => {});
  }, [environment]);
  async function run() {
    setBusy(true);
    try {
      setCheck(
        await api<UpdateCheck>(
          `/environments/${environment}/host/updates/check`,
          "POST",
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const age = check?.metadataAt
    ? (Date.now() - new Date(check.metadataAt).getTime()) / 86400000
    : null;
  const windows = check?.family === "windows";
  const name = windows ? "Windows Updates" : "Package Updates";
  return (
    <section className="panel" aria-label={name}>
      <div className="panel-heading">
        <h2>{name}</h2>
        <button disabled={busy} onClick={() => void run()}>
          {busy ? "Checking…" : "Check for Updates"}
        </button>
      </div>
      <ErrorBox error={error} />
      {!check && (
        <p className="muted">
          Not checked yet.{" "}
          <HelpTip as="span" doc="hosts" section="Package updates">
            Checking lists pending updates with the Server&rsquo;s package
            manager, or Windows Update, changing nothing.
          </HelpTip>
        </p>
      )}
      {check && (
        <>
          <p>
            <strong>{check.distribution || "Unknown system"}</strong>
            {check.manager && " · " + check.manager} · checked{" "}
            {formatDateTime(check.checkedAt)}
          </p>
          {check.error && parseBlock(check.error) ? (
            <ErrorBox error={check.error} />
          ) : check.error ? (
            <p className="notice" role="note">
              {check.error}
            </p>
          ) : (
            <p>
              {check.updates.length === 0
                ? "Up to date."
                : `${check.updates.length} ${check.updates.length === 1 ? "update" : "updates"} pending${check.security ? `, ${check.security} for security` : ""}.`}
              {check.rebootRequired && " A restart is needed."}
            </p>
          )}
          {age !== null && !windows && (
            <p
              className={age > 7 ? "notice" : "muted"}
              role="note"
              aria-label="Package lists age"
            >
              Package lists refreshed {formatDateTime(check.metadataAt!)}
              {age > 7 &&
                ` — ${Math.floor(age)} days ago. Refresh them on the Server (${refresh[check.manager] ?? "with its package manager"}) for current results.`}
            </p>
          )}
          {check.updates.length > 0 && windows && (
            <TableWrap>
              <table aria-label="Pending updates">
                <thead>
                  <tr>
                    <th>Update</th>
                    <th>Severity</th>
                    <th>Published</th>
                    <th>Restart</th>
                  </tr>
                </thead>
                <tbody>
                  {check.updates.slice(0, 500).map((u) => (
                    <tr key={u.name + u.available}>
                      <td>
                        {u.title || u.name}{" "}
                        {u.security && <Badge tone="bad">Security</Badge>}
                        <small>
                          {[
                            u.name,
                            u.repository,
                            u.sizeBytes ? "up to " + bytes(u.sizeBytes) : "",
                            u.cves?.length
                              ? `${u.cves.length} vulnerabilities`
                              : "",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                      </td>
                      <td>
                        {u.severity || <span className="muted">Not rated</span>}
                      </td>
                      <td>{u.published ? formatDate(u.published) : ""}</td>
                      <td>
                        {u.restart === "never"
                          ? "Not needed"
                          : u.restart === "always"
                            ? "Needed"
                            : "May be needed"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {!!check.leftOut?.length && (
            <details>
              <summary>
                {check.leftOut.length} optional, not part of these
              </summary>
              <ul>
                {check.leftOut.map((t) => (
                  <li key={t}>{t}</li>
                ))}
              </ul>
              <p className="muted">
                Previews and new versions of Windows are installed on the
                computer itself.
              </p>
            </details>
          )}
          {check.updates.length > 0 && !windows && (
            <TableWrap>
              <table aria-label="Pending updates">
                <thead>
                  <tr>
                    <th>Package</th>
                    <th>Version</th>
                    <th>From</th>
                  </tr>
                </thead>
                <tbody>
                  {check.updates.slice(0, 500).map((u) => (
                    <tr key={u.name}>
                      <td>
                        {u.name}{" "}
                        {u.security && <Badge tone="bad">Security</Badge>}
                      </td>
                      <td className="mono">
                        {u.current ? u.current + " → " : ""}
                        {u.available}
                      </td>
                      <td>{u.repository}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {!check.error && (
            <PackagePlans
              environment={environment}
              windows={windows}
              pending={check.updates}
              checkedAt={check.checkedAt}
              onChange={() =>
                void api<UpdateCheck>(
                  `/environments/${environment}/host/updates`,
                )
                  .then(setCheck)
                  .catch(() => {})
              }
            />
          )}
          <details>
            <summary>Evidence</summary>
            <pre className="mono" aria-label="Update check evidence">
              $ {check.command}
              {"\n"}
              {check.evidence}
            </pre>
          </details>
        </>
      )}
    </section>
  );
}
