import { useEffect, useState, type FormEvent } from "react";
import { ErrorBox, Field } from "../../components/ui";
import { api, message } from "../../lib/api";
import { hostLines, parseHosts, type TokenHost } from "./hosts";

type Settings = { tokenHosts: TokenHost[]; version: number };

// SignInHosts lists where a registry's credentials may be sent besides its
// own host: the registry itself says where to sign in, so it is not trusted
// to pick any host.
export default function SignInHosts() {
  const [settings, setSettings] = useState<Settings | null>(null),
    [text, setText] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  const show = (s: Settings) => {
    setSettings(s);
    setText(hostLines(s.tokenHosts));
  };
  useEffect(() => {
    api<Settings>("/registries/settings")
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    const parsed = parseHosts(text);
    setSaved(false);
    if (parsed.bad) {
      setError(
        `Write a registry and its sign-in host on each line: ${parsed.bad}`,
      );
      return;
    }
    setBusy(true);
    setError("");
    try {
      show(
        await api<Settings>("/registries/settings", "PUT", {
          tokenHosts: parsed.hosts,
          version: settings.version,
        }),
      );
      setSaved(true);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <details className="panel">
      <summary>Sign-In Hosts</summary>
      <form className="form-grid" onSubmit={save}>
        <ErrorBox error={error} />
        {saved && (
          <div className="success" role="status">
            Sign-in hosts saved.
          </div>
        )}
        <Field
          label="Allowed Sign-In Hosts"
          hint="One per line: the registry, a space, then the host it signs in at. Credentials go only to the registry itself and to these hosts."
        >
          <textarea
            className="mono"
            rows={7}
            spellCheck={false}
            placeholder="registry.example.com git.example.com"
            value={text}
            disabled={!settings}
            onChange={(e) => setText(e.target.value)}
          />
        </Field>
        <div className="button-row">
          <button type="submit" disabled={busy || !settings}>
            Save Sign-In Hosts
          </button>
        </div>
      </form>
    </details>
  );
}
