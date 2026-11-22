import {
  useEffect,
  useRef,
  useId,
  isValidElement,
  cloneElement,
  Fragment,
  type ReactNode,
  type ReactElement,
} from "react";
import { X, ArrowUpRight, Layers3 } from "lucide-react";
import ErrorBoundary from "./ErrorBoundary";
import { AgentOptionBlock } from "./AgentOptionBlock";
import { parseBlock } from "../modules/agents/agentOptions";
export function Brand() {
  return (
    <div className="brand">
      <span>
        We<span className="brand-manage">Manage</span>
        <span className="brand-it">It</span>
      </span>
    </div>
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
export function Empty({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="empty">
      <div className="empty-icon">
        <Layers3 size={28} />
      </div>
      <h3>{title}</h3>
      <p>{children}</p>
      {action}
    </div>
  );
}
export function Field({
  label,
  children,
  hint,
}: {
  label: string;
  children: ReactNode;
  hint?: string;
}) {
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {isValidElement(children)
        ? cloneElement(
            children as ReactElement<{
              id?: string;
              "aria-describedby"?: string;
            }>,
            { id, "aria-describedby": hint ? id + "-hint" : undefined },
          )
        : children}
      {hint && <small id={id + "-hint"}>{hint}</small>}
    </div>
  );
}
export function Modal({
  title,
  children,
  onClose,
  wide = false,
  medium = false,
}: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  wide?: boolean;
  // medium suits pick-lists: wider than a form, and its .pick-list scrolls.
  medium?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useId();
  useEffect(() => {
    // Focus returns to whatever opened the dialog.
    const opener = document.activeElement as HTMLElement | null;
    ref.current?.showModal();
    const d = ref.current;
    return () => {
      d?.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      className={wide ? "modal wide" : medium ? "modal medium" : "modal"}
      aria-labelledby={heading}
      onCancel={onClose}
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
export function ErrorBox({ error }: { error: string }) {
  const block = parseBlock(error);
  if (block) return <AgentOptionBlock block={block} />;
  return error ? (
    <div className="error" role="alert">
      {error}
    </div>
  ) : null;
}
export function SectionTitle({
  title,
  description,
  action,
}: {
  eyebrow: string;
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="section-title">
      <div>
        <h1>{title}</h1>
        <p>{description}</p>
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
