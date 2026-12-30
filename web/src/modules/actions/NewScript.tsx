// The New Script dialog, and what a new script starts as.
import { useRef, useState } from "react";
import { Plus, TerminalSquare } from "lucide-react";
import type { Environment } from "../../lib/api";
import type { Read } from "../../lib/liststate";
import { HelpTip } from "../../components/HelpTip";
import { ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Field, Modal } from "../../components/ui";
import type { Ecosystem } from "./DependenciesTab";
import { LanguageSummary, type Language } from "./Languages";
import {
  RuntimeFields,
  type RuntimeOption,
  type RuntimeSettings,
} from "./RuntimeFields";
import type { InputSchema } from "./SchemaForm";
import type { ExplorerFolder } from "./ScriptExplorer";

// RuntimeInfo is GET /api/actions/runtime: what scripts can run in.
export type RuntimeInfo = {
  declarations: string;
  denoVersion: string;
  runtimes: RuntimeOption[];
  dialects: string[];
  ecosystems: Ecosystem[];
  workflow: string;
};
// Editing is what the editor holds: a new script, the draft, or the
// deployed version when there is no draft.
export type Editing = {
  id?: string;
  version: number;
  runtime: string;
  settings: RuntimeSettings;
  name: string;
  description: string;
  script: string;
  arguments: string;
  schema: InputSchema | null;
  // codebase is the hash of the codebase unpacked next to the script.
  codebase: string;
};

const template = `// The wmi client is already authenticated for this run.
const environments = await wmi.listEnvironments();
console.log(\`Found \${environments.length} environments\`);

// Commands run on Core; output is captured and shown in the run log.
const git = await wmi.run("git", ["--version"]);
console.log("exit code", git.code);

// Arguments merge the defaults below with values supplied at run time.
console.log("target", args.target ?? "none");
`;
export const blank: Editing = {
  version: 0,
  runtime: "deno",
  settings: {},
  name: "",
  description: "",
  script: template,
  arguments: "{}",
  schema: null,
  codebase: "",
};
export const templateOf = (runtimes: RuntimeOption[], id: string) =>
  id === "deno"
    ? template
    : (runtimes.find((r) => r.id === id)?.template ?? "");
// declared keeps a schema's inputs without marking them as read from the
// script, so a script in another language keeps them until it is ported.
export function declared(s: InputSchema | null): InputSchema | null {
  if (!s) return null;
  const properties = Object.fromEntries(
    Object.entries(s.properties ?? {}).map(([k, v]) => {
      const { ["x-wmi-inferred"]: _inferred, ...rest } = v;
      return [k, rest];
    }),
  );
  return { ...s, properties, "x-wmi-main": false };
}

// RuntimesPending stands where a dialog needs the script runtimes: loading,
// or why they could not be read with Retry, which shows it is trying again.
export function RuntimesPending({ read }: { read: Read<RuntimeInfo> }) {
  const loading = (
    <LoadingPlaceholder label="Loading script runtimes…" rows={3} columns={2} />
  );
  if (read.loading) return loading;
  return <ListState read={read} loading={loading} empty={null} />;
}

// RuntimesDialog holds a dialog's place until the runtimes are read.
export function RuntimesDialog({
  title,
  read,
  onClose,
}: {
  title: string;
  read: Read<RuntimeInfo>;
  onClose: () => void;
}) {
  return (
    <Modal title={title} onClose={onClose} wide>
      <RuntimesPending read={read} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

// RuntimeHint says how a script reaches the API and its inputs.
export function RuntimeHint({ runtime }: { runtime: string }) {
  return (
    <HelpTip doc="actions" className="muted small runtime-hint">
      <TerminalSquare size={14} aria-hidden />
      {runtime === "deno" ? (
        <span>
          Type <code>wmi.</code> for API operations;{" "}
          <code>export function main(…)</code> takes inputs and its return value
          is the result.
        </span>
      ) : (
        <span>
          WMI_API_URL, WMI_TOKEN and WMI_ARGS are set for the run; write a
          result to WMI_RESULT.
        </span>
      )}
    </HelpTip>
  );
}

// NewScript asks for what a script needs before its first line: a name,
// a folder and the language it runs in. Copying keeps the original. It opens
// at once: only the language waits for the runtimes to be read.
export default function NewScript({
  from,
  runtime,
  folders,
  folder,
  servers,
  secrets,
  languages,
  workspaceId,
  onCompare,
  onClose,
  onCreate,
}: {
  languages: Language[];
  workspaceId?: string;
  onCompare: () => void;
  from?: Editing;
  runtime: Read<RuntimeInfo>;
  folders: ExplorerFolder[] | null;
  folder: string;
  servers: Environment[];
  secrets: string[];
  onClose: () => void;
  onCreate: (e: Editing, folder: string) => void;
}) {
  const [e, setE] = useState<Editing>(
      from
        ? {
            ...from,
            id: undefined,
            version: 0,
            name: (from.name + "_copy").slice(0, 80),
          }
        : { ...blank },
    ),
    [place, setPlace] = useState(folder);
  const name = useRef<HTMLInputElement>(null);
  const runtimes = runtime.data?.runtimes ?? [];
  const ported = !!from && e.runtime !== from.runtime;
  return (
    <Modal
      title={from ? "Copy " + from.name : "New Script"}
      onClose={onClose}
      initialFocus={name}
      wide
    >
      <form
        onSubmit={(ev) => {
          ev.preventDefault();
          onCreate(e, place);
        }}
      >
        <div className="form-grid">
          <Field label="Name" hint="Other scripts import it by this name.">
            <input
              ref={name}
              value={e.name}
              maxLength={80}
              required
              onChange={(ev) => setE({ ...e, name: ev.target.value })}
            />
          </Field>
          {folders && (
            <Field label="Folder">
              <select
                value={place}
                onChange={(ev) => setPlace(ev.target.value)}
              >
                <option value="">No folder</option>
                {folders.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </div>
        <Field label="Description">
          <input
            value={e.description}
            maxLength={500}
            onChange={(ev) => setE({ ...e, description: ev.target.value })}
          />
        </Field>
        {runtime.data ? (
          <>
            <RuntimeFields
              runtime={e.runtime}
              runtimes={runtimes}
              dialects={runtime.data.dialects}
              settings={e.settings}
              workspaceId={workspaceId}
              servers={servers}
              secrets={secrets}
              onRuntime={(id) =>
                setE((d) => ({
                  ...d,
                  runtime: id,
                  // A copy in its own language keeps the code; another language
                  // starts from that language's template.
                  script:
                    from && id === from.runtime
                      ? from.script
                      : templateOf(runtimes, id),
                  schema: from
                    ? id === from.runtime
                      ? from.schema
                      : declared(from.schema)
                    : d.schema,
                }))
              }
              onSettings={(settings) => setE((d) => ({ ...d, settings }))}
            />
            <RuntimeHint runtime={e.runtime} />
            <LanguageSummary
              language={languages.find((l) => l.id === e.runtime)}
            />
            {languages.length > 0 && (
              <button type="button" onClick={onCompare}>
                Compare Languages
              </button>
            )}
          </>
        ) : (
          <RuntimesPending read={runtime} />
        )}
        {from && (
          <p className="notice">
            {ported
              ? `The copy starts from the ${runtimes.find((r) => r.id === e.runtime)?.label ?? e.runtime} template, with the same inputs and default arguments. Code is not converted: port it from ${from.name}, which stays unchanged.`
              : `The copy has the same code, inputs and settings. ${from.name} stays unchanged.`}
          </p>
        )}
        {runtime.data && (
          <HelpTip doc="actions" className="muted small">
            Nothing is saved until you save or test the script; saving makes
            version 1.
          </HelpTip>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={!runtime.data || !e.name.trim()}
          >
            <Plus size={16} />
            {from ? "Create Copy" : "Create Script"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
