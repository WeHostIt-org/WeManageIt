// CodeField is Monaco for a query: the language's highlighting and
// completion, Shift+Enter (and Ctrl/Cmd+Enter) runs. Loaded lazily, so
// Monaco stays out of the Observe pages until someone writes code.
import { useEffect, type KeyboardEvent } from "react";
import CodeEditor from "../../actions/CodeEditor";
import { registerLanguages, sources } from "./languages";

registerLanguages();

export type Completions = {
  metrics?: string[];
  labels?: string[];
  values?: Record<string, string[]>;
};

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
  const key = (e: KeyboardEvent) => {
    if (e.key === "Enter" && e.shiftKey && onRun) {
      e.preventDefault();
      e.stopPropagation();
      onRun();
    }
  };
  return (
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
      />
    </div>
  );
}
