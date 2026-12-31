// What the Advertising pages share: who the person is here, the address
// each page keeps, forms, pictures of the library and choosing them.
import {
  useDeferredValue,
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { Check, Film, Music, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { Enlargeable } from "../../components/DiagramViewer";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  bestLevel,
  micros,
  networkNames,
  pageHash,
  plain,
  queryIn,
  rankOf,
  sizeName,
  type Account,
  type Level,
  type NetworkId,
  type Overview,
} from "./model";
import type { Asset, Kept, Library } from "./types";

export const maxAge = 30_000;
export const changed = () => invalidateCached("/advertising");

/** useMe is what the person may do, from the accounts shared with them. */
export function useMe() {
  const { data } = useList<Overview>("/advertising?days=7", {
    maxAge: 60_000,
    isEmpty: () => false,
  });
  const accounts = data?.accounts ?? [],
    best: Level | "" = data?.manage ? "admin" : bestLevel(accounts);
  return {
    known: !!data,
    accounts,
    manage: !!data?.manage,
    may: (level: Level) => rankOf(best) >= rankOf(level),
    on: (id: string, level: Level) =>
      rankOf(accounts.find((a) => a.id === id)?.level ?? "") >= rankOf(level),
  };
}

/** useAddress keeps what a page shows in its address. set replaces it, and
 * go adds a step to go back to. */
export function useAddress(page: string) {
  const [q, setQ] = useState(() => queryIn(location.hash, page));
  useEffect(() => {
    const read = () => {
      if (location.hash.startsWith(pageHash(page)))
        setQ(queryIn(location.hash, page));
    };
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, [page]);
  const next = (change: Record<string, string | undefined>) =>
    pageHash(page, { ...Object.fromEntries(q), ...change });
  return {
    get: (key: string) => q.get(key) ?? "",
    set: (change: Record<string, string | undefined>) => {
      history.replaceState(null, "", next(change));
      setQ(queryIn(location.hash, page));
    },
    go: (change: Record<string, string | undefined>) => {
      location.hash = next(change);
    },
  };
}

/** useWork runs one thing at a time and keeps what went wrong. */
export function useWork() {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const run = async (work: () => Promise<unknown>, done = "") => {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await work();
      setNotice(done);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      changed();
      setBusy(false);
    }
  };
  return { busy, error, notice, run, setError };
}

export function Said({ error, notice }: { error: string; notice: string }) {
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
    </>
  );
}

/** saveKept makes a kept thing, or saves the change to it. */
export const saveKept = <T extends Kept>(path: string, v: T) =>
  v.id
    ? api<T>(`/advertising/${path}/${v.id}`, "PUT", v)
    : api<T>(`/advertising/${path}`, "POST", v);

export const removeKept = (path: string, id: string) =>
  api(`/advertising/${path}/${id}`, "DELETE");

export const blank: Kept = {
  id: "",
  revision: 0,
  createdBy: "",
  updatedBy: "",
  updatedAt: "0001-01-01T00:00:00Z",
};

/** EditDialog edits a copy of something and saves it whole. */
export function EditDialog<T>({
  title,
  start,
  save,
  remove,
  saveLabel = "Save",
  medium,
  wide,
  onClose,
  children,
}: {
  title: string;
  start: T;
  save: (v: T) => Promise<unknown>;
  /** remove also takes the question to ask first. */
  remove?: { label: string; body: string; run: () => Promise<unknown> };
  saveLabel?: string;
  medium?: boolean;
  wide?: boolean;
  onClose: () => void;
  children: (v: T, set: (change: Partial<T>) => void) => ReactNode;
}) {
  const [v, setV] = useState(start);
  const work = useWork();
  return (
    <Modal title={title} onClose={onClose} medium={medium} wide={wide}>
      <form
        onSubmit={async (e: FormEvent) => {
          e.preventDefault();
          if (await work.run(() => save(v))) onClose();
        }}
      >
        {children(v, (change) => setV((now) => ({ ...now, ...change })))}
        <ErrorBox error={work.error} />
        <div className="form-actions">
          {remove && (
            <button
              type="button"
              className="danger"
              disabled={work.busy}
              onClick={async () => {
                if (
                  (await confirmAction({
                    title: remove.label + "?",
                    body: remove.body,
                    confirmLabel: remove.label,
                    danger: true,
                  })) &&
                  (await work.run(remove.run))
                )
                  onClose();
              }}
            >
              {remove.label}
            </button>
          )}
          <button type="submit" className="primary" disabled={work.busy}>
            {saveLabel}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** Pick is a labelled choice of a few named values. */
export function Pick<T extends string>({
  label,
  value,
  options,
  onChange,
  hint,
  required,
}: {
  label: string;
  value: T;
  options: readonly (readonly [T, string])[];
  onChange: (value: T) => void;
  hint?: string;
  required?: boolean;
}) {
  return (
    <Field label={label} hint={hint} required={required}>
      {options.length > 12 ? (
        <Choice
          value={value}
          required={required}
          options={options.map(([v, l]) => ({ value: v, label: l }))}
          onChange={(v) => onChange(v as T)}
        />
      ) : (
        <select
          value={value}
          required={required}
          onChange={(e) => onChange(e.target.value as T)}
        >
          {options.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      )}
    </Field>
  );
}

export function Text({
  label,
  value,
  onChange,
  rows,
  max = 300,
  hint,
  required,
  type = "text",
  placeholder,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** rows makes it a box of several lines. */
  rows?: number;
  max?: number;
  hint?: string;
  required?: boolean;
  type?: string;
  placeholder?: string;
}) {
  return (
    <Field label={label} hint={hint} required={required}>
      {rows ? (
        <textarea
          rows={rows}
          maxLength={max}
          value={value}
          required={required}
          placeholder={placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : (
        <input
          type={type}
          maxLength={max}
          value={value}
          required={required}
          placeholder={placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </Field>
  );
}

/** Amount is money as people type it, kept in millionths. */
export function Amount({
  label,
  value,
  currency,
  onChange,
  hint,
  required,
}: {
  label: string;
  value: number;
  currency: string;
  onChange: (value: number) => void;
  hint?: string;
  required?: boolean;
}) {
  const [text, setText] = useState(plain(value)),
    [wrong, setWrong] = useState("");
  const mine = useRef(value);
  useEffect(() => {
    if (value !== mine.current) setText(plain(value));
    mine.current = value;
  }, [value]);
  return (
    <Field
      label={currency ? `${label}, ${currency}` : label}
      hint={hint}
      required={required}
      error={wrong}
    >
      <input
        inputMode="decimal"
        autoComplete="off"
        maxLength={20}
        required={required}
        value={text}
        onChange={(e) => {
          const t = e.target.value,
            n = t.trim() ? micros(t) : 0;
          setText(t);
          setWrong(n === null ? "Write an amount, such as 25.50" : "");
          if (n !== null) {
            mine.current = n;
            onChange(n);
          }
        }}
      />
    </Field>
  );
}

export function Whole({
  label,
  value,
  min,
  max,
  onChange,
  hint,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  onChange: (value: number) => void;
  hint?: string;
}) {
  return (
    <Field label={label} hint={hint} required>
      <input
        type="number"
        required
        min={min}
        max={max}
        value={Number.isNaN(value) ? "" : value}
        onChange={(e) => onChange(e.target.valueAsNumber)}
      />
    </Field>
  );
}

export function Tick({
  label,
  checked,
  onChange,
  detail,
  disabled,
}: {
  label: string;
  checked: boolean;
  onChange: (on: boolean) => void;
  detail?: ReactNode;
  disabled?: boolean;
}) {
  return (
    <label className="check ad-tick">
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>
        {label}
        {detail && <small>{detail}</small>}
      </span>
    </label>
  );
}

/** Segments are a few choices beside each other, one of them on. */
export function Segments<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: readonly (readonly [T, string])[];
  onChange: (value: T) => void;
}) {
  return (
    <div className="segmented" role="group" aria-label={label}>
      {options.map(([v, l]) => (
        <button
          key={v}
          type="button"
          aria-pressed={v === value}
          onClick={() => onChange(v)}
        >
          {l}
        </button>
      ))}
    </div>
  );
}

/** Search is a search box that waits while someone types. */
export function useSearch(): [string, string, (t: string) => void] {
  const [term, setTerm] = useState("");
  return [term, useDeferredValue(term.trim()), setTerm];
}

/** AccountPick chooses an ad account the person has a level on. */
export function AccountPick({
  accounts,
  value,
  onChange,
  all,
  label = "Ad Account",
}: {
  accounts: Account[];
  value: string;
  onChange: (id: string) => void;
  /** all names the choice of every account. */
  all?: string;
  label?: string;
}) {
  return (
    <Field label={label} required={!all}>
      <select
        value={value}
        required={!all}
        onChange={(e) => onChange(e.target.value)}
      >
        {(all || !value) && (
          <option value="">{all ?? "Choose an account"}</option>
        )}
        {accounts.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name} ({networkNames[a.network]}, {a.currency})
          </option>
        ))}
      </select>
    </Field>
  );
}

export const networkChoices: [NetworkId | "", string][] = [
  ["", "All Networks"],
  ["meta", networkNames.meta],
  ["google", networkNames.google],
  ["tiktok", networkNames.tiktok],
];

/** Meter is how much of a limit is used, in words and as a bar. */
export function Meter({
  name,
  value,
  share,
  note,
  calm,
}: {
  name: string;
  value: string;
  share: number;
  note?: string;
  /** calm is for something that is good to be full. */
  calm?: boolean;
}) {
  const id = useId(),
    tone = calm ? "" : share >= 0.95 ? "bad" : share >= 0.8 ? "warn" : "";
  return (
    <div className="ad-meter">
      <p>
        <span id={id}>{name}</span>
        <span className="num">{value}</span>
      </p>
      <div
        className="ad-meter-bar"
        role="meter"
        aria-labelledby={id}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(Math.min(share, 1) * 100)}
        aria-valuetext={value}
      >
        <i
          className={tone}
          style={{ inlineSize: Math.min(share, 1) * 100 + "%" }}
        />
      </div>
      {note && <small>{note}</small>}
    </div>
  );
}

// ---- pictures and videos

export const fileOf = (id: string, size: "small" | "" = "") =>
  `/api/advertising/library/${id}/file` + (size && "?size=" + size);

/** Thumb is a small picture of something in the library, or its kind. */
export function Thumb({
  id,
  kind = "image",
  alt,
}: {
  id: string;
  kind?: string;
  alt: string;
}) {
  const [failed, setFailed] = useState(false);
  if (!id || failed || kind === "audio")
    return (
      <span className="ad-thumb ad-thumb-none" role="img" aria-label={alt}>
        {kind === "audio" ? <Music size={20} /> : <Film size={20} />}
      </span>
    );
  if (kind === "video")
    return (
      <video
        className="ad-thumb"
        src={fileOf(id) + "#t=0.1"}
        muted
        playsInline
        preload="metadata"
        aria-label={alt}
        onError={() => setFailed(true)}
      />
    );
  return (
    <img
      className="ad-thumb"
      src={fileOf(id, "small")}
      alt={alt}
      loading="lazy"
      onError={() => setFailed(true)}
    />
  );
}

/** Media shows something of the library: a picture that enlarges, or a
 * video or sound with its controls. */
export function Media({
  asset: a,
}: {
  asset: Pick<Asset, "id" | "kind" | "name">;
}) {
  if (a.kind === "video")
    return (
      <video
        className="ad-media"
        src={fileOf(a.id)}
        controls
        playsInline
        preload="metadata"
        aria-label={a.name}
      />
    );
  if (a.kind === "audio")
    return (
      <audio
        className="ad-sound"
        src={fileOf(a.id)}
        controls
        preload="none"
        aria-label={a.name}
      />
    );
  return (
    <span className="ad-media">
      <Enlargeable src={fileOf(a.id)} alt={a.name} loading="lazy" />
    </span>
  );
}

/** sendFile uploads one file to the library. */
export const sendFile = (file: Blob, query: Record<string, string>) =>
  api<Asset>(
    "/advertising/library/uploads?" + new URLSearchParams(query),
    "POST",
    file,
  );

export const mediaTypes: Record<string, string> = {
  image: "image/png,image/jpeg,image/gif,image/webp",
  video: "video/mp4,video/quicktime,video/webm",
  audio: "audio/mpeg,audio/mp4,audio/wav,.mp3,.m4a,.wav",
};

/** AssetPicker chooses from the library, or uploads to it. */
export function AssetPicker({
  title = "Choose From the Library",
  kinds = ["image"],
  most = 1,
  chosen = [],
  onPick,
  onClose,
}: {
  title?: string;
  kinds?: Asset["kind"][];
  most?: number;
  chosen?: string[];
  onPick: (assets: Asset[]) => void;
  onClose: () => void;
}) {
  const [term, search, setTerm] = useSearch(),
    [kind, setKind] = useState(kinds.length === 1 ? kinds[0] : ""),
    [limit, setLimit] = useState(24),
    [picked, setPicked] = useState<Asset[]>([]);
  const work = useWork(),
    file = useRef<HTMLInputElement>(null);
  const q = new URLSearchParams({ limit: String(limit) });
  if (search) q.set("q", search);
  if (kind) q.set("kind", kind);
  const read = useList<Library>("/advertising/library?" + q, {
    maxAge,
    keep: "advertising-picker",
    isEmpty: (d) => d.bundles.length === 0,
  });
  const list = (read.data?.bundles ?? [])
    .flatMap((b) => b.assets)
    .filter((a) => kinds.includes(a.kind) && !chosen.includes(a.id));
  const toggle = (a: Asset) => {
    if (most === 1) {
      onPick([a]);
      onClose();
      return;
    }
    setPicked((now) =>
      now.some((x) => x.id === a.id)
        ? now.filter((x) => x.id !== a.id)
        : now.length < most
          ? [...now, a]
          : now,
    );
  };
  return (
    <Modal
      title={title}
      onClose={onClose}
      wide
      unsaved={() => picked.length > 0}
    >
      <div className="ad-bar" role="group" aria-label="Find in the library">
        <label className="ad-grow">
          <span>Search</span>
          <input
            type="search"
            maxLength={200}
            value={term}
            onChange={(e) => setTerm(e.target.value)}
          />
        </label>
        {kinds.length > 1 && (
          <label>
            <span>Kind</span>
            <select
              value={kind}
              onChange={(e) => setKind(e.target.value as Asset["kind"])}
            >
              <option value="">Any</option>
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {{ image: "Pictures", video: "Videos", audio: "Sounds" }[k]}
                </option>
              ))}
            </select>
          </label>
        )}
        <button
          type="button"
          disabled={work.busy}
          onClick={() => file.current?.click()}
        >
          <Upload size={16} aria-hidden="true" />
          {work.busy ? "Uploading…" : "Upload"}
        </button>
        <input
          ref={file}
          type="file"
          hidden
          accept={kinds.map((k) => mediaTypes[k]).join(",")}
          onChange={async (e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f)
              await work.run(async () =>
                toggle(await sendFile(f, { name: f.name })),
              );
          }}
        />
      </div>
      <ErrorBox error={work.error} />
      <ListState
        read={read}
        loading="Loading the library…"
        empty={
          <Empty title={search ? "Nothing Matches" : "Nothing Here Yet"}>
            {search
              ? "Try other words, or upload a file."
              : "Upload a file, or make ads with Create Ads."}
          </Empty>
        }
      >
        <div className="ad-grid ad-grid-small">
          {list.map((a) => {
            const on = picked.some((x) => x.id === a.id);
            return (
              <button
                key={a.id}
                type="button"
                className="ad-pick"
                aria-pressed={on}
                onClick={() => toggle(a)}
              >
                <Thumb id={a.id} kind={a.kind} alt="" />
                <span>
                  {on && <Check size={16} aria-hidden="true" />}
                  {a.name}
                </span>
                {a.sizeName && <small>{sizeName(a.sizeName)}</small>}
              </button>
            );
          })}
        </div>
        {(read.data?.total ?? 0) > limit && limit < 200 && (
          <button type="button" onClick={() => setLimit(limit + 48)}>
            Show More
          </button>
        )}
      </ListState>
      {most > 1 && (
        <div className="form-actions">
          <button
            type="button"
            className="primary"
            disabled={picked.length === 0}
            onClick={() => {
              onPick(picked);
              onClose();
            }}
          >
            {picked.length ? `Use ${picked.length}` : "Choose Some"}
          </button>
        </div>
      )}
    </Modal>
  );
}
