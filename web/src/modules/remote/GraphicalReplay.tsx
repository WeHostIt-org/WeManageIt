import { useEffect, useRef, useState } from "react";
import { Pause, Play, SkipBack } from "lucide-react";
import { Display, Parser } from "./guac-client";
import { formatTime, indexAt, speeds, type Cast } from "./replay";

/** GraphicalReplay plays the recording of an RDP or VNC session: the
 * Guacamole drawing Core kept, without clipboard text, files or sound,
 * drawn by the same display as live sessions with nothing sent anywhere.
 * Going back redraws from the start. */
export default function GraphicalReplay({ cast }: { cast: Cast }) {
  const host = useRef<HTMLDivElement>(null),
    frame = useRef<HTMLDivElement>(null),
    display = useRef<Display | null>(null),
    parser = useRef<Parser | null>(null),
    shown = useRef(0),
    [time, setTime] = useState(0),
    [playing, setPlaying] = useState(false),
    [speed, setSpeed] = useState<number>(1),
    [problem, setProblem] = useState("");

  function fresh() {
    const root = host.current,
      outer = frame.current;
    if (!root || !outer) return;
    display.current?.dispose();
    const d = new Display(root, {
      onSize: (w, h) => {
        const s = Math.min(1, outer.clientWidth / Math.max(w, 1));
        root.style.transform = `scale(${s})`;
        root.style.transformOrigin = "0 0";
        outer.style.height = Math.ceil(h * s) + "px";
      },
    });
    display.current = d;
    parser.current = new Parser((ins) => d.handle(ins));
    shown.current = 0;
  }

  function seek(to: number) {
    const target = indexAt(cast.events, to);
    if (target < shown.current || !parser.current) fresh();
    const p = parser.current;
    if (!p) return;
    try {
      for (let i = shown.current; i < target; i++) {
        const e = cast.events[i];
        if (e.kind === "o") p.push(e.data);
      }
    } catch (e) {
      setProblem(
        "Part of the recording could not be read: " + (e as Error).message,
      );
      setPlaying(false);
    }
    shown.current = target;
    setTime(to);
  }

  useEffect(() => {
    fresh();
    seek(0);
    return () => {
      display.current?.dispose();
      display.current = null;
    };
    // seek and fresh read only refs and the cast.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cast]);

  useEffect(() => {
    if (!playing) return;
    let id = 0,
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
      id = requestAnimationFrame(step);
    };
    id = requestAnimationFrame(step);
    return () => cancelAnimationFrame(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [playing, speed, cast]);

  const jump = (t: number) => {
    setPlaying(false);
    seek(t);
  };

  return (
    <div className="replay">
      <div className="graphical-frame replay-screen" ref={frame}>
        <div
          className="graphical-desktop"
          ref={host}
          role="img"
          aria-label="Desktop recording replay"
        />
      </div>
      {problem && (
        <p className="remote-warning" role="status">
          {problem}
        </p>
      )}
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
        <button onClick={() => jump(0)} aria-label="Back To Start">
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
      <p className="help-text">
        A desktop recording keeps what the screen showed. Clipboard text, files
        and sound are never recorded; typed keys are not either.
      </p>
    </div>
  );
}
