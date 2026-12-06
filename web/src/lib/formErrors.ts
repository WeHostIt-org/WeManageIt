// Field-level errors for forms. Core answers a refused request with one
// sentence ({error: "..."}), not a field name, so fieldFor reads the
// sentence for the field it is about: when exactly one of the form's fields
// is named in it, the error shows under that field (Field's error prop);
// otherwise it stays a form-level error (ErrorBox). useFormErrors holds both
// and moves focus to the first invalid field after a failed submit.
import { useCallback, useEffect, useRef, useState } from "react";
import { message, splitRequestId } from "./api";

/** FieldTerms maps a field's key to the words that name it in an error:
 * a phrase, a list of phrases, or a pattern. */
export type FieldTerms = Record<string, string | string[] | RegExp>;

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

type Span = [start: number, end: number];

// spans are where a field's terms appear in the text, as whole words.
function spans(text: string, term: string | string[] | RegExp): Span[] {
  const found: Span[] = [];
  const patterns =
    term instanceof RegExp
      ? [new RegExp(term.source, term.flags.replace("g", "") + "g")]
      : (Array.isArray(term) ? term : [term])
          .filter((t) => t.trim())
          .map(
            (t) =>
              new RegExp(
                "(?<![\\p{L}\\p{N}])" +
                  escape(t.trim()).replace(/\s+/g, "[\\s-]+") +
                  "(?![\\p{L}\\p{N}])",
                "giu",
              ),
          );
  for (const p of patterns)
    for (const m of text.matchAll(p))
      if (m[0]) found.push([m.index, m.index + m[0].length]);
  return found;
}

/** fieldFor is the key of the one field an error names, or undefined when
 * it names none or more than one (such as "Invalid username or password",
 * which must not say which was wrong). A term inside a longer term of
 * another field does not count: "Current password is wrong" names Current
 * password, not New password's "password". */
export function fieldFor(text: string, fields: FieldTerms) {
  const { text: plain } = splitRequestId(text);
  const found = Object.keys(fields).map(
    (k) => [k, spans(plain, fields[k])] as const,
  );
  const inside = ([s, e]: Span, k: string) =>
    found.some(
      ([other, list]) =>
        other !== k &&
        list.some(([os, oe]) => os <= s && e <= oe && oe - os > e - s),
    );
  const hits = found
    .filter(([k, list]) => list.some((span) => !inside(span, k)))
    .map(([k]) => k);
  return hits.length === 1 ? hits[0] : undefined;
}

export type FormErrors = { form: string; fields: Record<string, string> };

/** splitError places an error: under its field, or on the form. */
export function splitError(error: unknown, fields: FieldTerms): FormErrors {
  const text = typeof error === "string" ? error : message(error);
  const key = text ? fieldFor(text, fields) : undefined;
  return key
    ? { form: "", fields: { [key]: splitRequestId(text).text } }
    : { form: text, fields: {} };
}

/** focusFirstInvalid focuses the first control marked invalid in a form
 * (or the page), in document order, and says whether it found one. */
export function focusFirstInvalid(root: ParentNode | null | undefined) {
  const el = (root ?? document).querySelector<HTMLElement>(
    '[aria-invalid="true"]',
  );
  if (!el) return false;
  el.focus();
  return true;
}

/** labelTerm is the phrase a Field's label gives for matching errors:
 * the label without a trailing "(PEM)", "(optional)" or similar note. */
export function labelTerm(label: string) {
  return label
    .replace(/\s*\([^)]*\)\s*$/, "")
    .replace(/\s+/g, " ")
    .trim();
}

/** fieldErrorEvent carries an error (detail: its text, "" to clear) from
 * a form's ErrorBox to the Field it names. */
export const fieldErrorEvent = "wmi-field-error";

/** relayTarget is the Field an ErrorBox's error should show under
 * instead: the box must sit in a form or just before one, and the error
 * must name exactly one of that form's Field labels (fieldFor). This is
 * how forms that keep one error string still get field-level errors. */
export function relayTarget(box: Element, error: string) {
  const next = box.nextElementSibling;
  const form = box.closest("form") ?? (next?.tagName === "FORM" ? next : null);
  if (!form) return null;
  const fields = Array.from(form.querySelectorAll<HTMLElement>(".field")),
    terms: FieldTerms = {};
  fields.forEach((f, i) => {
    const label = f.querySelector(":scope > label");
    if (!label) return;
    const text = Array.from(label.childNodes)
      .filter(
        (n) =>
          !(n instanceof Element && n.classList.contains("field-required")),
      )
      .map((n) => n.textContent ?? "")
      .join("");
    terms[i] = labelTerm(text);
  });
  const hit = fieldFor(error, terms);
  return hit === undefined ? null : fields[Number(hit)];
}

/** useFormErrors keeps a form's errors. fail(err) places a caught error
 * (or a message) with splitError; give it terms for the fields the form
 * shows now if they differ from the hook's (an error naming a field the
 * form does not show stays on the form). setField sets one field's error
 * from the form's own checks; field(key) is the props for that key's
 * Field; clear() empties them before a new attempt. Give formRef to the
 * form so focus moves to its first invalid field. Its ErrorBox takes
 * stay, since the errors are placed here already. */
export function useFormErrors(fields: FieldTerms = {}) {
  const [errors, setErrors] = useState<FormErrors>({ form: "", fields: {} });
  const [attempt, setAttempt] = useState(0);
  const root = useRef<HTMLElement | null>(null);
  // formRef suits a form or any element that holds the fields.
  const formRef = useCallback((el: HTMLElement | null) => {
    root.current = el;
  }, []);
  const terms = useRef(fields);
  terms.current = fields;
  useEffect(() => {
    if (attempt) focusFirstInvalid(root.current);
  }, [attempt]);
  // terms overrides the hook's fields for a form that shows other fields.
  const fail = useCallback((error: unknown, terms_?: FieldTerms) => {
    setErrors(splitError(error, terms_ ?? terms.current));
    setAttempt((n) => n + 1);
  }, []);
  const setField = useCallback((key: string, text: string) => {
    setErrors({ form: "", fields: { [key]: text } });
    setAttempt((n) => n + 1);
  }, []);
  const setForm = useCallback(
    (text: string) => setErrors({ form: text, fields: {} }),
    [],
  );
  const clear = useCallback(() => setErrors({ form: "", fields: {} }), []);
  const field = (key: string) => ({
    error: errors.fields[key] || undefined,
    // Editing the field takes its error away; the input stays.
    onEdit: () =>
      setErrors((e) =>
        e.fields[key]
          ? { form: e.form, fields: { ...e.fields, [key]: "" } }
          : e,
      ),
  });
  return {
    error: errors.form,
    fields: errors.fields,
    fail,
    setField,
    setForm,
    clear,
    field,
    formRef,
  };
}
