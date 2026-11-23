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
 * leading icon, then busyLabel or the label. A busy button always says what
 * it is doing; only an icon-only button shows the spinner alone. */
export function busyContent(children: ReactNode, busyLabel?: ReactNode) {
  const parts = Children.toArray(children);
  const isIcon = (n: unknown) =>
    isValidElement(n) && typeof n.type !== "string";
  // An icon-only button: the spinner takes the icon's place.
  if (parts.length === 1 && isIcon(parts[0]) && busyLabel === undefined)
    return <Spinner />;
  if (busyLabel !== undefined)
    return (
      <>
        <Spinner />
        {busyLabel}
      </>
    );
  // A leading icon gives way to the spinner.
  if (parts.length > 1 && isIcon(parts[0])) parts.shift();
  return (
    <>
      <Spinner />
      {parts}
    </>
  );
}

/** Button is a <button> with a busy state: a spinner with the in-progress
 * wording (or the label), never narrower than at rest, further clicks
 * ignored, aria-busy set and focus kept. It turns busy while an async
 * onClick runs, or while busy is true. */
export function Button({
  onClick,
  busy = false,
  busyLabel,
  children,
  style,
  disabled,
  ...rest
}: ButtonProps) {
  const [running, setRunning] = useState(false);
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
    if (!isBusy && ref.current) idleWidth.current = ref.current.offsetWidth;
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
  // Never narrower than at rest; it may grow to fit the busy wording.
  const minWidth = isBusy && idleWidth.current ? idleWidth.current : undefined;
  return (
    <button
      {...rest}
      ref={ref}
      data-busy-control=""
      aria-busy={isBusy || undefined}
      // A busy button stays enabled, so it keeps focus; it ignores clicks.
      disabled={isBusy ? undefined : disabled}
      aria-disabled={isBusy && disabled ? true : rest["aria-disabled"]}
      onClick={click}
      style={minWidth ? { ...style, minWidth } : style}
    >
      {isBusy ? busyContent(children, busyLabel) : children}
    </button>
  );
}
