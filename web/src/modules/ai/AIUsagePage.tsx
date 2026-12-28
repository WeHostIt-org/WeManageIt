// AI Usage (docs/AI.md): a workspace's AI use with its limits and prices
// (moved here from Automation), and, for administrators and Manage AI
// holders, each person's use and personal limits.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Tabs } from "../../components/workspace";
import AIUsage from "../flows/AIUsage";
import type { Workspace } from "../workspaces/shared";
import { compact, usd, type UsageRow, type UserLimit } from "./model";

type People = { month: string; rows: UsageRow[]; limits: UserLimit[] };

export default function AIUsagePage({
  workspace,
  admin,
}: {
  workspace: Workspace | null;
  admin: boolean;
}) {
  const [tab, setTab] = useState(workspace ? "workspace" : "people");
  // Manage AI holders see people's use too; the overview says who they are.
  const [manager, setManager] = useState(admin);
  useEffect(() => {
    api<{ manager: boolean }>("/ai/overview")
      .then((o) => setManager(admin || o.manager))
      .catch(() => setManager(admin));
  }, [admin]);
  const tabs = [
    ...(workspace ? [{ id: "workspace", label: "Workspace" }] : []),
    ...(manager ? [{ id: "people", label: "People" }] : []),
  ];
  if (tabs.length === 0)
    return (
      <section className="page">
        <SectionTitle
          helpDoc="ai"
          eyebrow="Artificial Intelligence"
          title="AI Usage"
          description="What AI used this month, by workspace and by person."
        />
        <Empty title="No Workspace">
          <span className="help-text">
            AI usage is shown for a workspace you belong to. Open one from
            Automation first.
          </span>
        </Empty>
      </section>
    );
  const active = tabs.some((t) => t.id === tab) ? tab : tabs[0].id;
  const content =
    active === "workspace" && workspace ? (
      <AIUsage workspace={workspace} />
    ) : (
      <PeopleUsage admin={admin} />
    );
  if (tabs.length < 2) return content;
  return (
    <Tabs label="AI usage views" tabs={tabs} active={active} onChange={setTab}>
      {content}
    </Tabs>
  );
}

function PeopleUsage({ admin }: { admin: boolean }) {
  const [data, setData] = useState<People | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<UserLimit | null>(null);
  const load = useCallback(async () => {
    try {
      setData(await api<People>("/ai/usage/users"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/ai"], load);
  const people = new Map<
    string,
    { name: string; calls: number; tokens: number; cost: number }
  >();
  for (const r of data?.rows ?? []) {
    const p = people.get(r.userId) ?? {
      name: r.username || r.userId,
      calls: 0,
      tokens: 0,
      cost: 0,
    };
    p.calls += r.calls;
    p.tokens += r.inputTokens + r.outputTokens;
    p.cost += r.costUsd;
    people.set(r.userId, p);
  }
  return (
    <section className="page ai-people">
      <SectionTitle
        helpDoc="ai"
        eyebrow="Artificial Intelligence"
        title="AI Usage by Person"
        description={`What each person's AI calls used in ${data?.month ?? "this month"}, and their personal limits.`}
        action={
          admin && (
            <button
              type="button"
              onClick={() =>
                setEditing({
                  userId: "",
                  provider: "",
                  capUsd: null,
                  tokens: null,
                })
              }
            >
              Set Personal Limit
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {data && people.size === 0 && (
        <Empty title="No AI Use This Month">
          <span className="help-text">
            Calls people make through Flows and AI features appear here.
          </span>
        </Empty>
      )}
      {people.size > 0 && (
        <TableWrap label="AI usage by person">
          <table>
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col" className="num">
                  Calls
                </th>
                <th scope="col" className="num">
                  Tokens
                </th>
                <th scope="col" className="num">
                  Cost
                </th>
              </tr>
            </thead>
            <tbody>
              {[...people.entries()].map(([id, p]) => (
                <tr key={id}>
                  <th scope="row" data-label="Person">
                    {p.name}
                  </th>
                  <td data-label="Calls" className="num">
                    {p.calls}
                  </td>
                  <td data-label="Tokens" className="num">
                    {compact(p.tokens)}
                  </td>
                  <td data-label="Cost" className="num">
                    {usd(p.cost)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {data && data.limits.length > 0 && (
        <>
          <h2>Personal Limits</h2>
          <TableWrap label="Personal AI limits">
            <table>
              <thead>
                <tr>
                  <th scope="col">Person</th>
                  <th scope="col">Provider</th>
                  <th scope="col" className="num">
                    Monthly Cap
                  </th>
                  <th scope="col" className="num">
                    Token Budget
                  </th>
                  {admin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {data.limits.map((l) => (
                  <tr key={l.userId + l.provider}>
                    <th scope="row" data-label="Person">
                      {l.userId ? l.username || l.userId : "Everyone"}
                    </th>
                    <td data-label="Provider">
                      {l.provider || "All Providers"}
                    </td>
                    <td data-label="Monthly Cap" className="num">
                      {l.capUsd === null ? "None" : usd(l.capUsd)}
                    </td>
                    <td data-label="Token Budget" className="num">
                      {l.tokens === null ? "None" : compact(l.tokens)}
                    </td>
                    {admin && (
                      <td data-label="Actions" className="row-actions">
                        <button type="button" onClick={() => setEditing(l)}>
                          Edit
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      {editing && (
        <LimitDialog
          limit={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function LimitDialog({
  limit,
  onClose,
  onSaved,
}: {
  limit: UserLimit;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [users, setUsers] = useState<{ id: string; username: string }[]>([]);
  const [userId, setUserId] = useState(limit.userId);
  const [provider, setProvider] = useState(limit.provider);
  const [cap, setCap] = useState(
    limit.capUsd === null ? "" : String(limit.capUsd),
  );
  const [tokens, setTokens] = useState(
    limit.tokens === null ? "" : String(limit.tokens),
  );
  const [error, setError] = useState("");
  useEffect(() => {
    api<{ id: string; username: string }[]>("/users")
      .then(setUsers)
      .catch(() => setUsers([]));
  }, []);
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/ai/limits/users", "PUT", {
        userId,
        provider,
        capUsd: cap === "" ? null : Number(cap),
        tokens: tokens === "" ? null : Number(tokens),
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Personal AI Limit" onClose={onClose}>
      <form onSubmit={(e) => void submit(e)}>
        <Field label="Person">
          <select value={userId} onChange={(e) => setUserId(e.target.value)}>
            <option value="">Everyone</option>
            {users.map((u) => (
              <option key={u.id} value={u.id}>
                {u.username}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Provider"
          hint="A provider type such as ai_anthropic; empty covers all."
        >
          <input
            value={provider}
            onChange={(e) => setProvider(e.target.value)}
          />
        </Field>
        <Field label="Monthly Cap (USD)" hint="Empty for none.">
          <input
            type="number"
            min={0}
            step="0.01"
            value={cap}
            onChange={(e) => setCap(e.target.value)}
          />
        </Field>
        <Field label="Monthly Token Budget" hint="Empty for none.">
          <input
            type="number"
            min={0}
            step={1}
            value={tokens}
            onChange={(e) => setTokens(e.target.value)}
          />
        </Field>
        <p className="help-text small">
          Leave both empty to remove this limit.
        </p>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save Limit
          </button>
        </div>
      </form>
    </Modal>
  );
}
