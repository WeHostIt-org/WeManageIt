import { useState, type ReactNode } from "react";
import { Check, Copy, Download } from "lucide-react";
import { Field } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";
import { formatDateTime } from "../../lib/datetime";

/** AgentInstaller is what Core answers when it makes an install command. */
export type AgentInstaller = {
  command: string;
  expiresAt: string;
  pinnedAuthority?: boolean;
  // For Windows: the code the MSI asks for, and the MSIs by processor.
  code?: string;
  installers?: { amd64?: string; arm64?: string };
};

// WindowsInstall shows the two ways to put the agent on a Windows computer:
// a PowerShell command, or the installer (MSI) with a code.
export default function WindowsInstall({
  install,
  onError,
  children,
}: {
  install: AgentInstaller;
  onError: (text: string) => void;
  // children follow the buttons, in both ways.
  children?: ReactNode;
}) {
  const [way, setWay] = useState<"command" | "msi">("command"),
    [copied, setCopied] = useState(false);
  const files = install.code ? (install.installers ?? {}) : {};
  const msi = way === "msi";
  const text = msi ? install.code! : install.command;
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      onError("Copy failed. Select the text and copy it yourself.");
    }
  }
  return (
    <>
      {(files.amd64 || files.arm64) && (
        <div className="segmented" role="group" aria-label="How to install">
          {(
            [
              ["command", "PowerShell"],
              ["msi", "Installer (MSI)"],
            ] as const
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              aria-pressed={way === id}
              onClick={() => {
                setWay(id);
                setCopied(false);
              }}
            >
              {label}
            </button>
          ))}
        </div>
      )}
      <p>
        {msi
          ? "Download the installer, open it on the computer and paste the code when it asks."
          : "On the computer, open PowerShell with Run as administrator and run this."}{" "}
        <HelpTip as="span" doc="windows" section="Connect a computer">
          It installs the agent as a Windows service, enrols it and connects it
          here over HTTPS. No port is opened.
        </HelpTip>
      </p>
      {msi && (
        <div className="button-row">
          {files.amd64 && (
            <a className="button" href={files.amd64} download>
              <Download size={16} aria-hidden="true" />
              Download for Intel and AMD
            </a>
          )}
          {files.arm64 && (
            <a className="button" href={files.arm64} download>
              <Download size={16} aria-hidden="true" />
              Download for ARM
            </a>
          )}
        </div>
      )}
      <Field
        label={msi ? "Code" : "Install Command"}
        keepHint
        hint={`Works once, until ${formatDateTime(install.expiresAt)}. It is not shown again.`}
      >
        <textarea
          readOnly
          rows={msi ? 4 : 6}
          spellCheck={false}
          className="actions-arguments"
          value={text}
          onFocus={(e) => e.currentTarget.select()}
        />
      </Field>
      <div className="button-row">
        <button className="primary" type="button" onClick={() => void copy()}>
          {copied ? (
            <Check size={16} aria-hidden="true" />
          ) : (
            <Copy size={16} aria-hidden="true" />
          )}
          {copied ? "Copied" : msi ? "Copy Code" : "Copy Command"}
        </button>
        {children}
      </div>
      {msi && (
        <HelpTip doc="windows" section="Connect a computer" className="muted">
          Group Policy, Intune and others install it without a window:{" "}
          <code>msiexec /i wemanageit-agent.msi /qn CODE=…</code>. Each computer
          needs a code of its own.
        </HelpTip>
      )}
    </>
  );
}
