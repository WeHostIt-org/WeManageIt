import { useEffect, useState, type FormEvent } from "react";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Status } from "../../components/workspace";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import {
  emptyDefinition,
  widgetTitles,
  type Definition,
  type LinkCheck,
  type StartPage,
  type WallLink,
  type Widget,
  type WidgetKind,
} from "./types";

const readKinds: WidgetKind[] = [
  "services",
  "alerts",
  "gauges",
  "changes",
  "calendar",
  "backups",
  "news",
];

/** widgetsOf is the chosen widgets, the announcement first. */
export function widgetsOf(
  before: Widget[],
  kinds: WidgetKind[],
  announcement: string,
): Widget[] {
  const old = (kind: WidgetKind) => before.find((w) => w.kind === kind);
  return [
    ...(announcement.trim()
      ? [
          {
            kind: "announcement" as const,
            title: old("announcement")?.title ?? "",
            text: announcement.trim(),
          },
        ]
      : []),
    ...readKinds
      .filter((k) => kinds.includes(k))
      .map((k) => old(k) ?? { kind: k, title: "", text: "" }),
  ];
}

/** PageDialog adds a page or changes its settings: name, who sees it, its
 * density and widgets. */
export function PageDialog({
  page,
  admin,
  ownPages,
  onClose,
  onSaved,
}: {
  page?: StartPage;
  admin: boolean;
  ownPages: boolean;
  onClose: () => void;
  onSaved: (p: StartPage) => void;
}) {
  const d = page?.definition ?? emptyDefinition();
  const [name, setName] = useState(page?.name ?? ""),
    [shared, setShared] = useState(page?.shared ?? (admin && !ownPages)),
    [everyone, setEveryone] = useState(page?.everyone ?? true),
    [users, setUsers] = useState(page?.users ?? []),
    [groups, setGroups] = useState(page?.groups ?? []),
    [density, setDensity] = useState(d.density),
    [auto, setAuto] = useState(page ? d.auto : true),
    [kinds, setKinds] = useState<WidgetKind[]>(d.widgets.map((w) => w.kind)),
    [text, setText] = useState(
      d.widgets.find((w) => w.kind === "announcement")?.text ?? "",
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const people = useList<{ id: string; username: string }[]>(
      admin && shared && !everyone ? "/authentication/users" : null,
    ),
    teams = useList<{ id: string; name: string }[]>(
      admin && shared && !everyone ? "/iam/groups" : null,
    );
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const definition: Definition = {
      ...d,
      density,
      auto,
      widgets: widgetsOf(d.widgets, kinds, text),
    };
    try {
      onSaved(
        await api<StartPage>(
          page ? "/start/pages/" + page.id : "/start/pages",
          page ? "PUT" : "POST",
          {
            name,
            shared,
            everyone: shared && everyone,
            users: shared && !everyone ? users : [],
            groups: shared && !everyone ? groups : [],
            position: page?.position ?? 0,
            version: page?.version ?? 0,
            definition,
          },
        ),
      );
    } catch (x) {
      setError(message(x));
      setBusy(false);
    }
  }
  const pick = (
    list: string[],
    set: (x: string[]) => void,
    id: string,
    on: boolean,
  ) => set(on ? [...list, id] : list.filter((x) => x !== id));
  return (
    <Modal title={page ? "Page Settings" : "New Start Page"} onClose={onClose}>
      <form className="fleet-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            maxLength={60}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {!page && admin && ownPages && (
          <Field label="Who It Is For">
            <select
              value={shared ? "shared" : "own"}
              onChange={(e) => setShared(e.target.value === "shared")}
            >
              <option value="own">Only me</option>
              <option value="shared">People I choose</option>
            </select>
          </Field>
        )}
        {shared && (
          <Field label="Applies To">
            <select
              value={everyone ? "everyone" : "some"}
              onChange={(e) => setEveryone(e.target.value === "everyone")}
            >
              <option value="everyone">Everyone</option>
              <option value="some">Chosen groups and people</option>
            </select>
          </Field>
        )}
        {shared && !everyone && (
          <fieldset className="fleet-rules start-people">
            <legend>Groups and People</legend>
            {(teams.data ?? []).map((g) => (
              <label className="check" key={g.id}>
                <input
                  type="checkbox"
                  checked={groups.includes(g.id)}
                  onChange={(e) =>
                    pick(groups, setGroups, g.id, e.target.checked)
                  }
                />
                {g.name} (group)
              </label>
            ))}
            {(people.data ?? []).map((u) => (
              <label className="check" key={u.id}>
                <input
                  type="checkbox"
                  checked={users.includes(u.id)}
                  onChange={(e) =>
                    pick(users, setUsers, u.id, e.target.checked)
                  }
                />
                {u.username}
              </label>
            ))}
            {(!!people.error || !!teams.error) && (
              <ErrorBox error={message(people.error || teams.error)} />
            )}
          </fieldset>
        )}
        <Field label="Density">
          <select
            value={density}
            onChange={(e) =>
              setDensity(e.target.value as Definition["density"])
            }
          >
            <option value="comfortable">Comfortable</option>
            <option value="compact">Compact</option>
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={auto}
            onChange={(e) => setAuto(e.target.checked)}
          />
          Add installed apps by themselves
        </label>
        <fieldset className="fleet-rules">
          <legend>Widgets</legend>
          <HelpTip doc="startpage">
            Each person sees only what they may see elsewhere in WeManageIt.
          </HelpTip>
          {readKinds.map((k) => (
            <label className="check" key={k}>
              <input
                type="checkbox"
                checked={kinds.includes(k)}
                onChange={(e) =>
                  setKinds(
                    e.target.checked
                      ? [...kinds, k]
                      : kinds.filter((x) => x !== k),
                  )
                }
              />
              {widgetTitles[k]}
            </label>
          ))}
          <Field label="Announcement">
            <textarea
              rows={3}
              maxLength={1000}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          </Field>
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : page ? "Save" : "Create Page"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ImportDialog adds a page from an exported file. */
export function ImportDialog({
  admin,
  ownPages,
  onClose,
  onSaved,
}: {
  admin: boolean;
  ownPages: boolean;
  onClose: () => void;
  onSaved: (p: StartPage) => void;
}) {
  const [text, setText] = useState(""),
    [shared, setShared] = useState(admin && !ownPages),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onSaved(await api<StartPage>("/start/import", "POST", { text, shared }));
    } catch (x) {
      setError(message(x));
      setBusy(false);
    }
  }
  return (
    <Modal title="Import Start Page" onClose={onClose}>
      <form className="fleet-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="File">
          <input
            type="file"
            accept=".yaml,.yml"
            onChange={(e) =>
              void e.target.files?.[0]
                ?.text()
                .then(setText, () => setError("That file could not be read."))
            }
          />
        </Field>
        <Field label="Page">
          <textarea
            required
            rows={10}
            className="mono"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
        {admin && ownPages && (
          <label className="check">
            <input
              type="checkbox"
              checked={shared}
              onChange={(e) => setShared(e.target.checked)}
            />
            Make it a shared page
          </label>
        )}
        {shared && (
          <p>Only administrators see it until you choose who it applies to.</p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Importing…" : "Import"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** WallDialog makes and removes the links that show a page on a screen
 * nobody signs in on. */
export function WallDialog({
  page,
  onClose,
}: {
  page: StartPage;
  onClose: () => void;
}) {
  const path = `/start/pages/${page.id}/links`;
  const read = useList<WallLink[]>(path);
  const [name, setName] = useState(""),
    [days, setDays] = useState("30"),
    [addresses, setAddresses] = useState(false),
    [made, setMade] = useState<WallLink | null>(null),
    [copied, setCopied] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const l = await api<WallLink>(path, "POST", {
        name,
        days: Number(days),
        addresses,
      });
      setMade(l);
      setCopied(false);
      setName("");
      await read.retry();
    } catch (x) {
      setError(message(x));
    } finally {
      setBusy(false);
    }
  }
  async function remove(l: WallLink) {
    setError("");
    try {
      await api("/start/links/" + l.id, "DELETE");
      if (made?.id === l.id) setMade(null);
      await read.retry();
    } catch (x) {
      setError(message(x));
    }
  }
  return (
    <Modal closeOnBackdrop={false} title="Wall Links" onClose={onClose} medium>
      <ErrorBox error={error} />
      <p>
        Anyone with a wall link sees this page without signing in, with the
        states and widgets you may see. It cannot change anything.
      </p>
      {made?.url && (
        <div className="notice" role="status">
          <p>Copy the link for {made.name} now. It is not shown again.</p>
          <p className="mono start-link">{made.url}</p>
          <button
            type="button"
            onClick={() =>
              void Promise.resolve()
                .then(() => navigator.clipboard.writeText(made.url ?? ""))
                .then(() => setCopied(true))
                .catch(() => setError("Select the link and copy it."))
            }
          >
            {copied ? "Copied" : "Copy Link"}
          </button>
        </div>
      )}
      <ListState
        read={read}
        loading="Loading links…"
        empty={<Empty title="No Wall Links">Make one for a screen.</Empty>}
      >
        <TableWrap label="Wall links">
          <table>
            <thead>
              <tr>
                <th scope="col">Screen</th>
                <th scope="col">Expires</th>
                <th scope="col">Last Used</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(read.data ?? []).map((l) => (
                <tr key={l.id}>
                  <th scope="row">
                    {l.name}
                    <span className="row-detail">
                      By {l.createdBy}
                      {l.addresses && ", tiles can be opened"}
                    </span>
                  </th>
                  <td>{formatDateTime(l.expiresAt)}</td>
                  <td>{l.seenAt ? formatDateTime(l.seenAt) : "Never"}</td>
                  <td>
                    <RowMenu
                      label={l.name}
                      actions={[
                        {
                          label: "Remove Link",
                          danger: true,
                          onSelect: () => remove(l),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      <form className="fleet-form start-make" onSubmit={create}>
        <div className="form-grid">
          <Field label="Screen">
            <input
              required
              maxLength={60}
              placeholder="Office wall"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Days">
            <input
              type="number"
              required
              min={1}
              max={90}
              value={days}
              onChange={(e) => setDays(e.target.value)}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={addresses}
            onChange={(e) => setAddresses(e.target.checked)}
          />
          Include the tiles&apos; addresses, so they can be opened
        </label>
        <div className="form-actions">
          <button className="primary" disabled={busy}>
            {busy ? "Making…" : "Make Link"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** CheckDialog tries every address of the page from Core. */
export function CheckDialog({
  page,
  onClose,
}: {
  page: StartPage;
  onClose: () => void;
}) {
  const [list, setList] = useState<LinkCheck[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    api<LinkCheck[]>(`/start/pages/${page.id}/check`, "POST").then(
      (l) => live && setList(l),
      (x: unknown) => live && setError(message(x)),
    );
    return () => {
      live = false;
    };
  }, [page.id]);
  const words = {
    ok: ["good", "Answers"],
    failed: ["bad", "Broken"],
    skipped: ["neutral", "Not Checked"],
  } as const;
  const broken = list?.filter((l) => l.state === "failed").length ?? 0;
  return (
    <Modal title="Check Links" onClose={onClose} medium>
      <ErrorBox error={error} />
      {!list && !error && <p role="status">Core is opening each address…</p>}
      {list && (
        <>
          <p role="status">
            {broken === 0
              ? "Every address that was checked answers."
              : broken === 1
                ? "1 address does not answer."
                : `${broken} addresses do not answer.`}
          </p>
          <TableWrap label="Links">
            <table>
              <thead>
                <tr>
                  <th scope="col">Tile</th>
                  <th scope="col">State</th>
                  <th scope="col">Detail</th>
                </tr>
              </thead>
              <tbody>
                {[...list]
                  .sort(
                    (a, b) =>
                      Number(b.state === "failed") -
                      Number(a.state === "failed"),
                  )
                  .map((l) => (
                    <tr key={l.tileId}>
                      <th scope="row">
                        {l.title}
                        <span className="row-detail">{l.url}</span>
                      </th>
                      <td>
                        <Status tone={words[l.state][0]}>
                          {words[l.state][1]}
                        </Status>
                      </td>
                      <td>{l.detail}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </TableWrap>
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

/** SettingsDialog is what applies to the whole instance. */
export function SettingsDialog({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: () => void;
}) {
  type Settings = { landing: string; ownPages: boolean };
  const [s, setS] = useState<Settings | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Settings>("/start/settings").then(setS, (x: unknown) =>
      setError(message(x)),
    );
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/start/settings", "PUT", s);
      onSaved();
    } catch (x) {
      setError(message(x));
      setBusy(false);
    }
  }
  return (
    <Modal title="Start Page Settings" onClose={onClose}>
      <form className="fleet-form" onSubmit={save}>
        <ErrorBox error={error} />
        {s && (
          <>
            <Field
              label="After Signing In, Open"
              hint="People who chose a page themselves keep their choice."
              helpDoc="startpage"
            >
              <select
                value={s.landing}
                onChange={(e) => setS({ ...s, landing: e.target.value })}
              >
                <option value="overview">Overview</option>
                <option value="start">Start page</option>
              </select>
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={s.ownPages}
                onChange={(e) => setS({ ...s, ownPages: e.target.checked })}
              />
              Let people make pages of their own
            </label>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !s}>
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
