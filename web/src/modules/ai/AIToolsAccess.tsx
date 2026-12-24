// AI Tools and Access (docs/MCP.md): the MCP tools an AI client of yours
// would get at each tier and why the others are left out, the requests AI
// clients made, and for administrators everyone's clients and how clients
// may connect.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, SectionTitle, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { Button } from "../../components/Button";
import { HelpTip } from "../../components/HelpTip";
import { pageHash } from "../../lib/workspaces";
import { AIClients, OAuthClients } from "./AIClients";
import { AIPresets } from "./AIPresets";
import {
  byDomain,
  tierText,
  tierTitle,
  tiers,
  type AccessSettings,
  type AccessView,
  type AIRequest,
  type Tier,
  type ToolPreview,
} from "./access";
import "./ai.css";
import { SettingScope } from "../../components/SettingsSection";

export default function AIToolsAccess({ admin }: { admin: boolean }) {
  const [tier, setTier] = useState<Tier>("read");
  const [preview, setPreview] = useState<ToolPreview | null>(null);
  const [view, setView] = useState<AccessView | null>(null);
  const [requests, setRequests] = useState<AIRequest[]>([]);
  const [me, setMe] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const [p, v, r, u] = await Promise.all([
        api<ToolPreview>(`/mcp/tools?tier=${tier}`),
        api<AccessView>(admin ? "/ai/access?all=1" : "/ai/access"),
        api<AIRequest[]>(
          admin ? "/ai/access/requests?all=1" : "/ai/access/requests",
        ),
        api<{ id: string }>("/me"),
      ]);
      setPreview(p);
      setView(v);
      setRequests(r);
      setMe(u.id);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [tier, admin]);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);

  const groups = preview ? byDomain(preview.tools, preview.domains) : [];
  const allowedCount = preview?.tools.filter((t) => t.allowed).length ?? 0;
  return (
    <section className="page ai-tools">
      <SectionTitle
        helpDoc="ai.mcp"
        eyebrow="Artificial Intelligence"
        title="AI Tools and Access"
        description="The tools an AI client of yours gets, the requests clients made, and how clients may connect."
      />
      <ErrorBox error={error} />
      <Panel title="Your Tools">
        <div className="ai-layer">
          <Field label="Tier">
            <select
              value={tier}
              onChange={(e) => setTier(e.target.value as Tier)}
            >
              {tiers.map((t) => (
                <option key={t} value={t}>
                  {tierTitle(t)}
                </option>
              ))}
            </select>
          </Field>
          <p className="help-text">{tierText(tier)}</p>
        </div>
        <HelpTip doc="ai.mcp" section="Which tools a client gets">
          A client gets a tool only when the AI permission rules allow it for
          you, you may use the page yourself, and the client's tier and scopes
          include it. Change the rules on{" "}
          <a href={pageHash("AI permissions")}>AI Permissions</a>.
        </HelpTip>
        {preview && (
          <p role="status">
            {allowedCount} of {preview.tools.length} tools at the{" "}
            {tierTitle(tier)} tier.
          </p>
        )}
        {groups.map(({ domain, tools }) => (
          <details key={domain.Name} className="ai-domain">
            <summary>
              {domain.Title}{" "}
              <span className="muted">
                ({tools.filter((t) => t.allowed).length} of {tools.length})
              </span>
            </summary>
            <TableWrap label={`${domain.Title} tools`}>
              <table>
                <thead>
                  <tr>
                    <th scope="col">Tool</th>
                    <th scope="col">Tier</th>
                    <th scope="col">For a Client of Yours</th>
                  </tr>
                </thead>
                <tbody>
                  {tools.map((t) => (
                    <tr key={t.name}>
                      <th scope="row" data-label="Tool">
                        {t.title || t.name}
                        <small className="muted ai-sub mono">{t.name}</small>
                      </th>
                      <td data-label="Tier">{tierTitle(t.tier)}</td>
                      <td data-label="For a Client of Yours">
                        <Status tone={t.allowed ? "good" : "neutral"}>
                          {t.allowed ? "Included" : "Left out"}
                        </Status>
                        {t.reason && (
                          <small className="muted ai-why">{t.reason}</small>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </details>
        ))}
      </Panel>
      {admin && preview && (
        <AIPresets tools={preview.tools} onChange={() => void load()} />
      )}
      <Panel title={admin ? "AI Requests" : "Your AI Requests"}>
        {requests.length === 0 ? (
          <p className="muted">
            Propose and act requests from AI clients appear here. Each waits for
            an Approval before anything runs.
          </p>
        ) : (
          <TableWrap label="AI requests">
            <table>
              <thead>
                <tr>
                  <th scope="col">Request</th>
                  <th scope="col">Client</th>
                  {admin && <th scope="col">Person</th>}
                  <th scope="col">State</th>
                  <th scope="col">Asked</th>
                </tr>
              </thead>
              <tbody>
                {requests.map((r) => (
                  <tr key={r.id}>
                    <th scope="row" data-label="Request">
                      {r.title}
                      <small className="muted ai-sub">
                        {r.kind === "act" ? "Act" : "Propose"} · {r.tool}
                      </small>
                    </th>
                    <td data-label="Client">{r.client}</td>
                    {admin && <td data-label="Person">{r.username}</td>}
                    <td data-label="State">
                      <Status tone={requestTone(r.state)}>
                        {stateTitle(r.state)}
                      </Status>
                      {r.state === "waiting" && (
                        <a className="ai-sub" href={pageHash("Approvals")}>
                          Open Approvals
                        </a>
                      )}
                      {r.error && (
                        <small className="muted ai-why">{r.error}</small>
                      )}
                    </td>
                    <td data-label="Asked">
                      <Ago at={r.createdAt} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      {view && admin && (
        <AIClients view={view} onChange={load} everyone me={me} />
      )}
      {view && admin && (
        <OAuthClients clients={view.clients ?? []} onChange={load} />
      )}
      {view && admin && (
        <AccessSettingsForm settings={view.settings} onSaved={load} />
      )}
      {view && (
        <Panel title="Endpoint">
          <p>
            MCP endpoint: <code className="ai-endpoint">{view.endpoint}</code>
          </p>
          <p className="help-text">
            Revisions served: {preview?.versions.join(", ")}. Streamable HTTP;
            each request is answered with JSON.
          </p>
        </Panel>
      )}
    </section>
  );
}

const requestTone = (s: string) =>
  s === "done"
    ? "good"
    : s === "failed"
      ? "bad"
      : s === "waiting" || s === "running"
        ? "warn"
        : "neutral";
const stateTitle = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

function AccessSettingsForm({
  settings,
  onSaved,
}: {
  settings: AccessSettings;
  onSaved: () => void;
}) {
  const [s, setS] = useState(settings);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  useEffect(() => setS(settings), [settings]);
  const num = (
    k: keyof AccessSettings,
    label: string,
    min: number,
    max: number,
    hint: string,
  ) => (
    <Field label={label} hint={hint}>
      <input
        type="number"
        min={min}
        max={max}
        value={s[k] as number}
        onChange={(e) => setS({ ...s, [k]: Number(e.target.value) })}
      />
    </Field>
  );
  async function save() {
    setError("");
    setSaved(false);
    try {
      await api("/ai/access/settings", "PUT", s);
      setSaved(true);
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="How Clients May Connect">
      <SettingScope scope="workspace" value={s} saved={settings} />
      <form
        className="ai-policy"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <fieldset className="ai-checks">
          <legend>OAuth</legend>
          <label>
            <input
              type="checkbox"
              checked={s.oauthEnabled}
              onChange={(e) => setS({ ...s, oauthEnabled: e.target.checked })}
            />{" "}
            Hosted clients may sign in with OAuth
          </label>
          <label>
            <input
              type="checkbox"
              checked={s.registration}
              disabled={!s.oauthEnabled}
              onChange={(e) => setS({ ...s, registration: e.target.checked })}
            />{" "}
            Clients may register themselves (dynamic client registration)
          </label>
          <label>
            <input
              type="checkbox"
              checked={s.metadataClients}
              disabled={!s.oauthEnabled}
              onChange={(e) =>
                setS({ ...s, metadataClients: e.target.checked })
              }
            />{" "}
            Accept clients named by a client metadata document address
          </label>
        </fieldset>
        <div className="ai-models">
          {num("accessMinutes", "Access Token Minutes", 5, 60, "5 to 60.")}
          {num(
            "grantDays",
            "Approval Days",
            1,
            365,
            "How long an approved client lasts.",
          )}
          {num("keyMaxDays", "Longest AI Key (Days)", 1, 365, "1 to 365.")}
          {num(
            "clientRate",
            "Requests per Minute per Client",
            1,
            6000,
            "For one key or approved client.",
          )}
          {num(
            "userRate",
            "Requests per Minute per Person",
            1,
            6000,
            "Across a person's clients.",
          )}
          {num(
            "maxResults",
            "Items per Tool Result",
            10,
            500,
            "Longer lists are paged.",
          )}
        </div>
        <div className="form-actions">
          <Button type="submit" className="primary" busyLabel="Saving…">
            Save Settings
          </Button>
          {saved && <span role="status">Saved.</span>}
        </div>
      </form>
    </Panel>
  );
}
