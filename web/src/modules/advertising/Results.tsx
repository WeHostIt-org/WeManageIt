// Where results come from: goals of Web Analytics and webhooks, what is
// sent back to the networks, and which client sees an account. Part of
// Connections (docs/ADVERTISING.md).
import { useState } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  Panel,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";
import { NetworkName } from "./SpendChart";
import { count, many, money, networkNames, type Account } from "./model";
import {
  Amount,
  EditDialog,
  Pick,
  Said,
  Text,
  Tick,
  blank,
  maxAge,
  removeKept,
  saveKept,
  useMe,
  useWork,
} from "./parts";
import type {
  Choice,
  Client,
  HookAddress,
  Result,
  SiteGoals,
  Source,
  SourceRow,
  Sources,
  Target,
} from "./types";

const counts = [
  ["lead", "Leads"],
  ["purchase", "Purchases"],
  ["customer", "New Customers"],
] as const;
const states: Record<Result["state"], [Tone, string]> = {
  kept: ["neutral", "Counted Here"],
  waiting: ["warn", "Waiting to Be Sent"],
  sent: ["good", "Sent"],
  refused: ["bad", "Refused"],
};

const sourceOf = (s: SourceRow): Source => ({
  id: s.id,
  revision: s.revision,
  createdBy: s.createdBy,
  updatedBy: s.updatedBy,
  updatedAt: s.updatedAt,
  name: s.name,
  from: s.from as Source["from"],
  site: s.site,
  goal: s.goal,
  counts: s.counts as Source["counts"],
  value: s.value,
  currency: s.currency,
  targets: s.targets,
  consent: s.consent,
});

/** Results is the panel of sources, with what came in. */
export function Results() {
  const read = useList<Sources>("/advertising/sources", {
    maxAge,
    isEmpty: (d) => d.sources.length === 0,
  });
  const me = useMe(),
    work = useWork();
  const [editing, setEditing] = useState<Source | null>(null),
    [address, setAddress] = useState<{ name: string; to: string } | null>(null),
    [log, setLog] = useState<SourceRow | null>(null);
  const d = read.data;
  const newAddress = async (s: SourceRow) => {
    if (
      s.address &&
      !(await confirmAction({
        title: "Make a New Address?",
        body: "The old one stops working at once.",
        confirmLabel: "Make New Address",
        danger: true,
      }))
    )
      return;
    await work.run(async () =>
      setAddress({
        name: s.name,
        to: (
          await api<HookAddress>(`/advertising/sources/${s.id}/address`, "POST")
        ).address,
      }),
    );
  };
  return (
    <Panel
      title="Where Results Come From"
      detail="Beside what the networks count themselves"
      flush
      action={
        me.manage && (
          <button
            type="button"
            onClick={() =>
              setEditing({
                ...blank,
                name: "",
                from: d?.sites.length ? "site" : "webhook",
                site: "",
                goal: "",
                counts: "lead",
                value: 0,
                currency: me.accounts[0]?.currency ?? "",
                targets: [],
                consent: false,
              })
            }
          >
            <Plus size={16} aria-hidden="true" />
            Add a Source
          </button>
        )
      }
    >
      <Said {...work} />
      <ListState
        read={read}
        loading="Loading sources…"
        empty={
          <Empty title="Only the Networks Count So Far">
            Count goals of your own sites, or let your sales system say which
            leads became customers. Each result goes to the ad that led to it.
          </Empty>
        }
      >
        <TableWrap label="Where results come from" className="ad-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Source</th>
                <th scope="col" className="num">
                  Leads
                </th>
                <th scope="col" className="num">
                  Purchases
                </th>
                <th scope="col" className="num">
                  Customers
                </th>
                <th scope="col">Sent Back</th>
                <th scope="col">Last</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(d?.sources ?? []).map((s) => {
                const all = s.leads + s.purchases + s.customers,
                  site = d!.sites.find((x) => x.id === s.site);
                return (
                  <tr key={s.id}>
                    <th scope="row">
                      {s.name}
                      <small>
                        {s.from === "webhook"
                          ? s.address
                            ? "Webhook"
                            : "Webhook, without an address yet"
                          : `Web Analytics, ${site ? site.name + ", " : ""}goal ${s.goal}`}
                      </small>
                      {site && !site.clicks && (
                        <small>
                          <Status tone="warn">
                            The site does not keep ad clicks, so nothing can be
                            traced
                          </Status>
                        </small>
                      )}
                    </th>
                    <td className="num">{count(s.leads)}</td>
                    <td className="num">{count(s.purchases)}</td>
                    <td className="num">{count(s.customers)}</td>
                    <td>
                      {s.targets.length === 0 ? "No" : `${count(s.sent)} sent`}
                      {s.refused > 0 && (
                        <small>{count(s.refused)} refused</small>
                      )}
                      {all > 0 && (
                        <small>
                          {count(s.traced)} of {count(all)} came from an ad
                        </small>
                      )}
                    </td>
                    <td>{s.lastAt ? <Ago at={s.lastAt} /> : "Never"}</td>
                    <td>
                      <RowMenu
                        label={s.name}
                        actions={[
                          { label: "See Results", onSelect: () => setLog(s) },
                          ...(d!.manage
                            ? [
                                {
                                  label: "Edit",
                                  onSelect: () => setEditing(sourceOf(s)),
                                },
                                ...(s.from === "webhook"
                                  ? [
                                      {
                                        label: s.address
                                          ? "New Address"
                                          : "Make Its Address",
                                        onSelect: () => void newAddress(s),
                                      },
                                    ]
                                  : []),
                              ]
                            : []),
                        ]}
                      />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      {editing && (
        <SourceDialog
          source={editing}
          sites={d?.sites ?? []}
          accounts={me.accounts}
          onClose={() => setEditing(null)}
        />
      )}
      {address && (
        <Modal
          title={"Address of " + address.name}
          onClose={() => setAddress(null)}
          closeOnBackdrop={false}
          medium
        >
          <p>
            Copy it now. It is shown only once, and whoever has it can add
            results.
          </p>
          <p>
            <code className="mono ad-address">{address.to}</code>
          </p>
          <p>Send a POST with JSON, one result or a list of up to 500:</p>
          <pre className="mono ad-code">
            {`{
  "id": "order-1042",
  "kind": "customer",
  "value": 49.00,
  "currency": "USD",
  "gclid": "from the link the person came by"
}`}
          </pre>
        </Modal>
      )}
      {log && <Log source={log} onClose={() => setLog(null)} />}
    </Panel>
  );
}

function SourceDialog({
  source,
  sites,
  accounts,
  onClose,
}: {
  source: Source;
  sites: SiteGoals[];
  accounts: Account[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={source.id ? "Edit " + source.name : "Add a Source"}
      medium
      start={source}
      save={(v) => saveKept("sources", v)}
      remove={
        source.id
          ? {
              label: "Delete Source",
              body: "Results it brought stay in reports. Its address stops working.",
              run: () => removeKept("sources", source.id),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => {
        const site = sites.find((s) => s.id === v.site);
        return (
          <>
            <div className="form-grid">
              <Text
                label="Name"
                required
                max={120}
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Pick
                label="Comes From"
                value={v.from}
                options={[
                  ["site", "A Goal in Web Analytics"],
                  ["webhook", "Another System, by Webhook"],
                ]}
                onChange={(from) => set({ from })}
              />
              {v.from === "site" && (
                <>
                  <Pick
                    label="Site"
                    required
                    value={v.site}
                    options={[
                      ...(v.site ? [] : [["", "Choose a site"] as const]),
                      ...sites.map((s) => [s.id, s.name] as const),
                    ]}
                    onChange={(id) => set({ site: id, goal: "" })}
                  />
                  <Pick
                    label="Goal"
                    required
                    value={v.goal}
                    options={[
                      ...(v.goal ? [] : [["", "Choose a goal"] as const]),
                      ...(site?.goals ?? []).map((g) => [g, g] as const),
                    ]}
                    onChange={(goal) => set({ goal })}
                  />
                </>
              )}
              <Pick
                label="Counts As"
                value={v.counts}
                options={counts}
                onChange={(c) => set({ counts: c })}
              />
              <Amount
                label="Worth, When Nothing Says So"
                currency=""
                value={v.value}
                onChange={(value) => set({ value })}
              />
              <Text
                label="Currency"
                max={3}
                value={v.currency}
                onChange={(currency) =>
                  set({ currency: currency.toUpperCase() })
                }
              />
            </div>
            {site && !site.clicks && (
              <p className="notice">
                {site.name} does not keep ad clicks. Turn on Keep Ad Clicks in
                its settings in Web Analytics first, or no result can be traced.
              </p>
            )}
            <fieldset>
              <legend>Send Results Back</legend>
              <p className="muted small">
                Only the network's own click ID leaves, never a name, address or
                phone number.
              </p>
              {accounts.map((a) => (
                <SendTo
                  key={a.id}
                  account={a}
                  value={v.targets.find((t) => t.accountId === a.id)}
                  onChange={(t) =>
                    set({
                      targets: [
                        ...v.targets.filter((x) => x.accountId !== a.id),
                        ...(t ? [t] : []),
                      ],
                    })
                  }
                />
              ))}
              {v.targets.length > 0 && (
                <Tick
                  label="These people agreed to the use of their data for ads"
                  detail="Google asks this about people in Europe. Without it, their results stay here."
                  checked={v.consent}
                  onChange={(consent) => set({ consent })}
                />
              )}
            </fieldset>
          </>
        );
      }}
    </EditDialog>
  );
}

function SendTo({
  account: a,
  value,
  onChange,
}: {
  account: Account;
  value?: Target;
  onChange: (t?: Target) => void;
}) {
  const [on, setOn] = useState(!!value);
  const read = useList<Choice[]>(
    on ? `/advertising/accounts/${a.id}/choices/pixels` : null,
    { maxAge: 300_000, isEmpty: () => false },
  );
  const list = read.data ?? [],
    what = a.network === "google" ? "Conversion Action" : "Pixel";
  return (
    <div>
      <Tick
        label={`${a.name}, ${networkNames[a.network]}`}
        checked={on}
        onChange={(x) => {
          setOn(x);
          if (!x) onChange();
        }}
      />
      {on && (
        <div className="form-grid">
          <Pick
            label={what}
            required
            value={value?.id ?? ""}
            options={[
              ...(value ? [] : [["", "Choose one"] as const]),
              ...(value && !list.some((c) => c.id === value.id)
                ? [[value.id, value.name || value.id] as const]
                : []),
              ...list.map((c) => [c.id, c.name] as const),
            ]}
            onChange={(id) =>
              onChange({
                accountId: a.id,
                id,
                name: list.find((c) => c.id === id)?.name ?? "",
                event: value?.event ?? "",
              })
            }
            hint={read.error ? message(read.error) : undefined}
          />
          {a.network !== "google" && value && (
            <Text
              label="Event"
              max={40}
              value={value.event}
              placeholder="The usual one"
              onChange={(event) => onChange({ ...value, event })}
            />
          )}
        </div>
      )}
    </div>
  );
}

function Log({ source, onClose }: { source: SourceRow; onClose: () => void }) {
  const [state, setState] = useState("");
  const work = useWork();
  const read = useList<Result[]>(
    `/advertising/results?limit=100&source=${source.id}` +
      (state && "&state=" + state),
    { maxAge, keep: "advertising-results" },
  );
  return (
    <Modal title={"Results of " + source.name} onClose={onClose} wide>
      <Said {...work} />
      <Tabs
        label="State"
        tabs={[
          { id: "", label: "All" },
          ...Object.entries(states).map(([id, [, label]]) => ({ id, label })),
        ]}
        active={state}
        onChange={setState}
      >
        <ListState
          read={read}
          loading="Loading results…"
          empty={<Empty title="No Results">Nothing came in so far.</Empty>}
        >
          <TableWrap label="Results" className="ad-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Result</th>
                  <th scope="col">From the Ad</th>
                  <th scope="col" className="num">
                    Worth
                  </th>
                  <th scope="col">State</th>
                  <th scope="col">When</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {(read.data ?? []).map((r) => (
                  <tr key={r.id}>
                    <th scope="row">
                      {{
                        lead: "Lead",
                        purchase: "Purchase",
                        customer: "New customer",
                      }[r.kind] ?? r.kind}
                    </th>
                    <td>
                      {r.adName || r.ad || "Not known"}
                      {r.network && (
                        <small>
                          <NetworkName network={r.network} />
                        </small>
                      )}
                    </td>
                    <td className="num">
                      {r.value === null || !r.currency
                        ? "–"
                        : money(r.value, r.currency)}
                    </td>
                    <td>
                      <Status tone={states[r.state][0]}>
                        {states[r.state][1]}
                      </Status>
                      {r.message && <small>{r.message}</small>}
                    </td>
                    <td>
                      <Ago at={r.at} />
                    </td>
                    <td>
                      {r.state === "refused" && (
                        <button
                          type="button"
                          onClick={() =>
                            void work.run(
                              () =>
                                api(
                                  `/advertising/results/${r.id}/send`,
                                  "POST",
                                ),
                              "It is sent again shortly.",
                            )
                          }
                        >
                          Send Again
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          <p className="muted small">
            {many(read.data?.length ?? 0, "result")}, newest first.
          </p>
        </ListState>
      </Tabs>
    </Modal>
  );
}

/** ClientOf chooses the tenant that sees an account's numbers. */
export function ClientOf({
  account: a,
  onClose,
}: {
  account: Account;
  onClose: () => void;
}) {
  const read = useList<Client[]>("/advertising/clients", {
    maxAge,
    isEmpty: () => false,
  });
  return (
    <ClientDialog
      key={String(!!read.data)}
      account={a}
      clients={read.data ?? []}
      onClose={onClose}
    />
  );
}

function ClientDialog({
  account: a,
  clients,
  onClose,
}: {
  account: Account;
  clients: Client[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={`Show ${a.name} to a Client`}
      start={{ tenantId: a.clientId ?? 0 }}
      save={(v) => api(`/advertising/accounts/${a.id}/client`, "PUT", v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            The client sees spend, results, campaigns and ads of this account in
            their own view. They change nothing, and see no other account,
            limit, draft or name of yours.
          </p>
          {clients.length === 0 ? (
            <Field label="Client">
              <span className="muted">
                There are no tenants yet. Add one under Tenants.
              </span>
            </Field>
          ) : (
            <Pick
              label="Client"
              value={String(v.tenantId)}
              options={[
                ["0", "Nobody"],
                ...clients.map((c) => [String(c.id), c.name] as const),
              ]}
              onChange={(id) => set({ tenantId: Number(id) })}
            />
          )}
        </>
      )}
    </EditDialog>
  );
}
