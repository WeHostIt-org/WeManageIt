// The script editor (modules/actions/CodeEditor) for a Stack's .env
// contents: keys, values, quoted text, comments and OpenBao references in
// their own colours. Loaded when the form needs it, so the editor stays out
// of the page's own bundle.
import { useEffect, useRef } from "react";
import * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import CodeEditor from "../actions/CodeEditor";
import { dotenv } from "./dotenv";

if (!monaco.languages.getLanguages().some((l) => l.id === "dotenv")) {
  monaco.languages.register({ id: "dotenv" });
  monaco.languages.setLanguageConfiguration("dotenv", {
    comments: { lineComment: "#" },
  });
  monaco.languages.setMonarchTokensProvider(
    "dotenv",
    dotenv as monaco.languages.IMonarchLanguage,
  );
}

export default function EnvEditor({
  id,
  value,
  onChange,
  label,
  disabled = false,
  "aria-describedby": describedBy,
}: {
  /** id and aria-describedby come from the Field around it. */
  id?: string;
  value: string;
  onChange: (value: string) => void;
  label: string;
  disabled?: boolean;
  "aria-describedby"?: string;
}) {
  const host = useRef<HTMLDivElement>(null);
  // The Field's label and hint belong to the editor's own input.
  useEffect(() => {
    const input = host.current?.querySelector<HTMLElement>(
      "textarea.inputarea, .native-edit-context",
    );
    if (!input) return;
    if (id) input.id = id;
    if (describedBy) input.setAttribute("aria-describedby", describedBy);
  }, [id, describedBy]);
  return (
    <div
      className="stack-env-editor"
      ref={host}
      // Tab goes on to the next field, as in the box this replaces: the
      // editor, which would indent, never sees it.
      onKeyDownCapture={(e) => {
        if (e.key === "Tab") e.stopPropagation();
      }}
    >
      <CodeEditor
        value={value}
        onChange={onChange}
        declarations=""
        label={label}
        language="dotenv"
        readOnly={disabled}
        options={{
          // Nothing is offered from what is typed: values are often secret.
          quickSuggestions: false,
          wordBasedSuggestions: "off",
          lineNumbersMinChars: 3,
          folding: false,
          placeholder: "APP_TAG=stable\nAPP_PORT=8080",
          scrollbar: { alwaysConsumeMouseWheel: false },
        }}
      />
    </div>
  );
}
