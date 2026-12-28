import { useState, type FormEvent } from "react";
import { Copy } from "lucide-react";
import { Field, Modal, TableWrap } from "../../components/ui";
import { Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";

// Language is a row of GET /api/actions/languages: what a runtime does in
// WeManageIt, with the tests behind it.
export type Language = {
  id: string;
  label: string;
  kind: string;
  runs: string;
  version: string;
  available: boolean;
  reason?: string;
  editor: string;
  typeChecks: boolean;
  inputs: boolean;
  packages: string;
  sharedModules: boolean;
  workflows: boolean;
  workers: number;
  evidence: { test: string; proves: string; conditional?: boolean }[];
};

const yes = (v: boolean, what: string) => (v ? what : "No");

// LanguageSummary is the capability card beside the runtime choice.
export function LanguageSummary({ language }: { language?: Language }) {
  if (!language) return null;
  return (
    <div className="language-summary" aria-label={language.label + " support"}>
      <p>
        {language.available ? (
          <Status tone="good">Can run now</Status>
        ) : (
          <Status tone="warn">{language.reason ?? "Cannot run yet"}</Status>
        )}{" "}
        <span className="muted">{language.runs}.</span>
      </p>
      <dl className="language-facts">
        <div>
          <dt>Version</dt>
          <dd>{language.version || "Unknown"}</dd>
        </div>
        <div>
          <dt>Inputs</dt>
          <dd>{yes(language.inputs, "Read from the script")}</dd>
        </div>
        <div>
          <dt>Packages</dt>
          <dd>{language.packages || "None"}</dd>
        </div>
        <div>
          <dt>Editor</dt>
          <dd>
            {language.typeChecks
              ? "Type checking and API completion"
              : "Syntax highlighting only"}
          </dd>
        </div>
      </dl>
    </div>
  );
}

// LanguageMatrix lists every runtime's real capabilities and evidence, so
// syntax highlighting is never mistaken for support.
export function LanguageMatrix({
  languages,
  onClose,
}: {
  languages: Language[];
  onClose: () => void;
}) {
  return (
    <Modal title="Language Support" onClose={onClose} wide>
      <HelpTip doc="actions" className="muted">
        Read from the runtimes WeManageIt ships and the workers connected now.
        Conditional checks run only where the test suite has that interpreter.
      </HelpTip>
      <TableWrap>
        <table className="language-matrix" data-grid>
          <caption className="sr-only">
            What each Action language supports
          </caption>
          <thead>
            <tr>
              <th scope="col">Language</th>
              <th scope="col">Runs</th>
              <th scope="col">Inputs</th>
              <th scope="col">Packages</th>
              <th scope="col">Shared Modules</th>
              <th scope="col">Workflows</th>
              <th scope="col">Workers</th>
              <th scope="col">Evidence</th>
            </tr>
          </thead>
          <tbody>
            {languages.map((l) => (
              <tr key={l.id}>
                <th scope="row">
                  <div className="language-name">
                    <strong>{l.label}</strong>
                    <small>{l.version || "Unknown version"}</small>
                    {!l.available && (
                      <Status tone="warn">
                        {l.reason ?? "Cannot run yet"}
                      </Status>
                    )}
                  </div>
                </th>
                <td>{l.runs}</td>
                <td>{yes(l.inputs, "Inferred")}</td>
                <td>{l.packages || "None"}</td>
                <td>{l.sharedModules ? "Yes" : "No"}</td>
                <td>{l.workflows ? "Yes" : "No"}</td>
                <td>{l.workers}</td>
                <td>
                  {l.evidence.length === 0 ? (
                    <span className="muted">
                      Template and pinned image only
                    </span>
                  ) : (
                    <ul className="language-evidence">
                      {l.evidence.map((e) => (
                        <li key={e.test + e.proves}>
                          {e.proves} <code>{e.test}</code>
                          {e.conditional && (
                            <span className="muted"> (conditional)</span>
                          )}
                        </li>
                      ))}
                    </ul>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Modal>
  );
}

// CopyLanguage starts a new Action in another language from an existing
// one: the original keeps running, unchanged; the copy keeps the name,
// description, inputs and default arguments, and starts from the new
// language's template, because code is not converted automatically.
export function CopyLanguage({
  name,
  current,
  languages,
  onCopy,
  onClose,
}: {
  name: string;
  current: string;
  languages: Language[];
  onCopy: (runtime: string) => void;
  onClose: () => void;
}) {
  const choices = languages.filter((l) => l.id !== current);
  const [runtime, setRuntime] = useState(
    choices.find((l) => l.available)?.id ?? choices[0]?.id ?? "",
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (runtime) onCopy(runtime);
  };
  return (
    <Modal title={`Copy ${name} in Another Language`} onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          {name} keeps its language and keeps running. The copy starts from the
          new language&apos;s template, with the same inputs: port the script
          and test it before deploying.
        </p>
        <Field label="Language for the copy">
          <select value={runtime} onChange={(e) => setRuntime(e.target.value)}>
            {choices.map((l) => (
              <option key={l.id} value={l.id}>
                {l.label}
                {l.available ? "" : ` (${l.reason ?? "cannot run yet"})`}
              </option>
            ))}
          </select>
        </Field>
        <LanguageSummary language={choices.find((l) => l.id === runtime)} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={!runtime}>
            <Copy size={16} aria-hidden="true" />
            Create the Copy
          </button>
        </div>
      </form>
    </Modal>
  );
}
