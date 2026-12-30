// Rule sets across Servers (docs/FIREWALL.md#rule-sets-and-changes): one
// rule set applied to several Servers, one after the other, and the rules of
// several Servers side by side.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { MetricStrip, Status } from "../../components/workspace";
import { engineLabel, ruleMatch, type FirewallRule } from "./model";
import {
  comparedColumns,
  driftText,
  engineName,
  type BatchPreview,
  type Change,
  type HostGroup,
  type RuleSet,
} from "./rulesets";

/** BatchDialog applies a rule set to several of its Servers. */
export function BatchDialog({
  set,
  onClose,
  onDone,
}: {
  set: RuleSet;
  onClose: () => void;
  onDone: () => void;
}) {
  const [chosen, setChosen] = useState<string[]>(
      set.servers
        .filter((s) => s.drift !== "in_sync")
        .map((s) => s.environmentId),
    ),
    [preview, setPreview] = useState<BatchPreview | null>(null),
    [name, setName] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const body = { servers: chosen, confirmMode: "auto", windowSeconds: 0 };
  async function run(step: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await step();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const check = () =>
    run(async () => {
      setPreview(
        await api<BatchPreview>(
          `/firewall/rulesets/${set.id}/apply/preview`,
          "POST",
          body,
        ),
      );
      setName("");
    });
  const apply = () =>
    run(async () => {
      await api<Change[]>(`/firewall/rulesets/${set.id}/apply`, "POST", {
        ...body,
        digest: preview?.digest,
        confirmRuleSet: name,
      });
      onDone();
    });
  return (
    <Modal title={`Apply ${set.name} to Several`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!preview ? (
        <>
          <p className="help-text">
            The preview reads each Server again. The changes then run one after
            the other and stop at the first Server where one is not confirmed.
          </p>
          <fieldset>
            <legend>Servers</legend>
            {set.servers.map((s) => {
              const d = driftText(s.drift);
              return (
                <label className="check" key={s.environmentId}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(s.environmentId)}
                    onChange={(e) =>
                      setChosen((c) =>
                        e.target.checked
                          ? [...c, s.environmentId]
                          : c.filter((x) => x !== s.environmentId),
                      )
                    }
                  />{" "}
                  {s.name} <Status tone={d.tone}>{d.text}</Status>
                </label>
              );
            })}
          </fieldset>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy || chosen.length === 0}
              onClick={() => void check()}
            >
              {busy ? "Checking…" : "Preview Changes"}
            </button>
          </div>
        </>
      ) : (
        <>
          <MetricStrip
            label="Changes preview"
            items={[
              { label: "Servers That Change", value: preview.ready },
              {
                label: "Left as They Are",
                value: preview.items.length - preview.ready,
              },
              {
                label: "Approval",
                value: preview.needsApproval ? "Needed" : "Not Needed",
              },
            ]}
          />
          <div className="table-scroll">
            <table aria-label="What changes on each Server">
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Written To</th>
                  <th>Change</th>
                </tr>
              </thead>
              <tbody>
                {preview.items.map((i) => (
                  <tr key={i.environmentId}>
                    <td>{i.server}</td>
                    <td>{i.preview ? engineName(i.preview.engine) : "-"}</td>
                    <td>
                      {i.problem ? (
                        <>
                          <Status tone="bad">Left Out</Status>
                          <div className="muted">{i.problem}</div>
                        </>
                      ) : i.preview?.unchanged ? (
                        <Status tone="good">Already There</Status>
                      ) : (
                        `${i.preview?.added ?? 0} lines added, ${i.preview?.removed ?? 0} removed`
                      )}
                      {i.preview?.warnings.map((w) => (
                        <div className="muted" key={w}>
                          {w}
                        </div>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Field
            label="Type the Rule Set's Name"
            hint={preview.confirmRuleSet}
            keepHint
          >
            <input
              value={name}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <p className="help-text">
            Each Server goes back to its previous rules by itself unless its
            agent reaches Core again in time.
            {preview.needsApproval && " One approval covers all of them."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setPreview(null)}>
              Back
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                busy ||
                preview.ready === 0 ||
                name.trim() !== preview.confirmRuleSet
              }
              onClick={() => void apply()}
            >
              {busy
                ? "Applying…"
                : preview.ready === 1
                  ? "Apply to 1 Server"
                  : `Apply to ${preview.ready} Servers`}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}

type Comparison = {
  servers: {
    id: string;
    name: string;
    state: string;
    controlling: string;
    rules: number;
    truncated: boolean;
  }[];
  rows: {
    kind: "rule" | "default";
    rule: FirewallRule;
    editable: boolean;
    generated: boolean;
    servers: string[];
    same: boolean;
  }[];
  same: number;
  different: number;
  truncated: boolean;
};

const shownRows = 300;

/** CompareDialog lines up the rules of a group's Servers, or of chosen
 * ones. */
export function CompareDialog({
  groups,
  servers,
  onClose,
}: {
  groups: HostGroup[];
  servers: { id: string; name: string }[];
  onClose: () => void;
}) {
  const [group, setGroup] = useState(
      groups.find((g) => g.servers.length > 1)?.id ?? "",
    ),
    [chosen, setChosen] = useState<string[]>([]),
    [data, setData] = useState<Comparison | null>(null),
    [all, setAll] = useState(false),
    [generated, setGenerated] = useState(false),
    [error, setError] = useState("");
  const query = group
    ? `group=${group}`
    : chosen.length > 1
      ? `servers=${chosen.join(",")}`
      : "";
  useEffect(() => {
    let live = true;
    setData(null);
    setError("");
    if (query)
      api<Comparison>(`/firewall/rulesets/compare?${query}`)
        .then((d) => live && setData(d))
        .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [query]);
  const rows =
    data?.rows.filter((r) => (all || !r.same) && (generated || !r.generated)) ??
    [];
  const readable = data?.servers.filter((s) => s.state === "ok") ?? [];
  const columns = comparedColumns(readable.length);
  return (
    <Modal title="Compare Servers" onClose={onClose} wide>
      <ErrorBox error={error} />
      <Field label="Servers">
        <select value={group} onChange={(e) => setGroup(e.target.value)}>
          {groups
            .filter((g) => g.servers.length > 1)
            .map((g) => (
              <option key={g.id} value={g.id}>
                Group {g.name}
              </option>
            ))}
          <option value="">Chosen Servers</option>
        </select>
      </Field>
      {!group && (
        <fieldset>
          <legend>Choose at Least Two</legend>
          {servers.map((s) => (
            <label className="check" key={s.id}>
              <input
                type="checkbox"
                checked={chosen.includes(s.id)}
                onChange={(e) =>
                  setChosen((c) =>
                    e.target.checked
                      ? [...c, s.id]
                      : c.filter((x) => x !== s.id),
                  )
                }
              />{" "}
              {s.name}
            </label>
          ))}
        </fieldset>
      )}
      {query && !data && !error && (
        <p className="panel-note" role="status">
          Comparing…
        </p>
      )}
      {data && (
        <>
          <p role="status">
            {data.different} different, {data.same} the same on all{" "}
            {readable.length} Servers.
            {data.servers.length > readable.length &&
              ` Not read, so left out: ${data.servers
                .filter((s) => s.state !== "ok")
                .map((s) => s.name)
                .join(", ")}.`}
          </p>
          <div className="toolbar">
            <label className="check">
              <input
                type="checkbox"
                checked={all}
                onChange={(e) => setAll(e.target.checked)}
              />{" "}
              Show What Is the Same
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={generated}
                onChange={(e) => setGenerated(e.target.checked)}
              />{" "}
              Show Rules Programs Write Themselves
            </label>
          </div>
          {rows.length === 0 ? (
            <p className="panel-note">No difference.</p>
          ) : (
            <div className="table-scroll">
              <table aria-label="Rules compared across Servers">
                <thead>
                  <tr>
                    <th>Rule</th>
                    <th>Kept By</th>
                    {columns ? (
                      readable.map((s) => <th key={s.id}>{s.name}</th>)
                    ) : (
                      <th>Missing On</th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {rows.slice(0, shownRows).map((r, i) => (
                    <tr key={i}>
                      <td>
                        {r.kind === "default"
                          ? `Default for ${r.rule.chain || r.rule.direction}: ${r.rule.action}`
                          : `${r.rule.action}: ${ruleMatch(r.rule)}`}
                        {r.rule.comment && (
                          <div className="muted">{r.rule.comment}</div>
                        )}
                      </td>
                      <td>
                        {r.editable ? "WeManageIt" : engineLabel(r.rule.engine)}
                        {!r.editable && (
                          <div className="muted">Read only here</div>
                        )}
                      </td>
                      {columns ? (
                        readable.map((s) => (
                          <td key={s.id}>
                            {r.servers.includes(s.id) ? (
                              <Status tone={r.same ? "good" : "warn"}>
                                Yes
                              </Status>
                            ) : (
                              <Status tone="neutral">No</Status>
                            )}
                          </td>
                        ))
                      ) : (
                        <td>
                          {readable
                            .filter((s) => !r.servers.includes(s.id))
                            .map((s) => s.name)
                            .join(", ") || "None"}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {(rows.length > shownRows || data.truncated) && (
            <p className="panel-note">
              Only the first {Math.min(rows.length, shownRows)} rules are shown.
            </p>
          )}
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
