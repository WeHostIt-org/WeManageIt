import { useState } from "react";
import { Check, Copy } from "lucide-react";

// CopyRow shows a command with a button that copies it.
export default function CopyRow({
  label,
  text,
}: {
  label: string;
  text: string;
}) {
  const [done, setDone] = useState(false);
  return (
    <div className="copy-row">
      <span>{label}</span>
      <code>{text}</code>
      <button
        type="button"
        className="icon-button"
        aria-label={done ? "Copied" : "Copy " + label}
        onClick={() => {
          void navigator.clipboard?.writeText(text).then(() => {
            setDone(true);
            window.setTimeout(() => setDone(false), 2000);
          });
        }}
      >
        {done ? (
          <Check size={16} aria-hidden="true" />
        ) : (
          <Copy size={16} aria-hidden="true" />
        )}
      </button>
    </div>
  );
}
