import {
  useEffect,
  useLayoutEffect,
  useRef,
  useId,
  useState,
  isValidElement,
  cloneElement,
  Fragment,
  type ReactNode,
  type ReactElement,
  type HTMLAttributes,
  type KeyboardEvent,
  type MouseEvent,
  type RefObject,
  type SyntheticEvent,
} from "react";
import {
  X,
  ArrowUpRight,
  Layers3,
  AlertCircle,
  AlertTriangle,
  Ban,
  CheckCircle2,
  Plus,
} from "lucide-react";
import ErrorBoundary from "./ErrorBoundary";
import { AgentOptionBlock } from "./AgentOptionBlock";
import { HelpTip } from "./HelpTip";
import { PageStar } from "./QuickAccessStar";
import { parseBlock } from "../modules/agents/agentOptions";
import { splitRequestId } from "../lib/api";
import { fieldErrorEvent, relayTarget } from "../lib/formErrors";
import { revealError } from "../lib/revealError";
import { productName, useEdition } from "../lib/edition";
import { useWorkPane } from "../lib/workpane";
/** Brand is the product's official logo: WeManageIt's, or a standalone app's
 * own (lib/edition) with a quiet line saying it is part of WeManageIt. Core
 * answers the logo's address with the running edition's file
 * (internal/server/icons.go). It follows the theme; dark is for a place that
 * is dark in every theme. compact adds the icon alone, for the style sheet to
 * show in place of the logo where there is no room (graphite.css, "The
 * logo"). home makes it the link to the start page. */
export function Brand({
  home = false,
  dark = false,
  compact = false,
}: {
  home?: boolean;
  dark?: boolean;
  compact?: boolean;
}) {
  const edition = useEdition();
  const product = productName(edition);
  // The files are 64 units high: 312 wide for ten letters, 336 for more.
  const wide = product.length > 10;
  // The link's own label says the name, so the picture in it does not.
  const alt = home ? "" : product;
  const logo = (theme: "light" | "dark", className: string) => (
    <img
      className={className}
      src={`/icons/logo-${theme}.svg`}
      alt={alt}
      width={wide ? 336 : 312}
      height={64}
    />
  );
  const Tag = home ? "a" : "div";
  return (
    <Tag
      className={"brand" + (wide ? " brand-wide" : "")}
      {...(home ? { href: "/", "aria-label": product + " home" } : {})}
    >
      <span className="brand-full">
        {dark ? (
          logo("dark", "brand-logo")
        ) : (
          <>
            {logo("light", "brand-logo on-light")}
            {logo("dark", "brand-logo on-dark")}
          </>
        )}
        {product !== edition.family && (
          <small className="brand-family">Part of {edition.family}</small>
        )}
      </span>
      {compact && (
        <img
          className="brand-mark"
          src="/icons/icon.svg"
          alt={alt}
          width={32}
          height={32}
        />
      )}
    </Tag>
  );
}
export function Badge({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: string;
}) {
  return (
    <span className={"badge " + tone}>
      <i />
      {children}
    </span>
  );
}
export type NoticeState = "good" | "warn" | "bad";
const stateIcons = { good: CheckCircle2, warn: AlertTriangle, bad: Ban };
// StateIcon leads a notice on a .state-surface (evolution.css) so its state
// is never told by colour alone: a check, a warning triangle or a blocked
// circle, in the state's colour. Decorative: the notice's words say it too.
export function StateIcon({
  state,
  size = 16,
}: {
  state: NoticeState;
  size?: number;
}) {
  const Icon = stateIcons[state];
  return <Icon className="state-icon" size={size} aria-hidden="true" />;
}
// Empty says why a list or page has nothing to show and offers the next
// step: action is the page's own create, add or connect action (or Clear
// Filters when a filter emptied it), shown only where the person may use
// it; secondary is a quieter extra, such as the page's docs link.
export function Empty({
  title,
  children,
  action,
  secondary,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
  secondary?: ReactNode;
}) {
  return (
    <div className="empty">
      <div className="empty-icon" aria-hidden="true">
        <Layers3 size={28} />
      </div>
      <h3>{title}</h3>
      <p>{children}</p>
      {(action || secondary) && (
        <div className="empty-actions">
          {action}
          {secondary}
        </div>
      )}
    </div>
  );
}
/** AddEnvironment is an empty state's action that opens the top bar's Add
 * Environment form (label names it on pages about one kind, such as
 * clusters). Pass it only to those who may add one. It is the primary
 * button only when the page header has no primary of its own. */
export function AddEnvironment({
  onClick,
  primary = false,
  label = "Add Environment",
}: {
  onClick: () => void;
  primary?: boolean;
  label?: string;
}) {
  return (
    <button
      type="button"
      className={primary ? "primary" : undefined}
      onClick={onClick}
    >
      <Plus size={18} aria-hidden="true" />
      {label}
    </button>
  );
}
// Field labels its control. A required control (the single child's
// `required` prop, or `required` here when Field holds something else) shows
// a "Required" marker in words, unless the label already says "(required)"
// or "(optional)". A short hint (a format, such as "One per line.") always
// shows; a longer one is an explanation and shows only with Help on, unless
// keepHint says it is a warning the person must see.
//
// error shows under the control, with an icon and in the error colour,
// linked to it with aria-describedby and aria-invalid, and announced once
// when it appears (useFormErrors in lib/formErrors gives it and onEdit).
// The browser's own checks (required, minLength, type, pattern) show here
// too instead of its bubble: on submit, and on leaving a field that was
// changed; focus goes to the form's first invalid field. The input stays.
type FieldControl = HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement;
const isControl = (el: EventTarget | null): el is FieldControl =>
  el instanceof HTMLInputElement ||
  el instanceof HTMLSelectElement ||
  el instanceof HTMLTextAreaElement;
const nativeControls = new Set(["input", "select", "textarea"]);
const joinIds = (...ids: (string | undefined | false)[]) =>
  ids.filter(Boolean).join(" ") || undefined;
export function Field({
  label,
  children,
  hint,
  required,
  keepHint,
  error,
  onEdit,
  helpDoc,
}: {
  label: string;
  children: ReactNode;
  hint?: string;
  required?: boolean;
  keepHint?: boolean;
  error?: string;
  // onEdit runs when the person changes the control (it clears error).
  onEdit?: () => void;
  // helpDoc is a long hint's help topic (lib/help-docs).
  helpDoc?: string;
}) {
  const id = useId();
  const wrap = useRef<HTMLDivElement>(null);
  const [checked, setChecked] = useState(""),
    // relayed is an error a form's ErrorBox moved here (relayTarget).
    [relayed, setRelayed] = useState("");
  // edited are the controls the person has changed, so leaving one that was
  // never touched shows no error.
  const edited = useRef(new WeakSet<EventTarget>());
  const shown = error || relayed || checked;
  const errorId = id + "-error";
  // A hint of eight words or more is help: hidden unless Help is on, and
  // shown by the "?" beside the label (HelpTip).
  const longHint = !!hint && !keepHint && hint.trim().split(/\s+/).length >= 8;
  const labelRow = useRef<HTMLDivElement>(null);
  const child = isValidElement(children)
    ? (children as ReactElement<{
        id?: string;
        required?: unknown;
        "aria-describedby"?: string;
        "aria-required"?: boolean;
        "aria-invalid"?: boolean;
      }>)
    : null;
  const native = !!child?.props.required;
  // A native control gets the error through its props; anything else
  // (a component or a group) has its first control marked below.
  const direct = !!child && nativeControls.has(String(child.type));
  const marked =
    (required ?? native) && !/[(,]\s*(required|optional)\)/i.test(label);
  useEffect(() => {
    const el = wrap.current;
    if (!el) return;
    // invalid does not bubble, so it is caught on the way down.
    const onInvalid = (e: Event) => {
      if (!isControl(e.target)) return;
      e.preventDefault();
      setChecked(e.target.validationMessage);
      const form = e.target.form;
      const first = form
        ? Array.from(form.elements).find(
            (c) => isControl(c) && c.willValidate && !c.validity.valid,
          )
        : e.target;
      if (first === e.target) e.target.focus();
    };
    const onRelay = (e: Event) => {
      const text = (e as CustomEvent<string>).detail;
      setRelayed(text);
      if (text)
        el.querySelector<HTMLElement>(
          "input:not([type=hidden]), select, textarea, [role=combobox]",
        )?.focus();
    };
    const onLeave = (e: Event) => {
      if (!isControl(e.target) || !edited.current.has(e.target)) return;
      // Going to the form's submit button: the submit checks it, and an
      // error shown now would move the button out from under the click.
      const next = (e as FocusEvent).relatedTarget;
      if (
        next instanceof HTMLButtonElement &&
        next.type === "submit" &&
        next.form === e.target.form
      )
        return;
      setChecked(e.target.validity.valid ? "" : e.target.validationMessage);
    };
    el.addEventListener(fieldErrorEvent, onRelay);
    el.addEventListener("invalid", onInvalid, true);
    el.addEventListener("focusout", onLeave);
    return () => {
      el.removeEventListener(fieldErrorEvent, onRelay);
      el.removeEventListener("invalid", onInvalid, true);
      el.removeEventListener("focusout", onLeave);
    };
  }, []);
  // Editing takes the error away. This runs as a React handler, in the same
  // batch as the control's own onChange: a native listener would re-render
  // the field before React saw the edit, and the controlled value would
  // overwrite the first keystroke after an error.
  const edit = (e: SyntheticEvent) => {
    setRelayed("");
    if (isControl(e.target)) {
      edited.current.add(e.target);
      if (e.target.validity.valid) setChecked("");
    }
    onEdit?.();
  };
  useEffect(() => {
    if (direct || !shown) return;
    const control = wrap.current?.querySelector<HTMLElement>(
      "input:not([type=hidden]), select, textarea, [role=combobox], [role=listbox], [role=radiogroup], [contenteditable=true]",
    );
    if (!control) return;
    const before = control.getAttribute("aria-describedby");
    control.setAttribute("aria-invalid", "true");
    control.setAttribute("aria-describedby", joinIds(before ?? "", errorId)!);
    return () => {
      control.removeAttribute("aria-invalid");
      if (before === null) control.removeAttribute("aria-describedby");
      else control.setAttribute("aria-describedby", before);
    };
  }, [direct, shown, errorId]);
  const labelEl = (
    <label htmlFor={id}>
      {label}
      {marked && (
        // A natively required control is announced as required already.
        <span className="field-required" aria-hidden={native || undefined}>
          {" "}
          Required
        </span>
      )}
    </label>
  );
  return (
    <div
      className={shown ? "field field-invalid" : "field"}
      ref={wrap}
      onInput={edit}
      onChange={edit}
    >
      {longHint ? (
        // A long hint is help (HelpTip): its "?" shares the label's line.
        <div className="field-label-row" ref={labelRow}>
          {labelEl}
        </div>
      ) : (
        labelEl
      )}
      {child
        ? cloneElement(child, {
            id,
            "aria-describedby": joinIds(
              child.props["aria-describedby"],
              hint && id + "-hint",
              direct && shown && errorId,
            ),
            ...(required && !native ? { "aria-required": true } : {}),
            ...(direct && shown ? { "aria-invalid": true } : {}),
          })
        : children}
      {shown && (
        <small id={errorId} className="field-error" role="alert">
          <AlertCircle size={16} aria-hidden="true" />
          <span>{shown}</span>
        </small>
      )}
      {longHint ? (
        <HelpTip
          as="small"
          id={id + "-hint"}
          doc={helpDoc}
          label={label}
          anchor={labelRow}
        >
          {hint}
        </HelpTip>
      ) : (
        hint && <small id={id + "-hint"}>{hint}</small>
      )}
    </div>
  );
}
// tableLabel names a table's scroll region: the table's caption or label,
// else the nearest heading before it (its panel's or section's title).
function tableLabel(wrap: HTMLElement) {
  const table = wrap.querySelector("table");
  const own =
    table?.getAttribute("aria-label") ||
    table?.querySelector("caption")?.textContent;
  if (own?.trim()) return own.trim();
  const heading = "h1, h2, h3, h4, [role='heading']";
  for (let el: Element | null = wrap; el && el !== document.body;) {
    for (let s = el.previousElementSibling; s; s = s.previousElementSibling) {
      const h = s.matches(heading)
        ? s
        : Array.from(s.querySelectorAll(heading)).pop();
      if (h?.textContent?.trim()) return h.textContent.trim();
    }
    el = el.parentElement;
  }
  return "Table";
}

// TableWrap holds a table that may scroll sideways: like .table-scroll it
// is a named region in the Tab order, so the keyboard can scroll it. label
// names it; without one it takes the table's or its section's title.
// On a phone its list table restacks as cards (lib/tableCards.ts); grid
// keeps a data grid, such as a log or a wide metric table, scrolling.
// workPane makes it the working pane of a full page (lib/workpane.ts).
export function TableWrap({
  label,
  className,
  children,
  grid = false,
  workPane,
  ...rest
}: {
  label?: string;
  className?: string;
  children: ReactNode;
  grid?: boolean;
  workPane?: "fill" | "least";
} & Omit<HTMLAttributes<HTMLDivElement>, "children" | "className">) {
  const ref = useRef<HTMLDivElement>(null);
  const [derived, setDerived] = useState<string>();
  useWorkPane(ref, workPane);
  useEffect(() => {
    if (label || !ref.current) return;
    setDerived(tableLabel(ref.current));
  }, [label]);
  return (
    <div
      {...rest}
      ref={ref}
      className={className ? "table-wrap " + className : "table-wrap"}
      tabIndex={0}
      role="region"
      aria-label={label ?? derived}
      data-grid={grid || undefined}
    >
      {children}
    </div>
  );
}
// outsideBox tells whether a point lies outside a box (a click on a modal
// dialog's backdrop).
export function outsideBox(
  r: { left: number; right: number; top: number; bottom: number },
  x: number,
  y: number,
) {
  return x < r.left || x > r.right || y < r.top || y > r.bottom;
}
export function Modal({
  title,
  children,
  onClose,
  wide = false,
  medium = false,
  role,
  describedBy,
  initialFocus,
  closeOnBackdrop = role !== "alertdialog",
  unsaved,
  className = "",
  onKeyDown,
}: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  wide?: boolean;
  // medium suits pick-lists: wider than a form, and its .pick-list scrolls.
  medium?: boolean;
  // role "alertdialog" suits a question that needs an answer (ConfirmDialog).
  role?: "dialog" | "alertdialog";
  // describedBy is the id of the text that says what the dialog is about.
  describedBy?: string;
  // initialFocus takes focus when the dialog opens, instead of the first
  // control.
  initialFocus?: RefObject<HTMLElement | null>;
  // closeOnBackdrop closes the dialog on a click outside its box, after a
  // question when something in it was changed. Turn it off where closing
  // loses what cannot be seen again, such as a key that is shown once.
  closeOnBackdrop?: boolean;
  // unsaved tells whether closing would lose something, for a dialog whose
  // controls save by themselves. Without it, any change counts.
  unsaved?: (dialog: HTMLDialogElement) => boolean;
  className?: string;
  onKeyDown?: (e: KeyboardEvent<HTMLDialogElement>) => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useId();
  // changed: something in the dialog was typed, picked or dropped.
  const changed = useRef(false);
  // pressed: the press began on the backdrop, so letting go there is a
  // click on it and not the end of selecting text.
  const pressed = useRef(false);
  const [asking, setAsking] = useState(false);
  useEffect(() => {
    // Focus returns to whatever opened the dialog.
    const opener = document.activeElement as HTMLElement | null;
    ref.current?.showModal();
    initialFocus?.current?.focus();
    const d = ref.current;
    return () => {
      d?.close();
      if (opener?.isConnected) opener.focus();
    };
    // Runs once, when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <dialog
      ref={ref}
      className={
        (wide ? "modal wide" : medium ? "modal medium" : "modal") +
        (className ? " " + className : "")
      }
      role={role}
      aria-labelledby={heading}
      aria-describedby={describedBy}
      aria-modal={role === "alertdialog" ? true : undefined}
      onCancel={onClose}
      onKeyDown={onKeyDown}
      onInput={(e) => {
        // Searching a list changes nothing that could be lost.
        if (!(e.target as Element).matches('[type="search"]'))
          changed.current = true;
      }}
      onDrop={() => (changed.current = true)}
      onPointerDown={(e) => (pressed.current = onBackdrop(e))}
      onClick={(e) => {
        if (changesChoice(e.target)) changed.current = true;
        if (!closeOnBackdrop || !pressed.current || !onBackdrop(e)) return;
        pressed.current = false;
        if (document.documentElement.dataset.clickOutside === "false") return;
        if (unsaved ? unsaved(e.currentTarget) : changed.current)
          setAsking(true);
        else onClose();
      }}
    >
      <div className="modal-head">
        <h2 id={heading}>{title}</h2>
        <button
          className="icon-button"
          aria-label="Close dialog"
          onClick={onClose}
        >
          <X size={20} />
        </button>
      </div>
      {/* A dialog that fails to render keeps its title and Close button. */}
      <ErrorBoundary label={`Dialog "${title}"`} compact>
        {children}
      </ErrorBoundary>
      {asking && (
        <DiscardQuestion
          onKeep={() => setAsking(false)}
          onDiscard={() => {
            setAsking(false);
            onClose();
          }}
        />
      )}
    </dialog>
  );
}
// onBackdrop tells whether a press or click was on a dialog's backdrop. The
// backdrop belongs to the dialog element: a click on it lands outside the
// dialog's box.
function onBackdrop(e: MouseEvent<HTMLDialogElement>) {
  return (
    e.target === e.currentTarget &&
    outsideBox(e.currentTarget.getBoundingClientRect(), e.clientX, e.clientY)
  );
}
// changesChoice tells whether a click changes a choice that is made with a
// button: a switch, an option of a list or a pressed button. Those send no
// input event.
export function changesChoice(target: EventTarget | null) {
  return (
    target instanceof Element &&
    !!target.closest(
      '[role="switch"], [role="option"], [role="radio"], [role="checkbox"], [role="menuitemradio"], [aria-pressed]',
    )
  );
}
function DiscardQuestion({
  onKeep,
  onDiscard,
}: {
  onKeep: () => void;
  onDiscard: () => void;
}) {
  const keep = useRef<HTMLButtonElement>(null);
  const text = useId();
  return (
    <Modal
      title="Discard Changes?"
      role="alertdialog"
      describedBy={text}
      initialFocus={keep}
      onClose={onKeep}
    >
      <p id={text} className="confirm-body">
        What you entered in this window is not saved.
      </p>
      <div className="form-actions">
        <button type="button" ref={keep} onClick={onKeep}>
          Keep Editing
        </button>
        <button type="button" className="danger" onClick={onDiscard}>
          Discard Changes
        </button>
      </div>
    </Modal>
  );
}
// BreakableName lets a long identifier wrap after _ - . or / rather than
// mid-word.
export function BreakableName({ name }: { name: string }) {
  return (
    <>
      {name.split(/(?<=[-_./])/).map((part, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          {part}
        </Fragment>
      ))}
    </>
  );
}

/** LiveNotice offers to reload a view that changed elsewhere while it held
 * unsaved input (see useLive). */
export function LiveNotice({
  stale,
  onReload,
}: {
  stale: boolean;
  onReload: () => unknown;
}) {
  return stale ? (
    <div className="notice live-notice" role="status">
      Updated elsewhere. Reload to see the changes; your unsaved input here will
      be replaced.{" "}
      <button
        type="button"
        className="link-button"
        onClick={() => void onReload()}
      >
        Reload
      </button>
    </div>
  ) : null;
}
// ErrorBox shows an error; a refusal because an agent option is off on the
// server (such as "Restart the agent with -backups") becomes an
// explanation with Change Agent Options (AgentOptionBlock).
// An API error's request ID (message() in lib/api.ts adds it) shows under
// the message, quieter, with Copy, for a bug report or Core's log.
//
// In a form (or just before one), an error that names exactly one of the
// form's Field labels shows under that Field instead (relayTarget in
// lib/formErrors); stay keeps it here, for forms that place their errors
// themselves with useFormErrors. One that stays here out of view after a
// button was pressed is scrolled to and focused (lib/revealError).
export function ErrorBox({
  error,
  stay = false,
}: {
  error: string;
  stay?: boolean;
}) {
  const box = useRef<HTMLElement>(null);
  const [moved, setMoved] = useState("");
  const block = parseBlock(error);
  useLayoutEffect(() => {
    if (block || !error || !box.current) return;
    const field = stay ? null : relayTarget(box.current, error);
    if (!field) return revealError(box.current);
    const send = (detail: string) =>
      field.dispatchEvent(new CustomEvent(fieldErrorEvent, { detail }));
    send(splitRequestId(error).text);
    setMoved(error);
    return () => {
      send("");
      setMoved("");
    };
  }, [error, stay, !!block]);
  if (block) return <AgentOptionBlock block={block} />;
  if (!error) return null;
  // A moved error leaves a marker, so the next error is placed from here.
  if (moved === error)
    return <span hidden ref={box as RefObject<HTMLSpanElement>} />;
  const { text, requestId } = splitRequestId(error);
  return (
    <div className="error" role="alert" ref={box as RefObject<HTMLDivElement>}>
      {text}
      {requestId && <RequestId id={requestId} />}
    </div>
  );
}
function RequestId({ id }: { id: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <span className="request-id">
      <span>
        Request ID: <code className="mono">{id}</code>
      </span>
      <button
        type="button"
        className="text-button"
        aria-label={copied ? "Request ID copied" : "Copy request ID"}
        onClick={() => {
          void navigator.clipboard
            ?.writeText(id)
            .then(() => setCopied(true))
            .catch(() => {});
        }}
      >
        {copied ? "Copied" : "Copy"}
      </button>
    </span>
  );
}
export function SectionTitle({
  title,
  description,
  action,
  keepDescription,
  helpDoc,
}: {
  eyebrow: string;
  title: string;
  description: string;
  action?: ReactNode;
  // keepDescription shows a description that is data (counts), not help.
  keepDescription?: boolean;
  // helpDoc is the description's help topic (lib/help-docs).
  helpDoc?: string;
}) {
  return (
    <div className="section-title">
      <div>
        <div className="title-with-star" data-tour="page-title">
          <h1>{title}</h1>
          <PageStar />
        </div>
        {keepDescription ? (
          <p>{description}</p>
        ) : (
          <HelpTip doc={helpDoc}>{description}</HelpTip>
        )}
      </div>
      {action}
    </div>
  );
}
export function LinkButton({
  children,
  onClick,
}: {
  children: ReactNode;
  onClick: () => void;
}) {
  return (
    <button onClick={onClick}>
      {children}
      <ArrowUpRight size={16} />
    </button>
  );
}
