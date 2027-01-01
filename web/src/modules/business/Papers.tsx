// Business's Policies and News (#Business%20policies%20and%20news): what
// everyone should read, and who has (docs/BUSINESS.md).
import { useState } from "react";
import { Plus } from "lucide-react";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Combobox } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import { Panel, Status, Tabs } from "../../components/workspace";
import { confirmAction } from "../../components/ConfirmDialog";
import { NewsList, PolicyDialog } from "./Policies";
import { day, type Person } from "./model";
import { EditDialog, Text, maxAge, useAddress, useMe } from "./parts";
import { forText, type Letter, type News, type Policy } from "./staff";
import {
  Check,
  ForFields,
  sendTo,
  useAct,
  usePeople,
  type Act,
} from "./staffparts";
import "./business.css";

export default function BusinessPapers() {
  const me = useMe(),
    at = useAddress("policies and news"),
    act = useAct(),
    manage = me.data?.people === "manage",
    hr = !!me.data?.hr,
    people = usePeople(manage),
    tabs = [
      { id: "policies", label: "Policies" },
      { id: "news", label: "News" },
      ...(hr ? [{ id: "letters", label: "Letter Templates" }] : []),
    ],
    tab = tabs.find((t) => t.id === at.get("tab"))?.id ?? "policies",
    [adding, setAdding] = useState(false);
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Policies and News"
        description="What everyone should read, and who has."
        action={
          (tab === "letters" ? hr : manage) && (
            <button
              type="button"
              className="primary"
              onClick={() => setAdding(true)}
            >
              <Plus size={16} aria-hidden="true" />
              {tab === "policies"
                ? "Add Policy"
                : tab === "news"
                  ? "Write News"
                  : "Add Template"}
            </button>
          )
        }
      />
      {act.says}
      {me.data && !me.data.self && !manage && !hr ? (
        <Empty title="Your Account Is Not in the Directory">
          Ask someone who manages people to add it. Then what is for you is
          here.
        </Empty>
      ) : (
        <Tabs
          label="Policies and News"
          tabs={tabs}
          active={tab}
          onChange={(t) => {
            setAdding(false);
            at.set({ tab: t === "policies" ? "" : t });
          }}
        >
          {me.data &&
            (tab === "policies" ? (
              <PolicyTab
                manage={manage}
                people={people.data?.people}
                act={act}
                adding={adding}
                onAdded={() => setAdding(false)}
              />
            ) : tab === "news" ? (
              <NewsTab
                manage={manage}
                people={people.data?.people}
                adding={adding}
                onAdded={() => setAdding(false)}
              />
            ) : (
              <LetterTab adding={adding} onAdded={() => setAdding(false)} />
            ))}
        </Tabs>
      )}
    </>
  );
}

type TabProps = { adding: boolean; onAdded: () => void };

function PolicyTab({
  manage,
  people,
  act,
  adding,
  onAdded,
}: TabProps & { manage: boolean; people?: Person[]; act: Act }) {
  const read = useList<{ policies: Policy[] }>("/business/policies", {
      maxAge,
      isEmpty: (d) => d.policies.length === 0,
    }),
    [open, setOpen] = useState(""),
    [change, setChange] = useState<{ of: Policy; again: boolean } | null>(null);
  return (
    <>
      <ListState
        read={read}
        loading="Loading policies…"
        empty={
          <Empty title="No Policies Yet">
            {manage
              ? "Add one from a page in Docs, or write its text here."
              : "Nothing is there for you to read."}
          </Empty>
        }
      >
        <TableWrap label="Policies" className="bz-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Policy</th>
                {manage ? (
                  <>
                    <th scope="col">For</th>
                    <th scope="col">Accepted</th>
                    <th scope="col">Still to Read</th>
                  </>
                ) : (
                  <th scope="col">You</th>
                )}
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {read.data?.policies.map((p) => (
                <tr key={p.id}>
                  <th scope="row">
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setOpen(p.id)}
                    >
                      {p.title}
                    </button>
                    <small>
                      Version {p.version}, {formatDate(p.askedAt)}
                      {p.dueOn && `, to read by ${day(p.dueOn)}`}
                    </small>
                  </th>
                  {manage ? (
                    <>
                      <td>{forText(p)}</td>
                      <td>
                        {p.accepted} of {p.for}
                      </td>
                      <td>
                        {p.missing?.length ? (
                          <Missing names={p.missing} />
                        ) : (
                          <Status tone="good">Everyone Has</Status>
                        )}
                      </td>
                    </>
                  ) : (
                    <td>
                      {p.acceptedAt ? (
                        <Status tone="good">
                          {"Accepted " + formatDate(p.acceptedAt)}
                        </Status>
                      ) : (
                        <Status tone="warn">To Read</Status>
                      )}
                    </td>
                  )}
                  <td>
                    <div className="bz-actions bz-line">
                      {manage && !!p.missing?.length && (
                        <button
                          type="button"
                          disabled={act.busy}
                          aria-label={"Remind people of " + p.title}
                          onClick={() =>
                            void act.run(
                              () => sendTo(`policies/${p.id}/remind`),
                              `A reminder of ${p.title} was sent.`,
                            )
                          }
                        >
                          Remind
                        </button>
                      )}
                      {manage && (
                        <RowMenu
                          label={p.title}
                          actions={[
                            {
                              label: "Edit",
                              onSelect: () =>
                                setChange({ of: p, again: false }),
                            },
                            {
                              label: "New Version",
                              onSelect: () => setChange({ of: p, again: true }),
                            },
                            {
                              label: "Archive",
                              danger: true,
                              onSelect: async () => {
                                if (
                                  await confirmAction({
                                    title: "Archive This Policy?",
                                    body: "Nobody is asked to read it any more. Who accepted it stays on record.",
                                    confirmLabel: "Archive",
                                    danger: true,
                                  })
                                )
                                  void act.run(
                                    () =>
                                      sendTo(
                                        "policies/" + p.id,
                                        undefined,
                                        "DELETE",
                                      ),
                                    `${p.title} was archived.`,
                                  );
                              },
                            },
                          ]}
                        />
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      {manage && (
        <p className="muted small">
          Each version keeps the text people accepted. A new version asks
          everyone again.
        </p>
      )}
      {open && (
        <PolicyDialog
          id={open}
          accept={!manage}
          onDone={act.say}
          onClose={() => setOpen("")}
        />
      )}
      {(adding || change) && (
        <PolicyForm
          of={change?.of}
          again={change?.again}
          people={people}
          onClose={() => {
            setChange(null);
            onAdded();
          }}
        />
      )}
    </>
  );
}

function Missing({ names }: { names: string[] }) {
  return (
    <>
      {names.slice(0, 3).join(", ")}
      {names.length > 3 && (
        <details>
          <summary>and {names.length - 3} more</summary>
          {names.slice(3).join(", ")}
        </details>
      )}
    </>
  );
}

type Found = { pageId: string; title: string; spaceName: string };

function PolicyForm({
  of: p,
  again,
  people,
  onClose,
}: {
  of?: Policy;
  /** again makes a new version. */
  again?: boolean;
  people?: Person[];
  onClose: () => void;
}) {
  const [pages, setPages] = useState(!p || !!p.pageId),
    text = !p || again;
  return (
    <EditDialog
      title={
        !p
          ? "Add Policy"
          : again
            ? "New Version of " + p.title
            : "Edit " + p.title
      }
      saveLabel={text ? "Ask to Read" : "Save"}
      start={{
        title: p?.title ?? "",
        pageId: p?.pageId ?? "",
        pageName: p?.pageId ? p.title : "",
        body: "",
        team: p?.team ?? "",
        location: p?.location ?? "",
        dueOn: again ? "" : (p?.dueOn ?? ""),
      }}
      save={({ pageName: _, ...v }) => {
        if (text && pages && !v.pageId)
          throw new Error("Choose the page in Docs.");
        const body = {
          ...v,
          pageId: pages ? v.pageId : "",
          body: pages ? "" : v.body,
          again: !!again,
        };
        return p
          ? sendTo("policies/" + p.id, body, "PUT")
          : sendTo("policies", body);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {text && (
            <>
              <div className="segmented" role="group" aria-label="Its text">
                <button
                  type="button"
                  aria-pressed={pages}
                  onClick={() => setPages(true)}
                >
                  A Page in Docs
                </button>
                <button
                  type="button"
                  aria-pressed={!pages}
                  onClick={() => setPages(false)}
                >
                  Write It Here
                </button>
              </div>
              {pages ? (
                <PagePick
                  value={v.pageName}
                  onPick={(f) =>
                    set({
                      pageId: f.pageId,
                      pageName: f.title,
                      title: p ? v.title : f.title,
                    })
                  }
                />
              ) : (
                <Text
                  label="Text"
                  required
                  rows={12}
                  max={200_000}
                  hint="In Markdown."
                  value={v.body}
                  onChange={(body) => set({ body })}
                />
              )}
              {pages && (
                <p className="muted small">
                  The text is copied as it is now. Changing the page later asks
                  nobody, until you make a new version.
                </p>
              )}
            </>
          )}
          <Text
            label="Title"
            required
            max={160}
            value={v.title}
            onChange={(title) => set({ title })}
          />
          <ForFields value={v} people={people} onChange={set} />
          <Text
            label="To Read By"
            type="date"
            value={v.dueOn}
            onChange={(dueOn) => set({ dueOn })}
          />
        </>
      )}
    </EditDialog>
  );
}

/** PagePick finds a page in Docs. */
function PagePick({
  value,
  onPick,
}: {
  value: string;
  onPick: (f: Found) => void;
}) {
  const [typed, setTyped] = useState(value),
    q = typed.trim(),
    read = useList<Found[]>(
      q.length >= 2 && typed !== value
        ? "/docs/search?q=" + encodeURIComponent(q)
        : null,
      { maxAge },
    );
  return (
    <Field label="Page" required hint="Type a part of its title or text.">
      <Combobox
        text={typed}
        onText={setTyped}
        busy={read.loading}
        options={(read.data ?? []).map((f) => ({
          value: f.pageId,
          label: f.title,
          detail: f.spaceName,
        }))}
        onPick={(id) => {
          const f = read.data?.find((x) => x.pageId === id);
          if (!f) return;
          setTyped(f.title);
          onPick(f);
        }}
        empty={q.length < 2 ? "Type at least 2 letters" : "No Matches"}
      />
    </Field>
  );
}

function NewsTab({
  manage,
  people,
  adding,
  onAdded,
}: TabProps & { manage: boolean; people?: Person[] }) {
  const read = useList<{ news: News[] }>("/business/news", {
      maxAge,
      isEmpty: (d) => d.news.length === 0,
    }),
    [editing, setEditing] = useState<News | null>(null);
  return (
    <>
      <ListState
        read={read}
        loading="Loading news…"
        empty={
          <Empty title="No News">
            {manage
              ? "What you write shows on the page of everyone it is for."
              : "Nothing new."}
          </Empty>
        }
      >
        <Panel title="News">
          <NewsList
            list={read.data?.news ?? []}
            whom={manage}
            action={
              manage
                ? (n) => (
                    <button
                      type="button"
                      aria-label={"Edit " + n.title}
                      onClick={() => setEditing(n)}
                    >
                      Edit
                    </button>
                  )
                : undefined
            }
          />
        </Panel>
      </ListState>
      {(adding || editing) && (
        <EditDialog
          title={editing ? "Edit " + editing.title : "Write News"}
          saveLabel={editing ? "Save" : "Post News"}
          start={{
            title: editing?.title ?? "",
            body: editing?.body ?? "",
            team: editing?.team ?? "",
            location: editing?.location ?? "",
            untilOn: editing?.untilOn ?? "",
            notify: !editing,
          }}
          save={(v) =>
            editing ? sendTo("news/" + editing.id, v, "PUT") : sendTo("news", v)
          }
          remove={
            editing
              ? {
                  label: "Delete News",
                  body: "It leaves everyone's page.",
                  run: () => sendTo("news/" + editing.id, undefined, "DELETE"),
                }
              : undefined
          }
          onClose={() => {
            setEditing(null);
            onAdded();
          }}
        >
          {(v, set) => (
            <>
              <Text
                label="Title"
                required
                max={160}
                value={v.title}
                onChange={(title) => set({ title })}
              />
              <Text
                label="Text"
                rows={6}
                max={10_000}
                value={v.body}
                onChange={(body) => set({ body })}
              />
              <ForFields value={v} people={people} onChange={set} />
              <Text
                label="Shows Until"
                type="date"
                value={v.untilOn}
                onChange={(untilOn) => set({ untilOn })}
              />
              <Check
                label="Notify the people it is for"
                checked={v.notify}
                onChange={(notify) => set({ notify })}
              />
            </>
          )}
        </EditDialog>
      )}
    </>
  );
}

function LetterTab({ adding, onAdded }: TabProps) {
  const read = useList<{ letters: Letter[]; fields: string[] }>(
      "/business/letters",
      { maxAge, isEmpty: (d) => d.letters.length === 0 },
    ),
    [editing, setEditing] = useState<Letter | null>(null);
  return (
    <>
      <ListState
        read={read}
        loading="Loading templates…"
        empty={
          <Empty title="No Templates Yet">
            Write a letter once, such as a proof of employment. Names, roles and
            days are filled in for each person.
          </Empty>
        }
      >
        <TableWrap label="Letter templates" className="bz-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Template</th>
                <th scope="col">Fills In</th>
                <th scope="col" className="num">
                  Letters Written
                </th>
              </tr>
            </thead>
            <tbody>
              {read.data?.letters.map((l) => (
                <tr key={l.id}>
                  <th scope="row">
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setEditing(l)}
                    >
                      {l.name}
                    </button>
                  </th>
                  <td>{fieldsIn(l.body).join(", ") || "Nothing"}</td>
                  <td className="num">{l.used}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      <p className="muted small">
        Write a letter for someone on their page in the Directory, under
        Documents.
      </p>
      {(adding || editing) && (
        <EditDialog
          title={editing ? "Edit " + editing.name : "Add Template"}
          saveLabel="Save Template"
          start={{
            name: editing?.name ?? "",
            body:
              editing?.body ??
              "To whom it may concern,\n\n{{name}} has worked for {{company}} as {{role}} since {{first day}}.",
          }}
          save={(v) =>
            editing
              ? sendTo("letters/" + editing.id, v, "PUT")
              : sendTo("letters", v)
          }
          remove={
            editing
              ? {
                  label: "Delete Template",
                  body: "Letters written with it stay.",
                  run: () =>
                    sendTo("letters/" + editing.id, undefined, "DELETE"),
                }
              : undefined
          }
          onClose={() => {
            setEditing(null);
            onAdded();
          }}
        >
          {(v, set) => (
            <>
              <Text
                label="Name"
                required
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Text
                label="Text"
                required
                rows={12}
                max={50_000}
                value={v.body}
                onChange={(body) => set({ body })}
              />
              <p className="muted small">
                These are filled in:{" "}
                {(read.data?.fields ?? []).map((f) => `{{${f}}}`).join(", ")}
              </p>
            </>
          )}
        </EditDialog>
      )}
    </>
  );
}

/** fieldsIn are the fields a template fills in, once each. */
export const fieldsIn = (body: string) => [
  ...new Set(
    [...body.matchAll(/\{\{\s*([a-z ]+?)\s*\}\}/gi)].map((m) =>
      m[1].toLowerCase(),
    ),
  ),
];
