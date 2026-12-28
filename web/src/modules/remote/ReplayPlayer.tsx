import { useEffect, useMemo, useRef, useState } from "react";
import { useWorkPane } from "../../lib/workpane";
import { Pause, Play, SkipBack } from "lucide-react";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { readingFontSize, resolved } from "../../lib/theme";
import {
  formatTime,
  indexAt,
  markers,
  search,
  size,
  speeds,
  type Cast,
} from "./replay";

/** ReplayPlayer plays a recording in a terminal emulator that takes no
 * input: what it shows is untrusted output from a host. Links in it do
 * not open, and nothing it sends back (answers to terminal queries) goes
 * anywhere. Loaded lazily, like the live terminal. */
export default function ReplayPlayer({ cast }: { cast: Cast }) {
  const host = useRef<HTMLDivElement>(null),
    term = useRef<Terminal | null>(null),
    shown = useRef(0),
    [time, setTime] = useState(0),
    [playing, setPlaying] = useState(false),
    [speed, setSpeed] = useState<number>(1),
    [query, setQuery] = useState("");
  const marks = useMemo(() => markers(cast.events), [cast]);
  const matches = useMemo(() => search(cast.events, query), [cast, query]);

  useWorkPane(host, "fill");
  useEffect(() => {
    if (!host.current) return;
    const dark = resolved().theme === "dark";
    const t = new Terminal({
      cols: cast.header.width,
      rows: cast.header.height,
      disableStdin: true,
      cursorBlink: false,
      scrollback: 2000,
      fontFamily: '"Cascadia Code", Consolas, "DejaVu Sans Mono", monospace',
      fontSize: readingFontSize(),
      // OSC 8 links in recorded output never open.
      linkHandler: { activate: () => undefined, allowNonHttpProtocols: false },
      theme: {
        background: dark ? "#0f1215" : "#ffffff",
        foreground: dark ? "#f3f5f7" : "#172027",
        cursor: dark ? "#00cbea" : "#00788c",
      },
    });
    t.open(host.current);
    term.current = t;
    shown.current = 0;
    // The first frame shows before playing.
    seek(0);
    return () => {
      t.dispose();
      term.current = null;
    };
    // seek reads only refs and the cast.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cast]);

  // seek redraws the screen as it was at time t: from the start up to t
  // when going back, otherwise only what came after the last frame.
  function seek(to: number) {
    const t = term.current;
    if (!t) return;
    const target = indexAt(cast.events, to);
    if (target < shown.current) {
      t.reset();
      t.resize(cast.header.width, cast.header.height);
      shown.current = 0;
    }
    let out = "";
    for (let i = shown.current; i < target; i++) {
      const e = cast.events[i];
      if (e.kind === "o") out += e.data;
      else if (e.kind === "r") {
        if (out) {
          t.write(out);
          out = "";
        }
        const s = size(e.data);
        if (s) t.resize(s.cols, s.rows);
      }
    }
    if (out) t.write(out);
    shown.current = target;
    setTime(to);
  }

  useEffect(() => {
    if (!playing) return;
    let frame = 0,
      last = performance.now(),
      at = time;
    const step = (now: number) => {
      at = Math.min(cast.duration, at + ((now - last) / 1000) * speed);
      last = now;
      seek(at);
      if (at >= cast.duration) {
        setPlaying(false);
        return;
      }
      frame = requestAnimationFrame(step);
    };
    frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [playing, speed, cast]);

  const jump = (t: number) => {
    setPlaying(false);
    seek(t);
  };

  return (
    <div className="replay">
      <div
        className="terminal-host replay-screen"
        ref={host}
        aria-label="Recording replay"
        role="region"
      />
      <div className="replay-controls">
        <button
          onClick={() => {
            if (time >= cast.duration) seek(0);
            setPlaying((p) => !p);
          }}
          aria-label={playing ? "Pause" : "Play"}
        >
          {playing ? <Pause size={16} /> : <Play size={16} />}
          {playing ? "Pause" : "Play"}
        </button>
        <button onClick={() => jump(0)} aria-label="Back to Start">
          <SkipBack size={16} />
          Start
        </button>
        <label className="replay-seek">
          <span className="sr-only">Position</span>
          <input
            type="range"
            min={0}
            max={Math.max(cast.duration, 0.001)}
            step={0.1}
            value={Math.min(time, cast.duration)}
            onChange={(e) => jump(Number(e.target.value))}
            aria-valuetext={`${formatTime(time)} of ${formatTime(cast.duration)}`}
          />
        </label>
        <span className="replay-time" aria-live="off">
          {formatTime(time)} / {formatTime(cast.duration)}
        </span>
        <label>
          <span className="sr-only">Speed</span>
          <select
            value={speed}
            onChange={(e) => setSpeed(Number(e.target.value))}
          >
            {speeds.map((s) => (
              <option key={s} value={s}>
                {s}×
              </option>
            ))}
          </select>
        </label>
      </div>
      <div className="replay-side">
        <label className="replay-search">
          <span>Search Output</span>
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Command or text"
          />
        </label>
        {query.trim() && (
          <p className="muted" role="status">
            {matches.length === 0
              ? "No matches."
              : `${matches.length}${matches.length >= 200 ? "+" : ""} ${matches.length === 1 ? "match" : "matches"}`}
          </p>
        )}
        {matches.length > 0 && (
          <ol className="replay-list" aria-label="Matches">
            {matches.map((m, i) => (
              <li key={i}>
                <button onClick={() => jump(m.t + 0.01)}>
                  <span className="replay-at">{formatTime(m.t)}</span>
                  <code>{m.text}</code>
                </button>
              </li>
            ))}
          </ol>
        )}
        {marks.length > 0 && (
          <details>
            <summary>Markers ({marks.length})</summary>
            <ol className="replay-list" aria-label="Markers">
              {marks.map((m, i) => (
                <li key={i}>
                  <button onClick={() => jump(m.t + 0.01)}>
                    <span className="replay-at">{formatTime(m.t)}</span>
                    {m.label}
                  </button>
                </li>
              ))}
            </ol>
          </details>
        )}
      </div>
    </div>
  );
}
