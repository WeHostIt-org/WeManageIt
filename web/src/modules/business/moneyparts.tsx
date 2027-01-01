// What the pages about contracts and spending share: files kept with a
// record, the lines of a quote or contract, and companies to choose from.
import type { ReactNode } from "react";
import { Download, Plus, Trash2, X } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { Field } from "../../components/ui";
import { bytes } from "../../components/workspace";
import { money, type CompanyList, type CompanyPage, type Ref } from "./model";
import {
  billedPer,
  billedTexts,
  cost,
  lineTotal,
  plain,
  type Billed,
  type FileInput,
  type Series,
  type Service,
  type ServiceList,
  type SoldLine,
  type StoredFile,
} from "./money";
import { maxAge, saveFile } from "./parts";
import { base64Of, mostFile, sendTo, type Act } from "./staffparts";

export const useCompanies = (on = true) =>
  useList<CompanyList>(on ? "/business/companies?limit=500" : null, {
    maxAge,
    isEmpty: () => false,
  });

export const useCompany = (id = "") =>
  useList<CompanyPage>(id ? "/business/companies/" + id : null, {
    maxAge,
    isEmpty: () => false,
  });

export const useServices = (on = true) =>
  useList<ServiceList>(on ? "/business/services" : null, {
    maxAge,
    isEmpty: (d) => d.services.length === 0,
  });

/** fileInput reads a chosen file as it is sent. */
export async function fileInput(file: File | null): Promise<FileInput | null> {
  if (!file) return null;
  if (file.size > mostFile) throw new Error("A file is at most 10 MB.");
  return { name: file.name, file: await base64Of(file) };
}

export const fileKinds = ".pdf,.png,.jpg,.jpeg,.webp,.txt,.docx,.odt,.xlsx";

export function FileField({
  label,
  hint,
  required,
  onChange,
}: {
  label: string;
  hint?: string;
  required?: boolean;
  onChange: (file: File | null) => void;
}) {
  return (
    <Field label={label} hint={hint} required={required}>
      <input
        type="file"
        accept={fileKinds}
        onChange={(e) => onChange(e.target.files?.[0] ?? null)}
      />
    </Field>
  );
}

/** FileList are the files of one record, with what may be done to them. */
export function FileList({
  files,
  may,
  act,
  none = "No files yet.",
}: {
  files: StoredFile[];
  may: boolean;
  act: Act;
  none?: string;
}) {
  if (!files.length) return <p className="muted">{none}</p>;
  return (
    <ul className="bz-rows">
      {files.map((f) => (
        <li key={f.id}>
          <div>
            {f.name}
            <small>
              {bytes(f.size)}, added{" "}
              {formatDateTime(f.at, { dateStyle: "medium" })}
              {f.by && " by " + f.by}
            </small>
          </div>
          <span className="bz-actions bz-end">
            <button
              type="button"
              aria-label={"Download " + f.name}
              onClick={() =>
                void act.run(() => saveFile("/business/files/" + f.id))
              }
            >
              <Download size={16} aria-hidden="true" />
              Download
            </button>
            {may && (
              <button
                type="button"
                className="icon"
                aria-label={"Delete " + f.name}
                title="Delete"
                disabled={act.busy}
                onClick={async () => {
                  if (
                    await confirmAction({
                      title: "Delete " + f.name + "?",
                      body: "The file is deleted for good.",
                      confirmLabel: "Delete File",
                      danger: true,
                    })
                  )
                    void act.run(() =>
                      sendTo("files/" + f.id, undefined, "DELETE"),
                    );
                }}
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            )}
          </span>
        </li>
      ))}
    </ul>
  );
}

const fromService = (s: Service): SoldLine => ({
  serviceId: s.id,
  name: s.name,
  billed: s.billed,
  quantity: "1",
  price: plain(s.price),
  cost: plain(s.cost),
  servers: s.servers,
});

/** LinesEditor edits what is sold: services of the catalogue, and others. */
export function LinesEditor({
  lines,
  currency,
  onChange,
}: {
  lines: SoldLine[];
  currency: string;
  onChange: (lines: SoldLine[]) => void;
}) {
  const read = useServices(),
    left = (read.data?.services ?? []).filter(
      (s) => !lines.some((l) => l.serviceId === s.id),
    ),
    put = (i: number, change: Partial<SoldLine>) =>
      onChange(lines.map((l, at) => (at === i ? { ...l, ...change } : l)));
  return (
    <div className="bz-lines">
      {lines.map((l, i) => {
        const name = l.name || "service " + (i + 1);
        return (
          <div key={i} role="group" aria-label={name}>
            {l.serviceId ? (
              <span className="bz-line-name">
                {l.name}
                <small>{billedPer(l.billed)}</small>
              </span>
            ) : (
              <span className="bz-line-name">
                <input
                  aria-label={`Name of line ${i + 1}`}
                  placeholder="What it is"
                  maxLength={120}
                  value={l.name}
                  onChange={(e) => put(i, { name: e.target.value })}
                />
                <select
                  aria-label={"How " + name + " is billed"}
                  value={l.billed}
                  onChange={(e) => put(i, { billed: e.target.value as Billed })}
                >
                  {billedTexts.map(([k, label]) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
                </select>
              </span>
            )}
            <label>
              Quantity
              <input
                inputMode="decimal"
                aria-label={"Quantity of " + name}
                maxLength={9}
                value={l.quantity}
                onChange={(e) => put(i, { quantity: e.target.value })}
              />
            </label>
            <label>
              Price
              <input
                inputMode="decimal"
                aria-label={"Price of " + name}
                maxLength={12}
                value={l.price}
                onChange={(e) => put(i, { price: e.target.value })}
              />
            </label>
            <label>
              Cost to You
              <input
                inputMode="decimal"
                aria-label={"Cost of " + name}
                maxLength={12}
                value={l.cost}
                onChange={(e) => put(i, { cost: e.target.value })}
              />
            </label>
            <b>{currency && money(lineTotal(l), currency)}</b>
            <button
              type="button"
              className="icon"
              aria-label={"Remove " + name}
              title="Remove"
              onClick={() => onChange(lines.filter((_, at) => at !== i))}
            >
              <X size={16} aria-hidden="true" />
            </button>
          </div>
        );
      })}
      <div className="bz-line-add">
        {left.length > 0 && (
          <Field label="Add a Service">
            <Choice
              value=""
              placeholder="Choose from the catalogue"
              options={left.map((s) => ({
                value: s.id,
                label: s.name,
                detail:
                  cost(s.price, currency || "USD") + " " + billedPer(s.billed),
              }))}
              onChange={(id) => {
                const s = left.find((x) => x.id === id);
                if (s) onChange([...lines, fromService(s)]);
              }}
            />
          </Field>
        )}
        <button
          type="button"
          onClick={() =>
            onChange([
              ...lines,
              {
                serviceId: "",
                name: "",
                billed: "once",
                quantity: "1",
                price: "",
                cost: "",
                servers: false,
              },
            ])
          }
        >
          <Plus size={16} aria-hidden="true" />
          Add Something Else
        </button>
      </div>
    </div>
  );
}

/** CompanyField chooses a company; keep stays though it is not listed. */
export function CompanyField({
  label = "Company",
  value,
  keep,
  none = "Choose one",
  required,
  hint,
  onChange,
}: {
  label?: string;
  value: string;
  keep?: Ref;
  none?: string;
  required?: boolean;
  hint?: string;
  onChange: (id: string) => void;
}) {
  const read = useCompanies(),
    list: Ref[] = read.data?.companies ?? [];
  return (
    <Field label={label} required={required} hint={hint}>
      <Choice
        value={value}
        options={[
          { value: "", label: none },
          ...(keep?.id && !list.some((c) => c.id === keep.id) ? [keep] : []),
          ...list,
        ].map((c) => ("value" in c ? c : { value: c.id, label: c.name }))}
        onChange={onChange}
      />
    </Field>
  );
}

/** SeriesFields say how documents of a kind are numbered. */
export function SeriesFields({
  of,
  value,
  least,
  onChange,
}: {
  of: string;
  value: Series;
  /** least is the next number now: it can only go up. */
  least: number;
  onChange: (s: Series) => void;
}) {
  return (
    <div className="form-grid">
      <Field label={of + " Begin With"}>
        <input
          value={value.prefix}
          maxLength={12}
          onChange={(e) => onChange({ ...value, prefix: e.target.value })}
        />
      </Field>
      <Field label={"Next Number for " + of}>
        <input
          type="number"
          required
          min={least}
          max={999_999_999}
          value={value.next}
          onChange={(e) => onChange({ ...value, next: Number(e.target.value) })}
        />
      </Field>
    </div>
  );
}

export const Num = ({ children }: { children: ReactNode }) => (
  <td className="num">{children}</td>
);

/** PurposeFields say which project and cost centre a cost is for. There are
 * none to choose from until someone sets them up. */
export function PurposeFields({
  value,
  list,
  onChange,
}: {
  value: { projectId: string; centreId: string };
  list: { projects: Ref[] | null; centres: Ref[] | null };
  onChange: (change: { projectId?: string; centreId?: string }) => void;
}) {
  const fields = [
    ["projectId", "For a Project", "No", list.projects ?? []],
    ["centreId", "Cost Centre", "The one of whoever asks", list.centres ?? []],
  ] as const;
  return fields.map(
    ([k, label, none, refs]) =>
      (refs.length > 0 || value[k]) && (
        <Field key={k} label={label}>
          <Choice
            value={value[k]}
            options={[
              { value: "", label: none },
              ...(value[k] && !refs.some((r) => r.id === value[k])
                ? [{ value: value[k], label: "No longer there" }]
                : []),
              ...refs.map((r) => ({ value: r.id, label: r.name })),
            ]}
            onChange={(id) => onChange({ [k]: id })}
          />
        </Field>
      ),
  );
}
