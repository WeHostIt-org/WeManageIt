// What the pages of the People area share: people to choose from, whom
// something is for, and a button's work with its answer.
import { useState, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Choice, SuggestInput } from "../../components/Combobox";
import { ErrorBox, Field } from "../../components/ui";
import { Status } from "../../components/workspace";
import type { Person } from "./model";
import { changed, maxAge } from "./parts";
import {
  documentState,
  type PeopleSettings,
  type StaffDocument,
} from "./staff";

export const usePeople = (on = true) =>
  useList<{ people: Person[] }>(on ? "/business/people" : null, {
    maxAge,
    isEmpty: (d) => d.people.length === 0,
  });

export const usePeopleSettings = (on = true) =>
  useList<PeopleSettings>(on ? "/business/people/settings" : null, {
    maxAge: 0,
    isEmpty: () => false,
  });

/** useAct runs what a button does: one thing at a time, then what it said
 * or why it failed. */
export function useAct() {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  return {
    busy,
    notice,
    say: setNotice,
    run: async (work: () => Promise<unknown>, said = "") => {
      setBusy(true);
      setError("");
      setNotice("");
      try {
        await work();
        setNotice(said);
      } catch (e) {
        setError(message(e));
      } finally {
        setBusy(false);
        changed();
      }
    },
    /** says goes above the lists the buttons are in. */
    says: (
      <>
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        <ErrorBox error={error} />
      </>
    ),
  };
}
export type Act = ReturnType<typeof useAct>;

export function PersonField({
  label,
  people,
  value,
  onChange,
  none,
  but = "",
  left = false,
  account = false,
  hint,
  required,
}: {
  label: string;
  people: Person[] | undefined;
  value: string;
  onChange: (id: string) => void;
  /** none is what choosing nobody is called. */
  none?: string;
  /** but leaves one person out. */
  but?: string;
  /** left also offers people who left. */
  left?: boolean;
  /** account offers only people who can sign in. */
  account?: boolean;
  hint?: string;
  required?: boolean;
}) {
  return (
    <Field label={label} hint={hint} required={required}>
      <Choice
        value={value}
        options={[
          { value: "", label: none ?? "Choose one" },
          ...(people ?? [])
            .filter(
              (p) =>
                p.id !== but &&
                (left || p.state !== "left") &&
                (!account || p.userId),
            )
            .map((p) => ({
              value: p.id,
              label: p.name,
              detail: p.title || p.team,
            })),
        ]}
        onChange={onChange}
      />
    </Field>
  );
}

/** ForFields narrow whom something is for. */
export function ForFields({
  value,
  people,
  plain,
  onChange,
}: {
  value: { team: string; location: string };
  people: Person[] | undefined;
  /** plain says where someone works, and narrows nothing. */
  plain?: boolean;
  onChange: (change: { team?: string; location?: string }) => void;
}) {
  const seen = (pick: (p: Person) => string) => [
    ...new Set((people ?? []).map(pick).filter(Boolean)),
  ];
  return (
    <div className="form-grid">
      <Field label="Team" hint={plain ? undefined : "Empty is every team."}>
        <SuggestInput
          value={value.team}
          maxLength={120}
          suggestions={seen((p) => p.team)}
          onChange={(e) => onChange({ team: e.target.value })}
        />
      </Field>
      <Field
        label="Location"
        hint={plain ? undefined : "Empty is every location."}
      >
        <SuggestInput
          value={value.location}
          maxLength={120}
          suggestions={seen((p) => p.location)}
          onChange={(e) => onChange({ location: e.target.value })}
        />
      </Field>
    </div>
  );
}

export function Check({
  label,
  detail,
  checked,
  disabled,
  onChange,
}: {
  label: ReactNode;
  detail?: ReactNode;
  checked: boolean;
  disabled?: boolean;
  onChange: (on: boolean) => void;
}) {
  return (
    <label className="check bz-check">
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

export function DocumentStatus({ of: d }: { of: StaffDocument }) {
  const [tone, words] = documentState(d);
  return <Status tone={tone}>{words}</Status>;
}

/** sendTo posts to one of the area's routes. */
export const sendTo = <T,>(path: string, body?: unknown, method = "POST") =>
  api<T>("/business/" + path, method, body);

export const mostFile = 10 * 1024 * 1024;

/** base64Of reads a file as the server takes it. */
export const base64Of = (file: File) =>
  new Promise<string>((done, fail) => {
    const r = new FileReader();
    r.onload = () => done(String(r.result).split(",")[1] ?? "");
    r.onerror = () => fail(new Error("The file could not be read."));
    r.readAsDataURL(file);
  });
