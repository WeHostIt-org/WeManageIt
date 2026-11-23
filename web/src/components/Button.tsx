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

/** Button is a <button> with a busy state: a spinner before the label, the
 * width kept, further clicks ignored and aria-busy set. It turns busy while
 * an async onClick runs, or while busy is true. */
export function Button({
  onClick,
  busy = false,
  busyLabel,
  children,
  className,
  style,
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
  return (
    <button
      {...rest}
      ref={ref}
      className={className}
      data-busy-control=""
      aria-busy={isBusy || undefined}
      onClick={click}
      style={
        isBusy && idleWidth.current
          ? { ...style, minWidth: idleWidth.current }
          : style
      }
    >
      {isBusy ? busyContent(children, busyLabel) : children}
    </button>
  );
}
