import {
  Children,
  isValidElement,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type MouseEvent,
  type ReactNode,
} from "react";

/** Spinner is the app's one in-progress mark: a small ring in the current
 * text colour. With reduced motion it stays still. */
export function Spinner({ className = "" }: { className?: string }) {
  return <span className={"spinner " + className} aria-hidden="true" />;
}

type ButtonProps = Omit<ButtonHTMLAttributes<HTMLButtonElement>, "onClick"> & {
  /** An onClick that returns a promise shows the busy state until it
   * settles. */
  onClick?: (e: MouseEvent<HTMLButtonElement>) => unknown;
  /** busy shows the busy state for work the caller tracks itself. */
  busy?: boolean;
  /** busyLabel replaces the label while busy, such as "Deploying…". */
  busyLabel?: ReactNode;
};

const isPromise = (v: unknown): v is PromiseLike<unknown> =>
  !!v && typeof (v as PromiseLike<unknown>).then === "function";

/** busyContent is what a busy button shows: the spinner in place of a
 * leading icon, then busyLabel or the label. */
export function busyContent(children: ReactNode, busyLabel?: ReactNode) {
  if (busyLabel !== undefined)
    return (
      <>
        <Spinner />
        {busyLabel}
      </>
    );
  const parts = Children.toArray(children);
  // A leading icon (an element that is not plain markup) gives way to it.
  if (
    parts.length > 1 &&
    isValidElement(parts[0]) &&
    typeof parts[0].type !== "string"
  )
    parts.shift();
  return (
    <>
      <Spinner />
      {parts}
    </>
  );
}

/** How a busy Button shows itself at its idle width: the in-progress
 * wording, else the label with the spinner for its icon, else the spinner
 * over the unseen label. The first that fits is used. */
export type BusyMode = "label" | "keep" | "overlay";
const nextMode: Record<BusyMode, BusyMode> = {
  label: "keep",
  keep: "overlay",
  overlay: "overlay",
};

/** busyView is what a busy button shows in a mode. */
export function busyView(
  mode: BusyMode,
  children: ReactNode,
  busyLabel?: ReactNode,
) {
  if (mode === "label") return busyContent(children, busyLabel);
  if (mode === "keep") return busyContent(children);
  return (
    <>
      {children}
      <Spinner />
    </>
  );
}

/** Button is a <button> with a busy state: a spinner (with the in-progress
 * wording where it fits), the exact width kept, further clicks ignored,
 * aria-busy set and focus kept. It turns busy while an async onClick runs,
 * or while busy is true. */
export function Button({
  onClick,
  busy = false,
  busyLabel,
  children,
  className,
  style,
  disabled,
  ...rest
}: ButtonProps) {
  const [running, setRunning] = useState(false);
  const [mode, setMode] = useState<BusyMode>("label");
  const ref = useRef<HTMLButtonElement>(null);
  const idleWidth = useRef(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const isBusy = busy || running;
  useLayoutEffect(() => {
    const b = ref.current;
    if (!b) return;
    if (!isBusy) {
      idleWidth.current = b.offsetWidth;
      if (mode !== "label") setMode("label");
      return;
    }
    // Before paint: step down until the busy content fits the idle width.
    if (!idleWidth.current || mode === "overlay") return;
    const fixed = b.style.width;
    b.style.width = "max-content";
    const need = b.offsetWidth;
    b.style.width = fixed;
    if (need > idleWidth.current + 0.5) setMode(nextMode[mode]);
  });
  const click = (e: MouseEvent<HTMLButtonElement>) => {
    if (isBusy) {
      e.preventDefault();
      return;
    }
    const result = onClick?.(e);
    if (isPromise(result)) {
      if (ref.current) idleWidth.current = ref.current.offsetWidth;
      setRunning(true);
      const done = () => {
        if (mounted.current) setRunning(false);
      };
      result.then(done, done);
    }
  };
  const width = isBusy && idleWidth.current ? idleWidth.current : undefined;
  return (
    <button
      {...rest}
      ref={ref}
      className={
        [className, isBusy && mode === "overlay" && "busy-overlay"]
          .filter(Boolean)
          .join(" ") || undefined
      }
      data-busy-control=""
      aria-busy={isBusy || undefined}
      // A busy button stays enabled, so it keeps focus; it ignores clicks.
      disabled={isBusy ? undefined : disabled}
      aria-disabled={isBusy && disabled ? true : rest["aria-disabled"]}
      onClick={click}
      style={width ? { ...style, width } : style}
    >
      {isBusy ? busyView(mode, children, busyLabel) : children}
    </button>
  );
}
