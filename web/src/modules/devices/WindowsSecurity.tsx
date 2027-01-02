import { Badge } from "../../components/ui";
import { Ago, Facts } from "../../components/workspace";
import { formatDate } from "../../lib/datetime";
import KnownVulnerabilities from "./KnownVulnerabilities";
import { supportText, type Detail, type WindowsReport } from "./model";

const unknown = <Badge>Not Known</Badge>;
const onOff = (v: boolean | null | undefined, good = true) =>
  v === null || v === undefined ? (
    unknown
  ) : (
    <Badge tone={v === good ? "good" : "warn"}>{v ? "On" : "Off"}</Badge>
  );

function Defender({ w }: { w: WindowsReport }) {
  const other = w.antivirus?.find(
    (a) => a.enabled && !/defender/i.test(a.name),
  );
  if (other)
    return (
      <>
        <Badge tone={other.current ? "good" : "warn"}>{other.name}</Badge>{" "}
        {other.current ? "up to date" : "has old definitions"}
      </>
    );
  const d = w.defender;
  if (!d) return unknown;
  const on = d.enabled && d.realTime;
  return (
    <>
      <Badge tone={on ? "good" : "warn"}>{on ? "On" : "Off"}</Badge>{" "}
      {d.definitionsAt && (
        <>
          definitions from <Ago at={d.definitionsAt} />
        </>
      )}
    </>
  );
}

// WindowsSecurity is what Windows says about how it is protected.
export default function WindowsSecurity({
  d,
  w,
}: {
  d: Detail;
  w: WindowsReport;
}) {
  const support = supportText(d.support);
  return (
    <>
      <section className="panel" aria-label="Protection">
        <h2>Protection</h2>
        <Facts
          items={[
            [
              "Security Updates Until",
              <Badge tone={support.tone}>{support.label}</Badge>,
            ],
            ["Antivirus", <Defender w={w} />],
            [
              "Tamper Protection",
              w.defender ? onOff(w.defender.tamper) : undefined,
            ],
            [
              "Secure Boot",
              d.secureBoot === "unknown"
                ? unknown
                : onOff(d.secureBoot === "on"),
            ],
            [
              "TPM",
              !w.tpm ? (
                unknown
              ) : w.tpm.present ? (
                <Badge tone={w.tpm.ready ? "good" : "warn"}>
                  {[w.tpm.version, w.tpm.ready ? "ready" : "not ready"]
                    .filter(Boolean)
                    .join(", ")}
                </Badge>
              ) : (
                "None"
              ),
            ],
            ["User Account Control", onOff(w.accountControl)],
            [
              "Remote Desktop",
              w.remoteDesktop === null
                ? unknown
                : w.remoteDesktop
                  ? w.remoteDesktopNla
                    ? "On, asks who it is first"
                    : "On, without Network Level Authentication"
                  : "Off",
            ],
            ["SMB 1 (Outdated File Sharing)", onOff(w.smb1, false)],
          ]}
        />
      </section>
      <KnownVulnerabilities d={d} />
      <section className="panel" aria-label="Windows Firewall">
        <h2>Windows Firewall</h2>
        <Facts
          items={(
            [
              ["domain", "Domain Networks"],
              ["private", "Private Networks"],
              ["public", "Public Networks"],
            ] as const
          ).map(([k, label]) => [label, onOff(w.firewall?.[k]?.enabled)])}
        />
      </section>
      <section className="panel" aria-label="Disk encryption">
        <h2>Disk Encryption</h2>
        {w.bitlocker?.length ? (
          <Facts
            items={w.bitlocker.map((b) => [
              "BitLocker, " + b.drive,
              <>
                {b.state === "unknown" ? unknown : onOff(b.state === "on")}{" "}
                {b.state === "on" &&
                  !b.recoveryKey &&
                  "without a recovery password"}
              </>,
            ])}
          />
        ) : (
          <p className="muted">
            {w.server
              ? "The BitLocker feature is not installed on this server."
              : "This edition did not report BitLocker."}
          </p>
        )}
      </section>
      {!!w.administrators?.length && (
        <section className="panel" aria-label="Local administrators">
          <h2>Local Administrators</h2>
          <ul className="device-findings">
            {w.administrators.map((a) => (
              <li key={a}>{a}</li>
            ))}
          </ul>
        </section>
      )}
      {d.inventoryAt && (
        <p className="muted">As reported on {formatDate(d.inventoryAt)}.</p>
      )}
    </>
  );
}
