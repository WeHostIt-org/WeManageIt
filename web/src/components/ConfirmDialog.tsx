import {
  useEffect,
  useId,
  useRef,
  useSyncExternalStore,
  type KeyboardEvent,
} from "react";
import { targetScope, type Target } from "../lib/target";
import { Modal } from "./ui";

// ConfirmDialog asks before an action, in place of the browser's
// confirm(): `if (!(await confirmAction({ title, confirmLabel }))) return;`.
// ConfirmHost, mounted once near the app root, shows one question at a
// time; the promise resolves true on the confirm button and false on
// Cancel, Close, Escape or a click on the backdrop. Focus starts on Cancel,
// Tab stays inside, and focus returns to the control that asked.

export type ConfirmOptions = {
  /** title names the thing, Title Case: `Remove Host “db-02”?` */
  title: string;
  /** body states the consequence in one sentence, where it is known. */
  body?: string;
  /** target adds a line that says how many things are affected and where. */
  target?: Target;
  /** confirmLabel names the action, Title Case: "Remove Host", never "OK". */
  confirmLabel: string;
  /** danger marks a destructive action with the danger button. */
  danger?: boolean;
};

type Pending = ConfirmOptions & {
  id: number;
  resolve: (ok: boolean) => void;
};

/** createConfirmQueue holds the questions waiting for an answer, first
 * asked first shown. */
export function createConfirmQueue() {
  let queue: Pending[] = [];
  let next = 0;
  const listeners = new Set<() => void>();
  const emit = () => listeners.forEach((l) => l());
  return {
    ask(o: ConfirmOptions) {
      return new Promise<boolean>((resolve) => {
        queue = [...queue, { ...o, id: ++next, resolve }];
        emit();
      });
    },
    current: (): Pending | null => queue[0] ?? null,
    /** answer settles the question shown and moves on to the next. */
    answer(ok: boolean) {
      const [first, ...rest] = queue;
      if (!first) return;
      queue = rest;
      first.resolve(ok);
      emit();
    },
    subscribe(l: () => void) {
      listeners.add(l);
      return () => {
        listeners.delete(l);
      };
    },
  };
}

const queue = createConfirmQueue();
let hosts = 0;

/** confirmAction asks a question and resolves true when it is confirmed.
 * Without a ConfirmHost on the page it falls back to the browser's
 * confirm(). */
export function confirmAction(o: ConfirmOptions): Promise<boolean> {
  if (!hosts)
    return Promise.resolve(
      window.confirm(
        [o.title, o.target && targetScope(o.target), o.body]
          .filter(Boolean)
          .join("\n\n"),
      ),
    );
  return queue.ask(o);
}

/** trapTab returns the index focus moves to on Tab (or Shift+Tab) from
 * index among count focusable controls, wrapping at either end; -1 when
 * there are none. */
export function trapTab(index: number, count: number, back: boolean) {
  if (count <= 0) return -1;
  if (index < 0) return back ? count - 1 : 0;
  return (index + (back ? count - 1 : 1)) % count;
}

const focusable =
  'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** keepTabWithin keeps Tab and Shift+Tab among root's focusable controls,
 * wrapping at either end: a dialog, or the open navigation drawer. Other
 * keys pass through. */
export function keepTabWithin(
  root: ParentNode,
  e: { key: string; shiftKey: boolean; preventDefault: () => void },
  active: Element | null = document.activeElement,
) {
  if (e.key !== "Tab") return;
  const list = Array.from(root.querySelectorAll<HTMLElement>(focusable));
  const next = trapTab(
    list.indexOf(active as HTMLElement),
    list.length,
    e.shiftKey,
  );
  if (next < 0) return;
  e.preventDefault();
  list[next].focus();
}

/** TargetScope is the line of a destructive dialog that names how much is
 * affected and where: "Affects 3 containers on edge." */
export function TargetScope({ target }: { target: Target }) {
  const scope = targetScope(target);
  return scope ? <p className="confirm-target">{scope}</p> : null;
}

/** ConfirmView is the dialog for one question. */
export function ConfirmView({
  title,
  body,
  target,
  confirmLabel,
  danger = false,
  onAnswer,
}: ConfirmOptions & { onAnswer: (ok: boolean) => void }) {
  const describedBy = useId();
  const scoped = !!target && !!targetScope(target);
  const cancel = useRef<HTMLButtonElement>(null);
  const keys = (e: KeyboardEvent<HTMLDialogElement>) =>
    keepTabWithin(e.currentTarget, e);
  return (
    <Modal
      title={title}
      role="alertdialog"
      describedBy={body || scoped ? describedBy : undefined}
      initialFocus={cancel}
      closeOnBackdrop
      onKeyDown={keys}
      onClose={() => onAnswer(false)}
    >
      {scoped ? (
        <div id={describedBy}>
          <TargetScope target={target} />
          {body && <p className="confirm-body">{body}</p>}
        </div>
      ) : (
        body && (
          <p id={describedBy} className="confirm-body">
            {body}
          </p>
        )
      )}
      <div className="form-actions">
        <button type="button" ref={cancel} onClick={() => onAnswer(false)}>
          Cancel
        </button>
        <button
          type="button"
          className={danger ? "danger" : "primary"}
          onClick={() => onAnswer(true)}
        >
          {confirmLabel}
        </button>
      </div>
    </Modal>
  );
}

/** ConfirmHost shows the questions confirmAction asks. Mount it once. */
export function ConfirmHost() {
  const pending = useSyncExternalStore(
    queue.subscribe,
    queue.current,
    () => null,
  );
  // Counted while mounted, so confirmAction knows a host will answer.
  useEffect(() => {
    hosts++;
    return () => {
      hosts--;
    };
  }, []);
  if (!pending) return null;
  return (
    <ConfirmView
      // A new question is a new dialog, so focus starts on its Cancel.
      key={pending.id}
      title={pending.title}
      body={pending.body}
      target={pending.target}
      confirmLabel={pending.confirmLabel}
      danger={pending.danger}
      onAnswer={queue.answer}
    />
  );
}
