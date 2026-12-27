// The Forms tab (docs/WORK.md, Forms): the forms people open issues with,
// one of them to fill in, and the editor its administrators make them in.
import { useEffect, useState } from "react";
import { ArrowDown, ArrowUp, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { workHash, workRoute, wqlHash } from "../../lib/workroute";
import AnswerForm, { type Answer } from "../../support/AnswerForm";
import { FormInput } from "../../support/RequestForm";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import RowMenu from "../../components/RowMenu";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { offered, priorities, priorityLabels } from "./choices";
import {
  askable,
  asksOf,
  formProblem,
  moved,
  settled,
  type Askable,
  type Contact,
  type WorkForm,
} from "./askforms";
import {
  can,
  issueHash,
  workApi,
  type Field as WorkField,
  type IssueType,
  type Option,
  type Project,
  type RequestField,
} from "./model";
import { useWorkHash } from "./store";
import { TabHead } from "./ui";
import { quoteWQL } from "./wql";
import "./work.css";

const formsPath = (project: string, id = "") =>
  `/work/projects/${encodeURIComponent(project)}/forms` + (id && "/" + id);

export default function Forms({ project }: { project: Project }) {
  const open = workRoute(useWorkHash())?.params.get("form") ?? "";
  const admin = can(project, "forms");
  const [forms, setForms] = useState<WorkForm[] | null>(null);
  const [types, setTypes] = useState<IssueType[]>([]);
  const [editing, setEditing] = useState<Partial<WorkForm> | null>(null);
  const [linking, setLinking] = useState("");
  const [error, setError] = useState("");
  const load = () =>
    api<WorkForm[]>(formsPath(project.key))
      .then((l) => {
        setForms(l);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    workApi
      .types()
      .then(setTypes)
      .catch((e) => setError(message(e)));
  }, [project.key]);
  const typeName = (id: string) => types.find((t) => t.id === id)?.name ?? "";
  const run = async (f: () => Promise<unknown>) => {
    setError("");
    try {
      await f();
      await load();
    } catch (e) {
      setError(message(e));
    }
  };

  const filling = forms?.find((f) => f.id === open);
  if (open && forms)
    return (
      <FillIn
        key={open}
        project={project}
        form={filling}
        onSent={() => void load()}
      />
    );
  const link = forms?.find((f) => f.id === linking);
  return (
    <>
      <TabHead title="Forms">
        {admin && (
          <Button className="primary" onClick={() => setEditing({})}>
            New Form
          </Button>
        )}
      </TabHead>
      <ErrorBox error={error} />
      {!forms ? (
        !error && <LoadingPlaceholder label="Loading forms" />
      ) : forms.length === 0 ? (
        <Empty title="No Forms Yet">
          {admin
            ? "A form asks people for what an issue needs, in your words. Each answer opens an issue in this project."
            : "When this project has a form that you can fill in, it is here."}
        </Empty>
      ) : (
        <ul className="work-forms">
          {forms.map((f) => (
            <li key={f.id}>
              <div>
                <h3>
                  <a href={workHash(project.key, "forms", { form: f.id })}>
                    {f.name}
                  </a>
                  {!f.open && <Badge>Closed</Badge>}
                  {f.public && <Badge tone="info">Public Link On</Badge>}
                </h3>
                {f.description && <p>{f.description}</p>}
                <p className="work-note">
                  Opens: {typeName(f.typeId) || "Issue"} ·{" "}
                  {f.answers ? (
                    <a
                      href={wqlHash(
                        `project = ${project.key} AND form = ${quoteWQL(f.name)} ORDER BY created DESC`,
                      )}
                    >
                      {f.answers === 1 ? "1 answer" : f.answers + " answers"}
                    </a>
                  ) : (
                    "No answers yet"
                  )}
                </p>
              </div>
              <div className="work-actions">
                {f.open && can(project, "create") && (
                  <a
                    className="button"
                    href={workHash(project.key, "forms", { form: f.id })}
                    aria-label={"Fill In " + f.name}
                  >
                    Fill In
                  </a>
                )}
                {admin && (
                  <RowMenu
                    label={f.name}
                    actions={[
                      { label: "Edit", onSelect: () => setEditing(f) },
                      {
                        label: "Public Link",
                        onSelect: () => setLinking(f.id),
                      },
                      {
                        label: f.open ? "Stop Taking Answers" : "Take Answers",
                        onSelect: () =>
                          run(() => saveForm(project, { ...f, open: !f.open })),
                      },
                      {
                        label: "Duplicate",
                        onSelect: () =>
                          setEditing({
                            ...f,
                            id: undefined,
                            name: (f.name + " Copy").slice(0, 80),
                          }),
                      },
                      {
                        label: "Remove",
                        danger: true,
                        onSelect: async () => {
                          const sure = await confirmAction({
                            title: `Remove Form “${f.name}”?`,
                            body: f.public
                              ? "Its public link stops working. The issues it opened stay."
                              : "The issues it opened stay.",
                            confirmLabel: "Remove Form",
                            danger: true,
                          });
                          if (sure)
                            await run(() =>
                              api(formsPath(project.key, f.id), "DELETE"),
                            );
                        },
                      },
                    ]}
                  />
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {editing && (
        <FormEditor
          project={project}
          types={types}
          value={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {link && (
        <PublicLink
          project={project}
          form={link}
          onClose={() => setLinking("")}
          onChange={load}
        />
      )}
    </>
  );
}

const saveForm = (project: Project, f: Partial<WorkForm>) =>
  api<WorkForm>(formsPath(project.key, f.id), f.id ? "PUT" : "POST", {
    name: f.name ?? "",
    description: f.description ?? "",
    typeId: f.typeId ?? "",
    summaryLabel: f.summaryLabel ?? "",
    fields: f.fields ?? [],
    thanks: f.thanks ?? "",
    open: f.open ?? true,
    contact: f.contact ?? "optional",
    version: f.version ?? 0,
  });

/** FillIn is one form, and then the issue it opened. */
function FillIn({
  project,
  form,
  onSent,
}: {
  project: Project;
  form?: WorkForm;
  onSent: () => void;
}) {
  const [sent, setSent] = useState<{ thanks: string; key: string } | null>(
    null,
  );
  const [round, setRound] = useState(0);
  const all = workHash(project.key, "forms");
  if (!form || (!form.open && !sent))
    return (
      <Empty title="This Form Is Not Open" action={<a href={all}>All Forms</a>}>
        It may have closed, or you may not be allowed to create issues in this
        project.
      </Empty>
    );
  return (
    <section className="work-form-page" aria-labelledby="work-form-name">
      <a href={all}>All Forms</a>
      <h2 id="work-form-name">{form.name}</h2>
      {sent ? (
        <div role="status" className="work-form-sent">
          <p>{sent.thanks || "Thank you. Your answers were sent."}</p>
          <p>
            Your issue is <a href={issueHash(sent.key)}>{sent.key}</a>. You can
            attach files there.
          </p>
          <Button
            onClick={() => {
              setSent(null);
              setRound(round + 1);
            }}
          >
            Send Another
          </Button>
        </div>
      ) : (
        <>
          {form.description && (
            <p className="work-form-lead">{form.description}</p>
          )}
          <AnswerForm
            key={round}
            form={form}
            onSend={async (a: Answer) => {
              setSent(
                await api<{ thanks: string; key: string }>(
                  formsPath(project.key, form.id) + "/answers",
                  "POST",
                  a,
                ),
              );
              onSent();
            }}
          />
        </>
      )}
    </section>
  );
}

/** PublicLink turns a form's public link on and off. */
function PublicLink({
  project,
  form,
  onClose,
  onChange,
}: {
  project: Project;
  form: WorkForm;
  onClose: () => void;
  onChange: () => Promise<unknown>;
}) {
  const [error, setError] = useState("");
  const [said, setSaid] = useState("");
  const address = form.publicLink ? location.origin + form.publicLink : "";
  async function set(on: boolean, sure: () => Promise<boolean>) {
    setError("");
    setSaid("");
    if (!(await sure())) return;
    try {
      await api(formsPath(project.key, form.id) + "/link", "PUT", { on });
      await onChange();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={"Public Link: " + form.name} onClose={onClose}>
      <div className="work-form-link">
        {address ? (
          <>
            <p>
              Anyone with this link can fill in the form, without an account.
              They see the form's questions and nothing else of the project.
            </p>
            <div className="work-form-address">
              <Field label="Public Link">
                <input
                  readOnly
                  value={address}
                  onFocus={(e) => e.target.select()}
                />
              </Field>
              <Button
                onClick={() =>
                  navigator.clipboard
                    .writeText(address)
                    .then(() => setSaid("Copied."))
                    .catch(() => setSaid("Select the address and copy it."))
                }
              >
                Copy
              </Button>
            </div>
            <p role="status" className="work-note">
              {said}
            </p>
            {!form.open && (
              <p className="work-note">
                The form does not take answers now, so the link says that it is
                not open.
              </p>
            )}
            <p className="work-note">
              Turned on by {form.publicBy}. It works while they may create
              issues in this project.
            </p>
            <ErrorBox error={error} />
            <div className="work-actions">
              <Button
                onClick={() =>
                  set(true, () =>
                    confirmAction({
                      title: `Make a New Link for “${form.name}”?`,
                      body: "The link people have now stops working.",
                      confirmLabel: "Make New Link",
                      danger: true,
                    }),
                  )
                }
              >
                Make New Link
              </Button>
              <Button
                className="danger"
                onClick={() => set(false, async () => true)}
              >
                Turn Off
              </Button>
            </div>
          </>
        ) : (
          <>
            <p>
              The link is off: only people who may create issues in this project
              can fill in the form.
            </p>
            <p>
              Turn it on, and anyone with the link can fill in the form without
              an account. Each answer opens an issue here, up to 30 a minute.
            </p>
            <ErrorBox error={error} />
            <div className="work-actions">
              <Button
                className="primary"
                onClick={() => set(true, async () => true)}
              >
                Turn On Public Link
              </Button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}

/** FormEditor makes a form, beside how it looks to fill in. */
function FormEditor({
  project,
  types,
  value,
  onClose,
  onSaved,
}: {
  project: Project;
  types: IssueType[];
  value: Partial<WorkForm>;
  onClose: () => void;
  onSaved: () => void;
}) {
  const usable = types.filter(
    (t) => project.issueTypeIds.includes(t.id) && !t.archived && t.level >= 0,
  );
  const [form, setForm] = useState<Partial<WorkForm>>(() => ({
    typeId: usable.find((t) => t.level === 0)?.id ?? usable[0]?.id,
    fields: [
      {
        fieldId: "description",
        label: "",
        help: "",
        required: false,
        hidden: false,
      },
    ],
    ...value,
  }));
  const [fields, setFields] = useState<WorkField[] | null>(null);
  const [parts, setParts] = useState<Option[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    Promise.all([
      workApi.fields(),
      api<{ id: string; name: string; archived: boolean }[]>(
        `/work/projects/${encodeURIComponent(project.key)}/components`,
      ),
    ])
      .then(([f, c]) => {
        setFields(f);
        setParts(c.map((x) => ({ id: x.id, value: x.name })));
      })
      .catch((e) => setError(message(e)));
  }, [project.key]);
  const set = (change: Partial<WorkForm>) => setForm({ ...form, ...change });
  const list = form.fields ?? [];
  const offers = askable(
    project.id,
    form.typeId ?? "",
    fields ?? [],
    offered(priorities).map((p) => ({ id: p, value: priorityLabels[p] })),
    parts,
  );
  const left = offers.filter((o) => !list.some((x) => x.fieldId === o.id));
  const asks = asksOf(list, offers);
  async function save() {
    const problem = formProblem(
      { name: form.name ?? "", typeId: form.typeId ?? "", fields: list },
      offers,
    );
    setError(problem);
    if (problem) return;
    setBusy(true);
    try {
      await saveForm(project, form);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal wide title={form.id ? "Edit Form" : "New Form"} onClose={onClose}>
      {!fields && !error ? (
        <LoadingPlaceholder label="Loading fields" />
      ) : (
        <div className="work-form-editor">
          <form
            className="work-form-parts"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Field label="Name">
              <input
                value={form.name ?? ""}
                maxLength={80}
                onChange={(e) => set({ name: e.target.value })}
              />
            </Field>
            <Field label="Introduction (Optional)">
              <textarea
                rows={2}
                value={form.description ?? ""}
                maxLength={2000}
                onChange={(e) => set({ description: e.target.value })}
              />
            </Field>
            <Field label="Opens an Issue of Type">
              <select
                value={form.typeId}
                onChange={(e) => set({ typeId: e.target.value })}
              >
                {usable.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </select>
            </Field>
            <h3>Questions</h3>
            <fieldset className="work-rule-action">
              <legend>Summary</legend>
              <Field label="Question for the Summary">
                <input
                  value={form.summaryLabel ?? ""}
                  maxLength={120}
                  placeholder="Summary"
                  onChange={(e) => set({ summaryLabel: e.target.value })}
                />
              </Field>
              <p className="work-note">
                Always asked: it becomes the issue's title.
              </p>
            </fieldset>
            {list.map((x, i) => (
              <Question
                key={x.fieldId}
                value={x}
                field={offers.find((o) => o.id === x.fieldId)}
                above={list
                  .slice(0, i)
                  .flatMap((y) => offers.find((o) => o.id === y.fieldId) ?? [])}
                last={i === list.length - 1}
                onChange={(c) =>
                  set({
                    fields: list.map((y, j) => (j === i ? { ...y, ...c } : y)),
                  })
                }
                onMove={(by) => set({ fields: moved(list, i, by) })}
                onRemove={() =>
                  set({ fields: settled(list.filter((_, j) => j !== i)) })
                }
              />
            ))}
            <select
              aria-label="Add a question"
              value=""
              disabled={!left.length || list.length >= 40}
              onChange={(e) =>
                set({
                  fields: [
                    ...list,
                    {
                      fieldId: e.target.value,
                      label: "",
                      help: "",
                      required: false,
                      hidden: false,
                    },
                  ],
                })
              }
            >
              <option value="">Add a Question…</option>
              {left.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
            <h3>After Sending</h3>
            <Field label="Message (Optional)">
              <textarea
                rows={2}
                value={form.thanks ?? ""}
                maxLength={500}
                placeholder="Thank you. Your answers were sent."
                onChange={(e) => set({ thanks: e.target.value })}
              />
            </Field>
            <Field label="On the Public Link, Ask for a Name and Email">
              <select
                value={form.contact ?? "optional"}
                onChange={(e) => set({ contact: e.target.value as Contact })}
              >
                <option value="none">No</option>
                <option value="optional">Yes, optional</option>
                <option value="required">Yes, required</option>
              </select>
            </Field>
            <div className="work-form-end">
              <ErrorBox error={error} />
              <div className="work-actions">
                <button type="button" onClick={onClose}>
                  Cancel
                </button>
                <button className="primary" disabled={busy}>
                  Save Form
                </button>
              </div>
            </div>
          </form>
          <section className="work-form-preview" aria-label="Preview">
            <h3>{form.name || "Your Form"}</h3>
            {form.description && (
              <p className="work-form-lead">{form.description}</p>
            )}
            <AnswerForm
              preview
              key={JSON.stringify(asks.map((a) => [a.fieldId, a.default]))}
              form={{ summaryLabel: form.summaryLabel ?? "", asks }}
            />
          </section>
        </div>
      )}
    </Modal>
  );
}

/** Question is one field a form asks. */
function Question({
  value: x,
  field,
  above,
  last,
  onChange,
  onMove,
  onRemove,
}: {
  value: RequestField;
  field?: Askable;
  above: Askable[];
  last: boolean;
  onChange: (c: Partial<RequestField>) => void;
  onMove: (by: 1 | -1) => void;
  onRemove: () => void;
}) {
  const name = field?.name ?? "A Field This Issue Type Does Not Have";
  const on = above.find((a) => a.id === x.showWhen?.fieldId);
  const [prefill, setPrefill] = useState(
    x.default !== undefined && x.default !== null,
  );
  return (
    <fieldset className="work-rule-action">
      <legend>{name}</legend>
      <span className="work-rule-tools">
        <button
          type="button"
          aria-label={`Move ${name} Up`}
          disabled={above.length === 0}
          onClick={() => onMove(-1)}
        >
          <ArrowUp size={16} aria-hidden="true" />
        </button>
        <button
          type="button"
          aria-label={`Move ${name} Down`}
          disabled={last}
          onClick={() => onMove(1)}
        >
          <ArrowDown size={16} aria-hidden="true" />
        </button>
        <button
          type="button"
          aria-label={`Remove ${name}`}
          onClick={() => onRemove()}
        >
          <X size={16} aria-hidden="true" />
        </button>
      </span>
      {field && (
        <>
          <Field label="Question">
            <input
              value={x.label}
              maxLength={80}
              placeholder={field.name}
              onChange={(e) => onChange({ label: e.target.value })}
            />
          </Field>
          <Field label="Hint (Optional)">
            <input
              value={x.help}
              maxLength={300}
              onChange={(e) => onChange({ help: e.target.value })}
            />
          </Field>
          <div className="work-form-switches">
            <label className="check">
              <input
                type="checkbox"
                checked={x.required}
                disabled={x.hidden}
                onChange={(e) => onChange({ required: e.target.checked })}
              />
              Required
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={prefill || x.hidden}
                disabled={x.hidden}
                onChange={(e) => {
                  setPrefill(e.target.checked);
                  if (!e.target.checked) onChange({ default: undefined });
                }}
              />
              Fill In Beforehand
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={x.hidden}
                onChange={(e) =>
                  onChange(
                    e.target.checked
                      ? { hidden: true, required: false, showWhen: null }
                      : { hidden: false },
                  )
                }
              />
              Hide From People
            </label>
          </div>
          {(prefill || x.hidden) && (
            <FormInput
              field={{
                fieldId: field.id,
                label: "Value",
                help: "",
                type: field.type,
                required: true,
                options: field.options,
              }}
              value={x.default}
              onChange={(v) => onChange({ default: v === "" ? undefined : v })}
            />
          )}
          {above.length > 0 && !x.hidden && (
            <div className="work-rule-row">
              <select
                aria-label={`When to ask ${name}`}
                value={x.showWhen?.fieldId ?? ""}
                onChange={(e) =>
                  onChange({
                    showWhen: e.target.value
                      ? { fieldId: e.target.value, equals: "" }
                      : null,
                  })
                }
              >
                <option value="">Always Ask</option>
                {above.map((a) => (
                  <option key={a.id} value={a.id}>
                    Only When {a.name} Is
                  </option>
                ))}
              </select>
              {x.showWhen &&
                (on?.options.length ? (
                  <select
                    aria-label="Answer"
                    value={x.showWhen.equals}
                    onChange={(e) =>
                      onChange({
                        showWhen: { fieldId: on.id, equals: e.target.value },
                      })
                    }
                  >
                    <option value="">Choose</option>
                    {on.options.map((o) => (
                      <option key={o.id} value={o.id}>
                        {o.value}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    aria-label="Answer"
                    value={x.showWhen.equals}
                    maxLength={200}
                    onChange={(e) =>
                      onChange({
                        showWhen: {
                          fieldId: x.showWhen!.fieldId,
                          equals: e.target.value,
                        },
                      })
                    }
                  />
                ))}
            </div>
          )}
        </>
      )}
    </fieldset>
  );
}
