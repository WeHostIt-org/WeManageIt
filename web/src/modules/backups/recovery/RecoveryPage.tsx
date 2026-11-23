import { Button } from "../../../components/Button";
// RecoveryPage is the Recovery section of Backups: every container and
// machine that can be brought back whole, with its newest recovery point
// and last restore test, the restore wizard, restore tests, and the
// recovery media bare-metal restores boot from. It is self-contained so the
// backup workspace's layout can mount it anywhere.
import { useEffect, useRef, useState } from "react";
import { Boxes, FlaskConical, RotateCcw, Server } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { Empty, ErrorBox } from "../../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  bytes,
} from "../../../components/workspace";
import { JobDialog } from "../../jobs/Executions";
import { agentServers } from "../Repositories";
import RecoveryMedia from "./RecoveryMedia";
import RestoreWizard from "./RestoreWizard";
import type { RecoveryItem } from "./types";
import "./recovery.css";

const testTone = (s: string) =>
  s === "passed" ? "good" : s === "failed" ? "bad" : s ? "warn" : "unknown";
const testWords = (s: string) =>
  s === "passed"
    ? "Passed"
    : s === "failed"
      ? "Failed"
      : s
        ? s[0].toUpperCase() + s.slice(1)
        : "Never tested";

export default function RecoveryPage({
  environments,
}: {
  environments: Environment[];
}) {
  const servers = agentServers(environments);
  const [items, setItems] = useState<RecoveryItem[] | null>(null),
    [restoring, setRestoring] = useState<RecoveryItem | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  // opener is the control that opened the wizard; focus returns to it.
  const opener = useRef<HTMLElement | null>(null);
  const open = (it: RecoveryItem, e: { currentTarget: HTMLElement }) => {
    opener.current = e.currentTarget;
    setRestoring(it);
  };
  async function load() {
    try {
      setItems(
        (await api<{ items: RecoveryItem[] }>("/backup-recovery/items")).items,
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function test(it: RecoveryItem) {
    try {
      const j = await api<{ id: string }>(
        `/backup-snapshots/${it.latestId}/${it.kind}-test`,
        "POST",
        it.kind === "container" ? { window: 30 } : {},
      );
      setJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  const containers = items?.filter((i) => i.kind === "container") ?? [],
    machines = items?.filter((i) => i.kind === "machine") ?? [],
    tested = items?.filter((i) => i.testStatus === "passed").length ?? 0;
  const unknown = items === null;
  // untestable says why an item cannot be tested here, if it cannot.
  const untestable = (it: RecoveryItem) =>
    it.mode === "block"
      ? "Tested by restoring onto a virtual machine"
      : servers.length === 0
        ? "No Server connected to test on"
        : "";
  return (
    <div className="rc-page">
      {restoring && (
        <RestoreWizard
          item={restoring}
          servers={servers}
          onClose={() => {
            setRestoring(null);
            void load();
            // The list is shown again before focus returns to it.
            setTimeout(() => opener.current?.focus(), 0);
          }}
        />
      )}
      {/* The list stays mounted under the wizard, so leaving it keeps its place. */}
      <div hidden={!!restoring}>
        <ErrorBox error={error} />
        <MetricStrip
          label="Recovery"
          items={[
            {
              label: "Containers",
              value: unknown ? "Unknown" : containers.length,
              detail: "captured whole",
            },
            {
              label: "Machines",
              value: unknown ? "Unknown" : machines.length,
              detail: "imaged for bare metal",
            },
            {
              label: "Restore-tested",
              value: unknown ? "Unknown" : `${tested} of ${items.length}`,
              detail: "last test passed",
            },
            {
              label: "Recovery points",
              value: unknown
                ? "Unknown"
                : items.reduce((n, i) => n + i.points, 0),
            },
          ]}
        />
        <Panel
          title="Containers and Machines"
          meta="Restore to the same or another Server, or to new hardware"
          flush
        >
          {items && items.length === 0 ? (
            <div className="quiet-state">
              <Empty title="Nothing to restore whole yet">
                Add a <strong>container</strong> or{" "}
                <strong>whole machine</strong> source to a backup policy under
                Policies. Files and volumes restore from Snapshots.
              </Empty>
            </div>
          ) : (
            <div
              className="table-scroll rc-list"
              tabIndex={0}
              aria-label="Containers and machines"
            >
              <table>
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col">Newest point</th>
                    <th scope="col">Points</th>
                    <th scope="col">Restore test</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {(items ?? []).map((it) => (
                    <tr key={it.kind + it.host + it.name}>
                      <th scope="row">
                        <span className="rc-name">
                          {it.kind === "machine" ? (
                            <Server size={16} aria-hidden="true" />
                          ) : (
                            <Boxes size={16} aria-hidden="true" />
                          )}
                          <button
                            type="button"
                            className="row-link"
                            onClick={(e) => open(it, e)}
                          >
                            {it.name}
                          </button>
                          <span className="kind-tag">
                            {it.kind === "machine"
                              ? it.mode === "block"
                                ? "Disk images"
                                : "Machine"
                              : "Container"}
                          </span>
                        </span>
                        <small className="row-detail">
                          {it.kind === "machine" ? "Machine " : "On "}
                          {it.host} · {it.policies.join(", ") || "imported"}
                        </small>
                      </th>
                      <td>
                        <Ago at={it.latest} />
                        <small className="row-detail">{bytes(it.bytes)}</small>
                      </td>
                      <td className="numeric">{it.points}</td>
                      <td>
                        <Status tone={testTone(it.testStatus)}>
                          {testWords(it.testStatus)}
                        </Status>
                        {it.testedAt && (
                          <small className="row-detail">
                            <Ago at={it.testedAt} />
                          </small>
                        )}
                        {untestable(it) && (
                          <small className="row-detail">{untestable(it)}</small>
                        )}
                      </td>
                      <td className="rc-row-actions">
                        <button type="button" onClick={(e) => open(it, e)}>
                          <RotateCcw size={16} aria-hidden="true" />
                          Restore…
                        </button>
                        <Button
                          busyLabel="Testing…"
                          type="button"
                          title={
                            it.kind === "container"
                              ? "Restore it into temporary volumes without a network, check it runs, then remove it"
                              : "Restore /boot and /etc into a temporary directory and check the image could boot"
                          }
                          disabled={!!untestable(it)}
                          onClick={() => test(it)}
                        >
                          <FlaskConical size={16} aria-hidden="true" />
                          Test Restore
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
        <div className="rc-lower">
          <RecoveryMedia />
          <Panel title="Virtual Machines">
            <p className="rc-note">
              A Server that is a Proxmox VE guest can also be imaged by its
              hypervisor: a vzdump snapshot backup, application-consistent with
              the QEMU guest agent, restored as a new guest or over the stopped
              original. Use <strong>Infrastructure → Proxmox → Backups</strong>;
              Verify restores it into a temporary guest, which is a real boot
              test.
            </p>
          </Panel>
        </div>
      </div>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </div>
  );
}
