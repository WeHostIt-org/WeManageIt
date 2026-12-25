// Recovery settings (docs/RECOVERY.md#settings): what is in scope, how
// often facts are collected, how recent restore evidence must be, the
// alerts and the site of each place copies are kept. Administrators only.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  kindLabel,
  settingsProblems,
  type Settings,
  type SettingsView,
} from "./model";
import { SettingScope } from "../../components/SettingsSection";

export default function RecoverySettings({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: () => void;
}) {
  const [view, setView] = useState<SettingsView | null>(null),
    [s, setS] = useState<Settings | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [groups, setGroups] = useState("");
  useEffect(() => {
    api<SettingsView>("/recovery/settings")
      .then((v) => {
        setView(v);
        setS(v.settings);
        setGroups((v.settings.approvalGroups ?? []).join(", "));
      })
      .catch((e) => setError(message(e)));
  }, []);
  const problems = s ? settingsProblems(s) : [];
  async function save() {
    if (!s) return;
    setBusy(true);
    try {
      await api<Settings>("/recovery/settings", "PUT", s);
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Recovery Settings" onClose={onClose} medium>
      <ErrorBox error={error} />
      {!s || !view ? (
        !error && <LoadingPlaceholder label="Loading…" kind="card" />
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <SettingScope scope="workspace" value={s} />
          <fieldset className="recovery-fieldset">
            <legend>Services in Scope</legend>
            {view.kinds.map((k) => (
              <label className="check" key={k}>
                <input
                  type="checkbox"
                  checked={s.kinds.includes(k)}
                  onChange={(e) =>
                    setS({
                      ...s,
                      kinds: e.target.checked
                        ? [...s.kinds, k]
                        : s.kinds.filter((x) => x !== k),
                    })
                  }
                />{" "}
                {kindLabel(k)}
              </label>
            ))}
          </fieldset>
          <div className="form-grid">
            <Field label="Evaluate Every (Minutes)" hint="5 to 1440.">
              <input
                type="number"
                min={5}
                max={1440}
                value={s.intervalMinutes}
                onChange={(e) =>
                  setS({ ...s, intervalMinutes: Number(e.target.value) })
                }
              />
            </Field>
            <Field
              label="Restore Test Counts For (Days)"
              hint="How recent a passed restore test, verification or drill must be."
            >
              <input
                type="number"
                min={1}
                max={3650}
                value={s.testDays}
                onChange={(e) =>
                  setS({ ...s, testDays: Number(e.target.value) })
                }
              />
            </Field>
            <Field
              label="Most Plans Kept"
              hint="Archived plans count too. 1 to 10000."
            >
              <input
                type="number"
                min={1}
                max={10000}
                value={s.maxPlans}
                onChange={(e) =>
                  setS({ ...s, maxPlans: Number(e.target.value) })
                }
              />
            </Field>
          </div>
          <fieldset className="recovery-fieldset">
            <legend>Alerts</legend>
            <label className="check">
              <input
                type="checkbox"
                checked={s.alertRpo}
                onChange={(e) => setS({ ...s, alertRpo: e.target.checked })}
              />{" "}
              Alert When an RPO Is Missed
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={s.alertUntested}
                onChange={(e) =>
                  setS({ ...s, alertUntested: e.target.checked })
                }
              />{" "}
              Alert When Data Is Not Restore-Tested
            </label>
            <p className="help-text">
              Only services with objectives raise alerts, through the alert
              rules like any other alert.
            </p>
          </fieldset>
          {view.approvals && (
            <fieldset className="recovery-fieldset">
              <legend>Approvals</legend>
              <label className="check">
                <input
                  type="checkbox"
                  checked={s.publishApproval}
                  onChange={(e) =>
                    setS({ ...s, publishApproval: e.target.checked })
                  }
                />{" "}
                Ask for an Approval to Publish a Plan
              </label>
              <label className="check">
                <input
                  type="checkbox"
                  checked={s.runApproval}
                  onChange={(e) =>
                    setS({ ...s, runApproval: e.target.checked })
                  }
                />{" "}
                Ask for an Approval to Start a Run
              </label>
              {(s.publishApproval || s.runApproval) && (
                <>
                  <Field
                    label="Approver Groups"
                    hint="Groups of the Default workspace, separated by commas. Empty lets any approver answer."
                  >
                    <input
                      value={groups}
                      onChange={(e) => {
                        setGroups(e.target.value);
                        setS({
                          ...s,
                          approvalGroups: e.target.value
                            .split(",")
                            .map((g) => g.trim())
                            .filter(Boolean),
                        });
                      }}
                    />
                  </Field>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={s.selfApproval}
                      onChange={(e) =>
                        setS({ ...s, selfApproval: e.target.checked })
                      }
                    />{" "}
                    Let Whoever Asked Approve
                  </label>
                </>
              )}
              <p className="help-text">
                Approvers need the Recovery approval right or to be an
                administrator, and must see everything the plan refers to.
                Nobody approves a run they started. Break-glass starts a run
                without its Approval.
              </p>
            </fieldset>
          )}
          <fieldset className="recovery-fieldset">
            <legend>Runs</legend>
            <Field
              label="Most Active Runs"
              hint="Runs that are not over, across all plans. 1 to 200."
            >
              <input
                type="number"
                min={1}
                max={200}
                value={s.maxActiveRuns}
                onChange={(e) =>
                  setS({ ...s, maxActiveRuns: Number(e.target.value) })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={s.notifyRuns}
                onChange={(e) => setS({ ...s, notifyRuns: e.target.checked })}
              />{" "}
              Send Run Notifications
            </label>
            <p className="help-text">
              Notifications say a run started, needs someone, waits for a step
              owner or ended. They name no plan, step or service; notify steps
              send their own message.
            </p>
          </fieldset>
          <fieldset className="recovery-fieldset">
            <legend>Cutover</legend>
            <Field
              label="Cutover DNS Servers"
              hint="Public DNS servers a cutover asks to check its change from outside, one IP address per line. 1 to 5."
            >
              <textarea
                rows={3}
                value={(s.cutoverResolvers ?? []).join("\n")}
                onChange={(e) =>
                  setS({
                    ...s,
                    cutoverResolvers: e.target.value
                      .split(/[\s,]+/)
                      .filter((x) => x !== ""),
                  })
                }
              />
            </Field>
          </fieldset>
          <fieldset className="recovery-fieldset">
            <legend>Drills</legend>
            <Field
              label="Drill Tag"
              hint="Only a Server with this tag can be a drill target. Letters, digits, dots, dashes and underscores."
            >
              <input
                maxLength={100}
                value={s.drillTag}
                onChange={(e) => setS({ ...s, drillTag: e.target.value })}
              />
            </Field>
            <Field
              label="Longest Drill"
              hint="Minutes a drill may run before it stops and is cleaned up. 10 to 2880."
            >
              <input
                type="number"
                min={10}
                max={2880}
                value={s.maxDrillMinutes}
                onChange={(e) =>
                  setS({ ...s, maxDrillMinutes: Number(e.target.value) })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={s.notifyDrills}
                onChange={(e) => setS({ ...s, notifyDrills: e.target.checked })}
              />{" "}
              Send Drill Notifications
            </label>
            <p className="help-text">
              Notifications say a drill did not succeed, left something on its
              target, or a schedule was paused. A failed drill also raises an
              alert.
            </p>
          </fieldset>
          <fieldset className="recovery-fieldset">
            <legend>Sites of Backup Locations</legend>
            {view.locations.length === 0 ? (
              <p className="muted">No copies have been found yet.</p>
            ) : (
              <div className="table-scroll">
                <table aria-label="Sites of backup locations">
                  <thead>
                    <tr>
                      <th>LOCATION</th>
                      <th>KIND</th>
                      <th>SITE</th>
                    </tr>
                  </thead>
                  <tbody>
                    {view.locations.map((l) => (
                      <tr key={l.id}>
                        <td>{l.name}</td>
                        <td>{l.kind}</td>
                        <td>
                          <input
                            aria-label={`Site of ${l.name}`}
                            maxLength={100}
                            value={s.locationSites[l.id] ?? ""}
                            onChange={(e) =>
                              setS({
                                ...s,
                                locationSites: {
                                  ...s.locationSites,
                                  [l.id]: e.target.value,
                                },
                              })
                            }
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            <p className="help-text">
              A copy counts as off site only when its location's site differs
              from the service's site. Copies at an unknown site never count as
              off site.
            </p>
          </fieldset>
          {problems.length > 0 && (
            <ul className="notice warning plain-list" role="status">
              {problems.map((p) => (
                <li key={p}>{p}</li>
              ))}
            </ul>
          )}
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="submit"
              className="primary"
              disabled={busy || problems.length > 0}
            >
              Save Settings
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}
