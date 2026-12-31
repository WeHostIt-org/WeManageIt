// Advertising's Connections (#Advertising%20connections): the apps this
// installation signs in with at the ad networks, the sign-ins, the ad
// accounts and who may use each (docs/ADVERTISING.md).
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { Combobox } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { NetworkName } from "./SpendChart";
import {
  accountState,
  addable,
  connectedIn,
  connectionsHash,
  isSignInAddress,
  levels,
  networkNames,
  pageHash,
  pickPerson,
  signInState,
  type Access,
  type Account,
  type Connection,
  type ConnectionList,
  type Grant,
  type Level,
  type NetworkApp,
  type NetworkId,
  type NetworkList,
  type Overview,
  type Person,
} from "./model";
import { ClientOf, Results } from "./Results";
import "./advertising.css";

const maxAge = 30_000;
const changed = () => invalidateCached("/advertising");

type Dialog =
  | { kind: "connect" }
  | { kind: "app"; app: NetworkApp }
  | { kind: "accounts"; id: string }
  | { kind: "access"; account: Account }
  | { kind: "client"; account: Account };

// leave sends the browser to a network's own sign-in.
async function leave(network: NetworkId) {
  const { url } = await api<{ url: string }>(
    `/advertising/networks/${network}/sign-in`,
    "POST",
  );
  if (!isSignInAddress(url)) throw new Error("The sign-in address is not safe");
  location.assign(url);
}

export default function AdvertisingConnections() {
  // The overview says whether the person manages the sign-ins, and lists
  // the accounts they may see.
  const read = useList<Overview>("/advertising?days=7", {
    maxAge,
    isEmpty: () => false,
  });
  const o = read.data;
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const run = async (work: () => Promise<unknown>, done = "") => {
    setError("");
    setNotice("");
    try {
      await work();
      changed();
      setNotice(done);
    } catch (e) {
      setError(message(e));
    }
  };
  // A network returns here after a sign-in: choose its accounts next.
  useEffect(() => {
    const id = connectedIn(location.hash);
    if (!id) return;
    history.replaceState(null, "", connectionsHash);
    setNotice("Signed in. Choose the ad accounts to use.");
    setDialog({ kind: "accounts", id });
  }, []);
  const close = () => {
    setDialog(null);
    setNotice("");
  };
  const props = { run, open: setDialog };
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title="Connections"
        description="Ad networks, who may use each account, and where results come from."
        action={
          o?.manage && (
            <button
              type="button"
              className="primary"
              onClick={() => setDialog({ kind: "connect" })}
            >
              <Plus size={16} aria-hidden="true" />
              Connect a Network
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ListState read={read} loading="Loading connections…" empty={null}>
        {o && (
          <div className="ad-stack">
            {o.manage ? (
              <Managed {...props} />
            ) : (
              <Accounts accounts={o.accounts} {...props} />
            )}
            <Results />
            <WhoMay />
          </div>
        )}
      </ListState>
      {dialog?.kind === "connect" && (
        <Connect
          onClose={close}
          onApp={(app) => setDialog({ kind: "app", app })}
        />
      )}
      {dialog?.kind === "app" && (
        <AppForm
          app={dialog.app}
          onClose={() => setDialog({ kind: "connect" })}
        />
      )}
      {dialog?.kind === "accounts" && (
        <ChooseAccounts key={dialog.id} id={dialog.id} onClose={close} />
      )}
      {dialog?.kind === "access" && (
        <WhoUses account={dialog.account} onClose={close} />
      )}
      {dialog?.kind === "client" && (
        <ClientOf account={dialog.account} onClose={close} />
      )}
    </>
  );
}

type Tools = {
  run: (work: () => Promise<unknown>, done?: string) => Promise<void>;
  open: (d: Dialog) => void;
};

function Managed({ run, open }: Tools) {
  const read = useList<ConnectionList>("/advertising/connections", {
    maxAge,
    isEmpty: (d) => d.connections.length === 0,
  });
  const connections = read.data?.connections ?? [];
  return (
    <ListState
      read={read}
      loading="Loading connections…"
      empty={
        <Panel title="Ad Accounts" flush>
          <Empty
            title="No Network Connected"
            action={
              <button type="button" onClick={() => open({ kind: "connect" })}>
                Connect a Network
              </button>
            }
          >
            Sign in to Meta, Google or TikTok to read your ad accounts.
          </Empty>
        </Panel>
      }
    >
      <Accounts
        accounts={connections.flatMap((c) =>
          (c.accounts ?? []).filter((a) => a.used),
        )}
        connections={connections}
        run={run}
        open={open}
      />
      <SignIns connections={connections} run={run} open={open} />
    </ListState>
  );
}

const grantsText = (n: number) =>
  n === 0
    ? "Those who see all advertising"
    : n === 1
      ? "1 person or group"
      : `${n} people and groups`;

function Accounts({
  accounts,
  connections,
  run,
  open,
}: { accounts: Account[]; connections?: Connection[] } & Tools) {
  return (
    <Panel title="Ad Accounts" flush>
      {accounts.length === 0 ? (
        <Empty title={connections ? "No Account Chosen" : "No Ad Accounts"}>
          {connections
            ? "Use Choose Accounts beside a sign-in below."
            : "Ask someone who manages Advertising to give you access to an ad account."}
        </Empty>
      ) : (
        <TableWrap label="Ad accounts" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Account</th>
                <th scope="col">Network</th>
                <th scope="col">State</th>
                <th scope="col">Last Read</th>
                <th scope="col">Who</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {accounts.map((a) => {
                const c = connections?.find((x) => x.id === a.connectionId);
                const [tone, word] = accountState(a, c);
                const note = a.status !== "active" ? a.statusNote : a.message;
                return (
                  <tr key={a.id}>
                    <th scope="row">
                      {a.name}
                      <small>
                        {a.currency}, {a.zone.replaceAll("_", " ")}
                      </small>
                    </th>
                    <td>
                      <NetworkName network={a.network} />
                    </td>
                    <td>
                      <Status tone={tone}>{word}</Status>
                      {note && <small>{note}</small>}
                    </td>
                    <td>{a.readAt ? <Ago at={a.readAt} /> : "Not yet"}</td>
                    <td>
                      {a.level === "admin"
                        ? grantsText(a.grants)
                        : "You, as " +
                          levels.find((l) => l.id === a.level)?.name}
                      {a.client && <small>Client: {a.client}</small>}
                    </td>
                    <td>
                      {a.level === "admin" && (
                        <RowMenu
                          label={a.name}
                          actions={[
                            {
                              label: "Change Who May Use It",
                              onSelect: () =>
                                open({ kind: "access", account: a }),
                            },
                            {
                              label: "Read Now",
                              disabled: !!c && c.state !== "connected",
                              reason: "Sign in to the network first",
                              onSelect: () =>
                                run(
                                  () =>
                                    api(
                                      `/advertising/accounts/${a.id}/sync`,
                                      "POST",
                                    ),
                                  `Reading ${a.name} now.`,
                                ),
                            },
                            {
                              label: "Read All Again",
                              disabled: !!c && c.state !== "connected",
                              reason: "Sign in to the network first",
                              onSelect: () =>
                                run(
                                  () =>
                                    api(
                                      `/advertising/accounts/${a.id}/sync?full=1`,
                                      "POST",
                                    ),
                                  `Reading all of ${a.name} again. This takes a while.`,
                                ),
                            },
                            ...(connections
                              ? [
                                  {
                                    label: "Show to a Client",
                                    onSelect: () =>
                                      open({ kind: "client", account: a }),
                                  },
                                ]
                              : []),
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

function SignIns({
  connections,
  run,
  open,
}: { connections: Connection[] } & Tools) {
  const actions = (c: Connection): RowAction[] => {
    const name = networkNames[c.network];
    const on = c.state === "connected";
    const offline = {
      disabled: !on,
      reason: "Sign in to the network first",
    };
    return [
      { label: "Sign In Again", onSelect: () => run(() => leave(c.network)) },
      {
        label: "List Accounts Again",
        ...offline,
        onSelect: () =>
          run(
            () => api(`/advertising/connections/${c.id}/refresh`, "POST"),
            "The accounts are up to date.",
          ),
      },
      {
        label: "Disconnect",
        danger: true,
        ...offline,
        reason: "Already disconnected",
        disabled: c.state === "disconnected",
        onSelect: async () => {
          if (
            await confirmAction({
              title: `Disconnect ${name}?`,
              body: "Reading stops and the saved sign-in is deleted. Accounts, past numbers and access stay, and signing in again carries on.",
              confirmLabel: "Disconnect",
              danger: true,
            })
          )
            await run(async () => {
              const { revoked } = await api<{ revoked: boolean }>(
                `/advertising/connections/${c.id}/disconnect`,
                "POST",
              );
              if (!revoked && on)
                throw new Error(
                  `Disconnected here, but ${name} did not confirm it. Remove the app in your ${name} account too.`,
                );
            }, `Disconnected from ${name}.`);
        },
      },
      {
        label: "Remove",
        danger: true,
        onSelect: async () => {
          if (
            await confirmAction({
              title: `Remove This ${name} Sign-In?`,
              body: "Its ad accounts, their past numbers and who may use them are deleted from WeManageIt. Nothing changes at the network.",
              confirmLabel: "Remove Sign-In",
              danger: true,
            })
          )
            await run(
              () => api(`/advertising/connections/${c.id}`, "DELETE"),
              "Removed.",
            );
        },
      },
    ];
  };
  return (
    <Panel title="Sign-Ins" flush>
      <TableWrap label="Sign-ins" className="ad-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Signed In As</th>
              <th scope="col">Network</th>
              <th scope="col">State</th>
              <th scope="col">Accounts</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {connections.map((c) => {
              const [tone, word] = signInState(c);
              const all = c.accounts ?? [];
              return (
                <tr key={c.id}>
                  <th scope="row">
                    {c.person || networkNames[c.network]}
                    <small>
                      Connected by {c.connectedBy}, {formatDate(c.connectedAt)}
                    </small>
                  </th>
                  <td>
                    <NetworkName network={c.network} />
                  </td>
                  <td>
                    <Status tone={tone}>{word}</Status>
                    {c.message && <small>{c.message}</small>}
                  </td>
                  <td>
                    {all.filter((a) => a.used).length} of {all.length} used
                  </td>
                  <td>
                    <div className="row-actions">
                      <button
                        type="button"
                        aria-label={`Choose Accounts: ${networkNames[c.network]}, ${c.person}`}
                        onClick={() => open({ kind: "accounts", id: c.id })}
                      >
                        Choose Accounts
                      </button>
                      <RowMenu
                        label={`${networkNames[c.network]}, ${c.person}`}
                        actions={actions(c)}
                      />
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function WhoMay() {
  return (
    <Panel title="Who May Do What" flush>
      <TableWrap label="Who may do what" className="ad-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Level</th>
              <th scope="col">May</th>
            </tr>
          </thead>
          <tbody>
            {levels.map((l) => (
              <tr key={l.id}>
                <th scope="row">{l.name}</th>
                <td>{l.may}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <div className="ad-more">
        <p className="muted small">
          Each level includes the ones above it. Spending limits and approvals
          apply to everyone, under{" "}
          <a href={pageHash("rules")}>Rules and Budgets</a>.
        </p>
      </div>
    </Panel>
  );
}

function Connect({
  onClose,
  onApp,
}: {
  onClose: () => void;
  onApp: (app: NetworkApp) => void;
}) {
  const read = useList<NetworkList>("/advertising/networks", {
    maxAge,
    isEmpty: () => false,
  });
  const [error, setError] = useState(""),
    [busy, setBusy] = useState("");
  const list = read.data;
  const signIn = async (n: NetworkId) => {
    setBusy(n);
    setError("");
    try {
      await leave(n);
    } catch (e) {
      setError(message(e));
      setBusy("");
    }
  };
  return (
    <Modal title="Connect a Network" onClose={onClose} medium>
      <p>
        You need an app of your own at each network. Add it once, then sign in
        with the account that may see your ads.
      </p>
      <ListState read={read} loading="Loading networks…" empty={null}>
        {list && (
          <div className="ad-connect">
            {list.redirectUrl ? (
              <Facts
                items={[
                  [
                    "Return Address for Your Apps",
                    <code className="mono ad-address">{list.redirectUrl}</code>,
                  ],
                ]}
              />
            ) : (
              <p>
                <Status tone="warn">
                  Set the public address in the sign-in settings of Identity &
                  Access first
                </Status>
              </p>
            )}
            <ul className="ad-choices">
              {list.networks.map((n) => (
                <li key={n.network}>
                  <div>
                    <NetworkName network={n.network} />
                    <small>
                      {n.configured
                        ? `App ${n.clientId}`
                        : n.needsDeveloperToken
                          ? "Needs an app and a developer token"
                          : "Needs an app"}
                    </small>
                  </div>
                  <button
                    type="button"
                    aria-label={`${n.configured ? "Change App" : "Add App"}: ${n.label}`}
                    onClick={() => onApp(n)}
                  >
                    {n.configured ? "Change App" : "Add App"}
                  </button>
                  {n.configured && (
                    <button
                      type="button"
                      className="primary"
                      disabled={!list.redirectUrl || !!busy}
                      aria-label={`Sign In: ${n.label}`}
                      onClick={() => void signIn(n.network)}
                    >
                      {busy === n.network ? "Opening…" : "Sign In"}
                    </button>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </ListState>
      <ErrorBox error={error} />
    </Modal>
  );
}

// What each network calls the two parts of an app.
const appWords: Record<NetworkId, [string, string]> = {
  meta: ["App ID", "App Secret"],
  google: ["Client ID", "Client Secret"],
  tiktok: ["App ID", "App Secret"],
};

function AppForm({ app, onClose }: { app: NetworkApp; onClose: () => void }) {
  const [id, setId] = useState(app.clientId),
    [secret, setSecret] = useState(""),
    [developer, setDeveloper] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const [idWord, secretWord] = appWords[app.network];
  const send = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await work();
      changed();
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  };
  const newSecret = !app.configured || id !== app.clientId;
  return (
    <Modal
      title={`${app.configured ? "Change" : "Add"} ${app.label} App`}
      onClose={onClose}
    >
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void send(() =>
            api(`/advertising/networks/${app.network}`, "PUT", {
              clientId: id,
              clientSecret: secret,
              developerToken: developer,
              revision: app.revision,
            }),
          );
        }}
      >
        <Field label={idWord} required>
          <input
            required
            autoComplete="off"
            maxLength={300}
            value={id}
            onChange={(e) => setId(e.target.value)}
          />
        </Field>
        <Field
          label={newSecret ? secretWord : `${secretWord} (Optional)`}
          hint={
            newSecret
              ? "Kept encrypted and never shown again."
              : "Leave it empty to keep the saved one."
          }
          keepHint
        >
          <input
            type="password"
            autoComplete="new-password"
            required={newSecret}
            maxLength={500}
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
          />
        </Field>
        {app.needsDeveloperToken && (
          <Field
            label={
              app.hasDeveloperToken
                ? "Developer Token (Optional)"
                : "Developer Token"
            }
            hint={
              app.hasDeveloperToken
                ? "Leave it empty to keep the saved one."
                : "From the API Center of your Google Ads manager account."
            }
            keepHint
          >
            <input
              type="password"
              autoComplete="new-password"
              required={!app.hasDeveloperToken}
              maxLength={200}
              value={developer}
              onChange={(e) => setDeveloper(e.target.value)}
            />
          </Field>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          {app.configured && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={async () => {
                if (
                  await confirmAction({
                    title: `Remove the ${app.label} App?`,
                    body: "Its ID and secret are deleted. Nobody can sign in to this network until an app is added again.",
                    confirmLabel: "Remove App",
                    danger: true,
                  })
                )
                  await send(() =>
                    api(`/advertising/networks/${app.network}`, "DELETE"),
                  );
              }}
            >
              Remove App
            </button>
          )}
          <button type="submit" className="primary" disabled={busy}>
            Save App
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ChooseAccounts({ id, onClose }: { id: string; onClose: () => void }) {
  const read = useList<ConnectionList>("/advertising/connections", {
    maxAge,
    isEmpty: () => false,
  });
  const c = read.data?.connections.find((x) => x.id === id);
  const [picked, setPicked] = useState<string[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const all = c?.accounts ?? [];
  const use = picked ?? all.filter((a) => a.used).map((a) => a.id);
  return (
    <Modal title="Choose Accounts" onClose={onClose} medium>
      <form
        onSubmit={async (e: FormEvent) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            await api(`/advertising/connections/${id}/accounts`, "PUT", {
              use,
            });
            changed();
            onClose();
          } catch (e) {
            setError(message(e));
            setBusy(false);
          }
        }}
      >
        <ListState read={read} loading="Loading ad accounts…" empty={null}>
          {!c ? (
            <p>This sign-in no longer exists.</p>
          ) : all.length === 0 ? (
            <Empty title="No Ad Accounts Found">
              {c.message ||
                `This ${networkNames[c.network]} sign-in may not see any ad account. Ask for access there, then choose List Accounts Again.`}
            </Empty>
          ) : (
            <fieldset>
              <legend>
                {networkNames[c.network]}
                {c.person && `, signed in as ${c.person}`}
              </legend>
              <p className="muted small">
                WeManageIt reads only the accounts you choose. An account you
                stop using keeps its past numbers.
              </p>
              <ul className="ad-choices">
                {all.map((a) => {
                  const on = use.includes(a.id),
                    cannot = !on && (!a.listed || !a.currency);
                  return (
                    <li key={a.id}>
                      <label className="check">
                        <input
                          type="checkbox"
                          checked={on}
                          disabled={cannot}
                          onChange={(e) =>
                            setPicked(
                              e.target.checked
                                ? [...use, a.id]
                                : use.filter((x) => x !== a.id),
                            )
                          }
                        />
                        <span>
                          {a.name}
                          <small>
                            {[a.externalId, a.currency].join(", ")}
                            {a.status !== "active" && `. ${a.statusNote}`}
                            {cannot &&
                              (a.listed
                                ? ". The network does not say its currency."
                                : ". No longer shared with this sign-in.")}
                          </small>
                        </span>
                      </label>
                    </li>
                  );
                })}
              </ul>
            </fieldset>
          )}
        </ListState>
        <ErrorBox error={error} />
        {all.length > 0 && (
          <div className="form-actions">
            <button type="submit" className="primary" disabled={busy}>
              Use These Accounts
            </button>
          </div>
        )}
      </form>
    </Modal>
  );
}

function WhoUses({
  account: a,
  onClose,
}: {
  account: Account;
  onClose: () => void;
}) {
  const read = useList<Access>(`/advertising/accounts/${a.id}/access`, {
    maxAge: 0,
    isEmpty: () => false,
  });
  const [edited, setEdited] = useState<Grant[] | null>(null),
    [term, setTerm] = useState(""),
    [asked, setAsked] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const wait = useRef(0);
  useEffect(() => () => window.clearTimeout(wait.current), []);
  const people = useList<Person[]>(
    `/advertising/accounts/${a.id}/people?q=${encodeURIComponent(asked)}`,
    { maxAge, keep: "advertising-people" },
  );
  const grants = edited ?? read.data?.grants ?? [];
  const found = people.data ?? [];
  return (
    <Modal title={`Who May Use ${a.name}`} onClose={onClose} medium>
      <form
        onSubmit={async (e: FormEvent) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            await api(`/advertising/accounts/${a.id}/access`, "PUT", {
              grants,
            });
            changed();
            onClose();
          } catch (e) {
            setError(message(e));
            setBusy(false);
          }
        }}
      >
        <p>
          Administrators, and people whose role sees all advertising, are not
          listed: they see every account.
        </p>
        <ListState read={read} loading="Loading access…" empty={null}>
          <Field label="Add a Person or Group">
            <Combobox
              text={term}
              onText={(t) => {
                setTerm(t);
                window.clearTimeout(wait.current);
                wait.current = window.setTimeout(() => setAsked(t.trim()), 200);
              }}
              options={addable(found, grants)}
              busy={people.loading || term.trim() !== asked}
              pickFirst
              onPick={(value) => {
                const p = pickPerson(found, value);
                if (p) setEdited([...grants, { ...p, level: "viewer" }]);
                setTerm("");
                setAsked("");
              }}
            />
          </Field>
          {grants.length === 0 ? (
            <p className="muted">Nobody else has access.</p>
          ) : (
            <ul className="ad-choices">
              {grants.map((g) => {
                const same = (x: Grant) => x.kind === g.kind && x.id === g.id;
                return (
                  <li key={g.kind + g.id}>
                    <div>
                      {g.name}
                      <small>{g.kind === "group" ? "Group" : "Person"}</small>
                    </div>
                    <select
                      aria-label={"Level for " + g.name}
                      value={g.level}
                      onChange={(e) =>
                        setEdited(
                          grants.map((x) =>
                            same(x)
                              ? { ...x, level: e.target.value as Level }
                              : x,
                          ),
                        )
                      }
                    >
                      {levels.map((l) => (
                        <option key={l.id} value={l.id}>
                          {l.name}
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      aria-label={"Remove " + g.name}
                      onClick={() => setEdited(grants.filter((x) => !same(x)))}
                    >
                      Remove
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </ListState>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || edited === null}
          >
            Save Access
          </button>
        </div>
      </form>
    </Modal>
  );
}
