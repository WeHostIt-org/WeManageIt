import { useCallback, useEffect, useRef, useState } from "react";

// useFullScreen fills the window with one part of a page, and the screen
// with the window where the browser can. The whole document goes full
// screen, not only that part, so that dialogs and menus drawn elsewhere in
// the page still show. The part itself covers the window with the
// "full-screen" class while on is true.
export function useFullScreen(): [on: boolean, toggle: () => void] {
  const [on, setOn] = useState(false);
  // native: the browser went full screen for this.
  const native = useRef(false);

  const leave = useCallback(() => {
    setOn(false);
    if (native.current && document.fullscreenElement)
      void document.exitFullscreen().catch(() => {});
    native.current = false;
  }, []);

  useEffect(() => {
    if (!on) return;
    document.documentElement.classList.add("has-full-screen");
    // Escape and F11 leave it in the browser's own way.
    const changed = () => {
      if (native.current && !document.fullscreenElement) leave();
    };
    document.addEventListener("fullscreenchange", changed);
    return () => {
      document.documentElement.classList.remove("has-full-screen");
      document.removeEventListener("fullscreenchange", changed);
    };
  }, [on, leave]);
  // Leaving the page leaves full screen.
  useEffect(() => leave, [leave]);

  const toggle = useCallback(() => {
    if (on) return leave();
    setOn(true);
    // A phone's browser may not have it, or refuse: the part then fills
    // the window only.
    const request = document.documentElement.requestFullscreen?.();
    if (request)
      void request.then(
        () => {
          native.current = true;
        },
        () => {},
      );
  }, [on, leave]);
  return [on, toggle];
}
