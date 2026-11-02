// A view holding unsaved input registers a leave guard; navigation that
// would unmount it goes through leave(), which asks the view first. One
// guard at a time: the view on screen (Settings today).

export type LeaveGuard = {
  /** dirty names what holds unsaved input; empty when nothing does. */
  dirty: () => string[];
  /** ask shows the view's own prompt, then calls proceed to discard and
   * go, or stay to remain. */
  ask: (names: string[], proceed: () => void, stay: () => void) => void;
};

let guard: LeaveGuard | null = null;

/** setLeaveGuard registers a guard and returns its removal. */
export function setLeaveGuard(g: LeaveGuard) {
  guard = g;
  return () => {
    if (guard === g) guard = null;
  };
}

/** leave runs proceed now when nothing is unsaved, and otherwise once the
 * person chooses to discard; stay runs if they choose to remain. */
export function leave(proceed: () => void, stay: () => void = () => {}) {
  const names = guard?.dirty() ?? [];
  if (!guard || !names.length) return proceed();
  guard.ask(names, proceed, stay);
}

/** hasUnsaved reports whether a registered guard holds unsaved input. */
export const hasUnsaved = () => (guard?.dirty().length ?? 0) > 0;
