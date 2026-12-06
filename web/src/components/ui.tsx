import {
  useEffect,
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
  type RefObject,
} from "react";
import {
  X,
  ArrowUpRight,
  Layers3,
  AlertTriangle,
  Ban,
  CheckCircle2,
  Plus,
} from "lucide-react";
import ErrorBoundary from "./ErrorBoundary";
import { AgentOptionBlock } from "./AgentOptionBlock";
import { parseBlock } from "../modules/agents/agentOptions";
import { splitRequestId } from "../lib/api";
import { isStandalone, productParts, useEdition } from "../lib/edition";
/** Brand is the wordmark: WeManageIt, or a standalone app's own name
 * (lib/edition) with a quiet line saying it is part of WeManageIt. */
export function Brand({ home = false }: { home?: boolean }) {
  const edition = useEdition();
  if (!isStandalone(edition)) {
    const mark = (
      <span>
        We<span className="brand-manage">Manage</span>
        <span className="brand-it">It</span>
      </span>
    );
    // home makes the wordmark the link to the start page.
    return home ? (
      <a className="brand" href="/" aria-label="WeManageIt home">
        {mark}
      </a>
    ) : (
      <div className="brand">{mark}</div>
    );
  }
  const [we, middle, it] = productParts(edition.product);
  // The pixel wordmark is sized for ten glyphs; longer names step down.
  const wide = edition.product.length > 10;
  const Tag = home ? "a" : "div";
  return (
    <Tag
      className={"brand" + (wide ? " brand-wide" : "")}
      {...(home ? { href: "/", "aria-label": edition.product + " home" } : {})}
    >
      <span>
        {we}
        <span className="brand-manage">{middle}</span>
        <span className="brand-it">{it}</span>
        <small className="brand-family">Part Of {edition.family}</small>
      </span>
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
export function Field({
  label,
  children,
  hint,
  required,
  keepHint,
}: {
  label: string;
  children: ReactNode;
  hint?: string;
  required?: boolean;
  keepHint?: boolean;
}) {
  const id = useId();
  const native =
    isValidElement(children) &&
    !!(children.props as { required?: unknown }).required;
  const marked =
    (required ?? native) && !/[(,]\s*(required|optional)\)/i.test(label);
  return (
    <div className="field">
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
      {isValidElement(children)
        ? cloneElement(
            children as ReactElement<{
              id?: string;
              "aria-describedby"?: string;
              "aria-required"?: boolean;
            }>,
            {
              id,
              "aria-describedby": hint ? id + "-hint" : undefined,
              ...(required && !native ? { "aria-required": true } : {}),
            },
          )
        : children}
      {hint && (
        <small
          id={id + "-hint"}
          className={
            !keepHint && hint.trim().split(/\s+/).length >= 8
              ? "help-text"
              : undefined
          }
        >
          {hint}
        </small>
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
export function TableWrap({
  label,
  className,
  children,
  ...rest
}: {
  label?: string;
  className?: string;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLDivElement>, "children" | "className">) {
  const ref = useRef<HTMLDivElement>(null);
  const [derived, setDerived] = useState<string>();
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
  closeOnBackdrop = false,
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
  // closeOnBackdrop closes the dialog on a click outside its box.
  closeOnBackdrop?: boolean;
  onKeyDown?: (e: KeyboardEvent<HTMLDialogElement>) => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useId();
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
      className={wide ? "modal wide" : medium ? "modal medium" : "modal"}
      role={role}
      aria-labelledby={heading}
      aria-describedby={describedBy}
      aria-modal={role === "alertdialog" ? true : undefined}
      onCancel={onClose}
      onKeyDown={onKeyDown}
      onClick={
        closeOnBackdrop
          ? (e) => {
              // The backdrop belongs to the dialog element: a click on it
              // lands outside the dialog's box.
              if (
                e.target === e.currentTarget &&
                outsideBox(
                  e.currentTarget.getBoundingClientRect(),
                  e.clientX,
                  e.clientY,
                )
              )
                onClose();
            }
          : undefined
      }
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
    </dialog>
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
export function ErrorBox({ error }: { error: string }) {
  const block = parseBlock(error);
  if (block) return <AgentOptionBlock block={block} />;
  if (!error) return null;
  const { text, requestId } = splitRequestId(error);
  return (
    <div className="error" role="alert">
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
}: {
  eyebrow: string;
  title: string;
  description: string;
  action?: ReactNode;
  // keepDescription shows a description that is data (counts), not help.
  keepDescription?: boolean;
}) {
  return (
    <div className="section-title">
      <div>
        <h1>{title}</h1>
        <p className={keepDescription ? undefined : "help-text"}>
          {description}
        </p>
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
