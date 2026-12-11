// CodeField is Monaco for a query: the language's highlighting, completion
// and function help, the server's check of the query marked as you type,
// Format Query, and Shift+Enter (and Ctrl/Cmd+Enter) to run. Loaded lazily,
// so Monaco stays out of the Observe pages until someone writes code.
import { useEffect, useState, type KeyboardEvent } from "react";
import { AlignLeft } from "lucide-react";
import CodeEditor from "../../actions/CodeEditor";
import { checkQuery, loadHelp, registerLanguages, sources } from "./languages";

registerLanguages();

export type Completions = {
  metrics?: string[];
  labels?: string[];
  values?: Record<string, string[]>;
};

type Problem = { message: string; start: number; end: number };

const checked = new Set(["promql", "logql", "traceql"]);

export default function CodeField({
  value,
  onChange,
  language,
  label,
  onRun,
  completions,
  readOnly,
}: {
  value: string;
  onChange: (v: string) => void;
  language: string;
  label: string;
  onRun?: () => void;
  completions?: Completions;
  readOnly?: boolean;
}) {
  // The editor in use feeds its language's completion.
  const feed = () => {
    const s = sources[language];
    if (!s || !completions) return;
    s.metrics = completions.metrics ?? s.metrics;
    s.labels = completions.labels ?? s.labels;
    s.values = { ...s.values, ...(completions.values ?? {}) };
  };
  useEffect(feed, [language, completions]);
  useEffect(() => {
    if (checked.has(language)) void loadHelp(language);
  }, [language]);
  // The query is checked half a second after typing stops.
  const [problem, setProblem] = useState<Problem | null>(null);
  const [formatNote, setFormatNote] = useState("");
  useEffect(() => {
    if (!checked.has(language) || readOnly || !value.trim()) {
      setProblem(null);
      return;
    }
    let live = true;
    const t = window.setTimeout(() => {
      checkQuery(language, value, false)
        .then((r) => live && setProblem(r.valid ? null : (r.problem ?? null)))
        .catch(() => {
          /* A failed check leaves the query unmarked. */
        });
    }, 500);
    return () => {
      window.clearTimeout(t);
      live = false;
    };
  }, [value, language, readOnly]);
  const format = () => {
    setFormatNote("");
    checkQuery(language, value, true)
      .then((r) => {
        if (!r.valid) {
          setProblem(r.problem ?? null);
          setFormatNote("Fix the problem first, then format.");
        } else if (r.formatted && r.formatted !== value) {
          onChange(r.formatted);
          setFormatNote("Query formatted.");
        } else setFormatNote("The query is already in its standard layout.");
      })
      .catch(() => setFormatNote("The query could not be formatted."));
  };
  const key = (e: KeyboardEvent) => {
    if (e.key === "Enter" && e.shiftKey && onRun) {
      e.preventDefault();
      e.stopPropagation();
      onRun();
    }
  };
  return (
    <div className="ox-code-field">
      <div
        className="ox-code"
        onKeyDownCapture={key}
        onFocusCapture={feed}
        data-language={language}
      >
        <CodeEditor
          value={value}
          onChange={onChange}
          declarations=""
          label={label}
          language={language}
          readOnly={readOnly}
          shortcuts={{ run: onRun }}
          problems={problem ? [problem] : []}
        />
      </div>
      {checked.has(language) && !readOnly && (
        <div className="ox-code-status">
          <p className="ox-small" aria-live="polite">
            {problem ? (
              <span className="ox-field-error">
                Problem at character {problem.start + 1}: {problem.message}
              </span>
            ) : (
              formatNote
            )}
          </p>
          <button
            type="button"
            className="ox-small"
            onClick={format}
            disabled={!value.trim()}
          >
            <AlignLeft size={14} aria-hidden="true" /> Format Query
          </button>
        </div>
      )}
    </div>
  );
}
