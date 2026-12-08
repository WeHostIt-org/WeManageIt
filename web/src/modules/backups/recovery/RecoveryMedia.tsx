// RecoveryMedia gives the one-time command that starts a recovery agent in
// a live Linux system booted on the machine to rebuild, and an iPXE script
// for booting one over the network.
import { useState, type FormEvent } from "react";
import { Check, Copy, Disc3 } from "lucide-react";
import { api, message } from "../../../lib/api";
import { ErrorBox, Field } from "../../../components/ui";
import { Panel } from "../../../components/workspace";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

type Media = {
  command: string;
  ipxe: string;
  expiresAt: string;
  name: string;
};

function CopyBlock({
  label,
  text,
  rows,
}: {
  label: string;
  text: string;
  rows: number;
}) {
  const [copied, setCopied] = useState(false),
    [failed, setFailed] = useState(false);
  return (
    <div className="rc-copy">
      <Field label={label}>
        <textarea
          readOnly
          rows={rows}
          spellCheck={false}
          className="mono"
          value={text}
          onFocus={(e) => e.currentTarget.select()}
        />
      </Field>
      <button
        type="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(text);
            setCopied(true);
            setTimeout(() => setCopied(false), 2000);
          } catch {
            setFailed(true);
          }
        }}
      >
        {copied ? (
          <Check size={16} aria-hidden="true" />
        ) : (
          <Copy size={16} aria-hidden="true" />
        )}
        {copied ? "Copied" : "Copy"}
      </button>
      {failed && (
        <p className="muted">
          Copy failed; select the text and copy it yourself.
        </p>
      )}
    </div>
  );
}

export default function RecoveryMedia({
  onCreated,
}: {
  onCreated?: () => void;
}) {
  const [media, setMedia] = useState<Media | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      setMedia(
        await api<Media>("/agents/install", "POST", {
          method: "recovery",
          core: window.location.origin,
          name: String(f.get("name") ?? "").trim(),
          hours: Number(f.get("hours")),
          kernel: String(f.get("kernel") ?? "").trim(),
          initrd: String(f.get("initrd") ?? "").trim(),
          tags: [],
        }),
      );
      setError("");
      onCreated?.();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="Recovery Media" meta="For bare-metal restores">
      <div className="rc-media">
        <ol className="rc-howto">
          <li>
            <strong>Boot the machine to rebuild</strong> from any live Linux:
            Debian Live, an Ubuntu live session or SystemRescue, from USB, an
            ISO in the hypervisor, or the network.
          </li>
          <li>
            <strong>Run the command below in it.</strong> It downloads the agent
            from this Core and starts it in recovery mode, in memory. Nothing is
            installed on the disks.
          </li>
          <li>
            <strong>Restore a machine</strong> from the list above and choose
            the recovery Server it enrols as. Its disks are mapped, reviewed and
            only then erased.
          </li>
        </ol>
        {media ? (
          <div className="rc-media-out">
            <ErrorBox error={error} />
            <p role="status">
              The recovery Server enrols as <strong>{media.name}</strong>. The
              key works once, until {formatDateTime(media.expiresAt)}.
            </p>
            <CopyBlock
              label="Command for the live system"
              text={media.command}
              rows={4}
            />
            <details className="rc-details">
              <summary>Netboot with iPXE</summary>
              <HelpTip doc="backups.recovery" className="muted">
                Serve a Debian live system's kernel, initrd and squashfs from
                your boot server and chain this script. live-config runs Core's
                recovery hook, which reads the key from the kernel command line.
              </HelpTip>
              <CopyBlock label="iPXE script" text={media.ipxe} rows={6} />
            </details>
            <div className="button-row">
              <button type="button" onClick={() => setMedia(null)}>
                New Command
              </button>
            </div>
          </div>
        ) : (
          <form onSubmit={create} className="rc-media-form">
            <ErrorBox error={error} />
            <div className="form-grid">
              <Field
                label="Recovery Server name"
                hint="Default: recovery- and the time."
              >
                <input name="name" placeholder="recovery-web-01" />
              </Field>
              <Field label="Valid for">
                <select name="hours" defaultValue="4">
                  <option value="1">1 hour</option>
                  <option value="4">4 hours</option>
                  <option value="24">24 hours</option>
                </select>
              </Field>
            </div>
            <details className="rc-details">
              <summary>Netboot Addresses (Optional)</summary>
              <div className="form-grid">
                <Field label="Live kernel URL">
                  <input
                    name="kernel"
                    type="url"
                    className="mono"
                    placeholder="https://boot.example.org/live/vmlinuz"
                  />
                </Field>
                <Field label="Live initrd URL">
                  <input
                    name="initrd"
                    type="url"
                    className="mono"
                    placeholder="https://boot.example.org/live/initrd.img"
                  />
                </Field>
              </div>
            </details>
            <div className="button-row">
              <button type="submit" disabled={busy}>
                <Disc3 size={16} aria-hidden="true" />
                {busy ? "Creating…" : "Create Recovery Command"}
              </button>
            </div>
          </form>
        )}
      </div>
    </Panel>
  );
}
