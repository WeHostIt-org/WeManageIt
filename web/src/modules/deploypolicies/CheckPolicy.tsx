// Check Policy: what the deploy policies would say about a Compose file, a
// Swarm stack file or a Kubernetes manifest, before anything is deployed. Nothing is changed or recorded. The stack
// editor opens it over what is in the editor.
import { useEffect, useState, type FormEvent } from "react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  checkInput,
  fileTypes,
  modeName,
  modeTone,
  outcomeWords,
  type Breach,
  type CheckResult,
  type FileType,
} from "./model";
import "./deploypolicies.css";

export function CheckResultView({ result }: { result: CheckResult }) {
  const [words, tone] = outcomeWords[result.outcome] ?? [
    result.outcome,
    "unknown",
  ];
  return (
    <div className="dp-result">
      <p>
        <Status tone={tone}>{words}</Status>{" "}
        <span className="dp-detail">
          {result.policies.length
            ? "Checked against " + result.policies.join(", ")
            : "No deploy policy covers this"}
        </span>
      </p>
      {result.violations.length > 0 && (
        <BreachList breaches={result.violations} />
      )}
      {result.notChecked.length > 0 && (
        <div role="note">
          <p>Not checked:</p>
          <ul>
            {result.notChecked.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}

export function BreachList({ breaches }: { breaches: Breach[] }) {
  return (
    <ul className="dp-breaches">
      {breaches.map((b, i) => (
        <li key={i}>
          <Status tone={modeTone(b.mode)}>{modeName(b.mode)}</Status>
          <span>{b.message}</span>
          <span className="dp-detail">
            {b.name}
            {b.fix && `. ${b.fix}`}
          </span>
        </li>
      ))}
    </ul>
  );
}

/** CheckDialog checks what the stack editor holds. */
export function CheckDialog({
  name,
  files,
  envFile,
  environmentId,
  onClose,
}: {
  name: string;
  files: string[];
  envFile?: string;
  environmentId: string;
  onClose: () => void;
}) {
  const [result, setResult] = useState<CheckResult | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let gone = false;
    api<CheckResult>("/deploy-policies/check", "POST", {
      name,
      files,
      envFile,
      environmentId,
    })
      .then((r) => !gone && setResult(r))
      .catch((e) => !gone && setError(message(e)));
    return () => {
      gone = true;
    };
    // The dialog checks what it was opened with.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <Modal title={`Check Policy: ${name || "New Stack"}`} onClose={onClose}>
      <ErrorBox error={error} />
      <div aria-live="polite">
        {result ? (
          <CheckResultView result={result} />
        ) : (
          !error && <p>Checking…</p>
        )}
      </div>
      <div className="button-row">
        <button type="button" onClick={onClose}>
          Close
        </button>
        <a className="button" href="#deploy-policies">
          Deploy Policies
        </a>
      </div>
    </Modal>
  );
}

export function CheckView({
  environments,
  policies,
}: {
  environments: Environment[];
  policies: { id: string; name: string }[];
}) {
  const [type, setType] = useState<FileType>("compose");
  const [name, setName] = useState("");
  const [namespace, setNamespace] = useState("");
  const [file, setFile] = useState("");
  const [envFile, setEnvFile] = useState("");
  const [environmentId, setEnvironment] = useState("");
  const [policyId, setPolicy] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<CheckResult | null>(null);
  const words = fileTypes[type];
  const manifest = type === "kubernetes";
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    setResult(null);
    api<CheckResult>(
      "/deploy-policies/check",
      "POST",
      checkInput({
        type,
        file,
        name,
        namespace,
        envFile,
        environmentId,
        policyId,
      }),
    )
      .then(setResult)
      .catch((x) => setError(message(x)))
      .finally(() => setBusy(false));
  };
  return (
    <Panel title="Check a File">
      <form onSubmit={submit} className="dp-check">
        <div className="dp-pair">
          <Field label="Type">
            <select
              value={type}
              onChange={(e) => {
                // A server is not a cluster, and an answer is about the
                // type it was asked for.
                setType(e.target.value as FileType);
                setEnvironment("");
                setResult(null);
                setError("");
              }}
            >
              {Object.entries(fileTypes).map(([id, t]) => (
                <option key={id} value={id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
          {manifest ? (
            <Field label="Namespace">
              <input
                value={namespace}
                placeholder="default"
                autoComplete="off"
                onChange={(e) => setNamespace(e.target.value)}
              />
            </Field>
          ) : (
            <Field label="Stack Name">
              <input
                value={name}
                autoComplete="off"
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          )}
        </div>
        <Field label={words.file} required>
          <textarea
            className="code-editor"
            required
            rows={12}
            spellCheck={false}
            value={file}
            onChange={(e) => setFile(e.target.value)}
          />
        </Field>
        {!manifest && (
          <Field label="Variables" hint="One NAME=value per line" keepHint>
            <textarea
              rows={3}
              spellCheck={false}
              autoComplete="off"
              value={envFile}
              onChange={(e) => setEnvFile(e.target.value)}
            />
          </Field>
        )}
        <div className="dp-pair">
          <Field label={words.where}>
            <select
              value={environmentId}
              onChange={(e) => setEnvironment(e.target.value)}
            >
              <option value="">{words.any}</option>
              {environments
                .filter((e) => e.kind === (manifest ? "kubernetes" : "docker"))
                .map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
            </select>
          </Field>
          <Field label="Policy">
            <select
              value={policyId}
              onChange={(e) => setPolicy(e.target.value)}
            >
              <option value="">Every Policy That Applies</option>
              {policies.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Checking…" : "Check Policy"}
          </button>
        </div>
      </form>
      <div aria-live="polite">
        {result && <CheckResultView result={result} />}
      </div>
    </Panel>
  );
}
