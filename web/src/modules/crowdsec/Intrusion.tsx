import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, MetricStrip, Panel } from "../../components/workspace";
import { ActionDialog, HistoryTable, requested } from "./CrowdSec";
import { originText, protectedLines, type Overview } from "./model";

/** NeverBanDialog edits the Never Ban list Fail2ban and CrowdSec share. */
function NeverBanDialog({
  list,
  version,
  onClose,
}: {
  list: string[];
  version: number;
  onClose: () => void;
}) {
  const [text, setText] = useState(list.join("\n")),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function save() {
    setBusy(true);
    setError("");
    try {
      await api("/intrusion/never-ban", "PUT", {
        neverBan: protectedLines(text),
        version,
      });
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Never Ban" onClose={onClose}>
      <ErrorBox error={error} />
      <Field
        label="Addresses and Ranges"
        keepHint
        hint="One per line. Fail2ban and CrowdSec never ban them from WeManageIt, and a ban on them raises a critical alert."
      >
        <textarea
          rows={8}
          value={text}
          placeholder={"203.0.113.10\n10.0.0.0/8"}
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button className="primary" disabled={busy} onClick={() => void save()}>
          {busy ? "Saving…" : "Save List"}
        </button>
      </div>
    </Modal>
  );
}

/** IntrusionPage shows what Fail2ban and CrowdSec block across the fleet,
 * the shared Never Ban list and recent history. */
export default function IntrusionPage({ user }: { user: User }) {
  const [o, setO] = useState<Overview | null>(null),
    [editing, setEditing] = useState(false),
    [unban, setUnban] = useState<string | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setO(await api<Overview>("/intrusion"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/crowdsec", "api:/fail2ban"], load, {
    dirty: () => editing || !!unban,
  });
  const act = user.role === "admin" || user.role === "operator";
  const engines = o?.fail2ban ? "Fail2ban and CrowdSec" : "CrowdSec";
  return (
    <>
      <SectionTitle
        helpDoc="crowdsec"
        eyebrow="SECURITY"
        title="Intrusion Protection"
        description={`What ${engines} block across your Servers.`}
        action={
          user.role === "admin" && o ? (
            <button onClick={() => setEditing(true)}>
              Edit Never Ban List
            </button>
          ) : undefined
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!o && !error && <LoadingPlaceholder label="Loading…" kind="overview" />}
      {o && (
        <>
          <MetricStrip
            label="Blocked addresses"
            items={[
              ...(o.fail2ban
                ? [{ label: "Blocked by Fail2ban", value: o.fail2banBlocked }]
                : []),
              { label: "Blocked by CrowdSec", value: o.crowdsecBlocked },
              ...(o.fail2ban
                ? [{ label: "Blocked by Both", value: o.both }]
                : []),
              { label: "Never Ban Entries", value: o.neverBan.length },
            ]}
          />
          <Panel
            title="Blocked Addresses"
            meta="Blocked by both engines first"
            flush
          >
            {o.blocked.length === 0 ? (
              <Empty title="Nothing Blocked">
                No address is blocked right now. Community blocklists are left
                out.
              </Empty>
            ) : (
              <div className="table-scroll">
                <table aria-label="Blocked addresses">
                  <thead>
                    <tr>
                      <th>Value</th>
                      <th>Engines</th>
                      <th>Where</th>
                      <th>Reason</th>
                      <th>Since</th>
                      {act && <th aria-label="Actions" />}
                    </tr>
                  </thead>
                  <tbody>
                    {o.blocked.map((b) => (
                      <tr key={b.value}>
                        <td>
                          <code>{b.value}</code>
                        </td>
                        <td>
                          {b.engines
                            .map((e) =>
                              e === "fail2ban" ? "Fail2ban" : "CrowdSec",
                            )
                            .join(", ")}
                        </td>
                        <td>
                          {b.places
                            .slice(0, 3)
                            .map((p) => p.place)
                            .join(", ")}
                          {b.places.length > 3 &&
                            ` and ${b.places.length - 3} more`}
                        </td>
                        <td>
                          {[
                            ...new Set(
                              b.places.map(
                                (p) => p.reason || originText(p.origin),
                              ),
                            ),
                          ]
                            .slice(0, 2)
                            .join(", ")}
                        </td>
                        <td>
                          <Ago at={b.since} />
                        </td>
                        {act && (
                          <td>
                            {b.engines.includes("crowdsec") && (
                              <button
                                type="button"
                                onClick={() => setUnban(b.value)}
                              >
                                Unban in CrowdSec
                              </button>
                            )}
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
                {o.more && (
                  <p className="panel-note">Showing the first 1,000.</p>
                )}
              </div>
            )}
          </Panel>
          <Panel title="Never Ban" flush>
            {o.neverBan.length === 0 ? (
              <p className="panel-note">
                The list is empty. WeManageIt's own addresses and yours are
                protected anyway.
              </p>
            ) : (
              <ul className="panel-text">
                {o.neverBan.map((n) => (
                  <li key={n}>
                    <code>{n}</code>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
          <Panel title="Recent History" flush>
            {o.history.length === 0 ? (
              <p className="panel-note">No history yet.</p>
            ) : (
              <HistoryTable list={o.history} showEngine />
            )}
          </Panel>
        </>
      )}
      {editing && o && (
        <NeverBanDialog
          list={o.neverBan}
          version={o.neverBanVersion}
          onClose={() => {
            setEditing(false);
            void load();
          }}
        />
      )}
      {unban && (
        <ActionDialog
          op="unban"
          value={unban}
          path="/crowdsec/unban"
          onClose={() => setUnban(null)}
          onDone={(r) => {
            setUnban(null);
            setNotice(requested(r));
            void load();
          }}
        />
      )}
    </>
  );
}
