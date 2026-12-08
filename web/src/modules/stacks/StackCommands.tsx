import { useState } from "react";
import { Button } from "../../components/Button";
import { Field } from "../../components/ui";
import {
  api,
  message,
  type Stack,
  type StackCommand,
  type StackCommandAction,
  type StackCommandDetection,
  type StackConfiguration,
} from "../../lib/api";
import { commandActions, envToText, textToEnv } from "./commands";
import { HelpTip } from "../../components/HelpTip";

// StackCommands chooses, per action, between WeManageIt's Compose behaviour
// and the Stack's own script in its working directory (mailcow's
// ./update.sh --force). Only instance administrators may save a change.
export function StackCommands({
  value,
  onChange,
  stack,
}: {
  value: StackConfiguration;
  onChange: (value: StackConfiguration) => void;
  stack?: Stack;
}) {
  const [found, setFound] = useState<StackCommandDetection | null>(null),
    [finding, setFinding] = useState(false),
    [error, setError] = useState(""),
    // The variables as typed, so a half-written line is not lost.
    [envText, setEnvText] = useState<Record<string, string>>({});
  const commands = value.commands || {};
  const set = (action: StackCommandAction, sc: StackCommand) =>
    onChange({ ...value, commands: { ...commands, [action]: sc } });
  const ready = !!(value.workingDirectory || "").trim();
  async function find() {
    if (!stack) return;
    setFinding(true);
    setError("");
    try {
      setFound(
        await api<StackCommandDetection>(
          `/stacks/${encodeURIComponent(stack.id)}/commands`,
        ),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setFinding(false);
    }
  }
  return (
    <>
      <p className="notice" role="note">
        A script runs any program on the Server, as the agent's user, with no
        input.
      </p>
      <HelpTip doc="stacks">
        A command runs without a shell in the working directory: a program such
        as ./update.sh or make, then its arguments. Environment is one KEY=value
        per line; a bao:// reference is resolved for each run and hidden in the
        output. Scripts run for the whole Stack; actions on chosen services use
        Compose.
      </HelpTip>
      {!ready && (
        <p className="muted small">
          Set the working directory first. Until then every action uses Compose.
        </p>
      )}
      {commandActions.map(({ key, label }) => {
        const sc: StackCommand = commands[key] || { mode: "compose" };
        const script = sc.mode === "script";
        return (
          <fieldset key={key} className="stack-command">
            <legend>{label}</legend>
            <Field label={`${label} Runs`}>
              <select
                value={script ? "script" : "compose"}
                disabled={!ready && !script}
                onChange={(e) =>
                  set(key, {
                    ...sc,
                    mode: e.target.value === "script" ? "script" : "compose",
                  })
                }
              >
                <option value="compose">Compose (Default)</option>
                <option value="script">Script</option>
              </select>
            </Field>
            {script && (
              <>
                <Field label="Command">
                  <input
                    className="stack-code"
                    required
                    value={sc.command || ""}
                    placeholder="./update.sh --force"
                    onChange={(e) =>
                      set(key, { ...sc, command: e.target.value })
                    }
                  />
                </Field>
                <Field label="Timeout (Minutes)">
                  <input
                    type="number"
                    min={1}
                    max={240}
                    value={sc.timeoutSeconds ? sc.timeoutSeconds / 60 : ""}
                    placeholder="30"
                    onChange={(e) =>
                      set(key, {
                        ...sc,
                        timeoutSeconds: e.target.value
                          ? Math.round(Number(e.target.value) * 60)
                          : undefined,
                      })
                    }
                  />
                </Field>
                <Field label="Environment (Optional)">
                  <textarea
                    rows={2}
                    className="stack-code"
                    value={envText[key] ?? envToText(sc.env)}
                    onChange={(e) => {
                      setEnvText({ ...envText, [key]: e.target.value });
                      set(key, { ...sc, env: textToEnv(e.target.value) });
                    }}
                  />
                </Field>
              </>
            )}
          </fieldset>
        );
      })}
      {stack && ready && (
        <div className="form-actions">
          <Button type="button" onClick={find} disabled={finding}>
            {finding ? "Finding Scripts…" : "Find Scripts"}
          </Button>
        </div>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {found && (
        <div role="status">
          {found.error ? (
            <p className="notice">{found.error}</p>
          ) : found.suggestions.length === 0 ? (
            <p className="muted small">
              No scripts found in {found.directory}.
            </p>
          ) : (
            <ul className="stack-command-suggestions">
              {found.project && (
                <li className="muted small">Recognised: {found.project}</li>
              )}
              {found.suggestions.map((s) => (
                <li key={s.action + s.command}>
                  <span>
                    {commandActions.find((a) => a.key === s.action)?.label}:{" "}
                    <code>{s.command}</code>
                  </span>
                  {s.note && (
                    <HelpTip as="small" doc="stacks">
                      {" "}
                      {s.note}
                    </HelpTip>
                  )}{" "}
                  <Button
                    type="button"
                    onClick={() =>
                      set(s.action, {
                        ...(commands[s.action] || {}),
                        mode: "script",
                        command: s.command,
                      })
                    }
                  >
                    Use
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </>
  );
}
