import { useEffect, useState } from "react";
import { api, message } from "../../../lib/api";
import {
  Badge,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../../components/ui";
import { Panel } from "../../../components/workspace";
import { formatDateTime } from "../../../lib/datetime";
import {
  bootstrapWarning,
  checkTone,
  type AdoptResult,
  type Check,
  type Onboarding,
  type Profile,
} from "./model";

// GuestOnboarding is a guest's checklist against its profile: what the
// bootstrap or the last check reported, adoption of a guest made outside
// WeManageIt, and the break-glass password.
export function GuestOnboarding({
  cluster,
  vmid,
  guestName,
}: {
  cluster: string;
  vmid: number;
  guestName: string;
}) {
  const [state, setState] = useState<Onboarding | null>(null),
    [profiles, setProfiles] = useState<Profile[]>([]),
    [profile, setProfile] = useState(""),
    [result, setResult] = useState<AdoptResult | null>(null),
    [confirm, setConfirm] = useState(""),
    [reveal, setReveal] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const path = `/proxmox/${cluster}/guests/${vmid}`;
  async function load() {
    try {
      const o = await api<Onboarding>(`${path}/onboarding`);
      setState(o);
      if (o.profileId) setProfile(o.profileId);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Profile[]>("/proxmox-provisioning/profiles")
      .then((p) => {
        setProfiles(p);
        setProfile((cur) => cur || p[0]?.id || "");
      })
      .catch(() => {});
  }, [cluster, vmid]);
  async function adopt(body: object) {
    setBusy(true);
    try {
      setResult(
        await api<AdoptResult>(`${path}/adopt`, "POST", { profile, ...body }),
      );
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const checks: Check[] = result?.checks?.length
    ? result.checks
    : (state?.checks ?? []);
  const warning = bootstrapWarning(state?.bootstrap);
  return (
    <Panel
      title="Onboarding"
      meta={
        state?.profile
          ? `${state.profile}, version ${state.profileVersion}`
          : "No profile"
      }
    >
      <ErrorBox error={error} />
      {warning && (
        <p className="notice" role="status">
          {warning.text}
        </p>
      )}
      {state?.serverNote && (
        <p className="notice" role="status">
          {state.serverNote}
        </p>
      )}
      {state && !state.managed && (
        <p className="help-text">
          WeManageIt did not create this guest. Check it against a profile
          first; applying runs the profile's steps on the guest.
        </p>
      )}
      <TableWrap label="Checklist">
        <table>
          <thead>
            <tr>
              <th>Step</th>
              <th>Result</th>
              <th>Checked</th>
            </tr>
          </thead>
          <tbody>
            {checks.map((c) => (
              <tr key={`${c.step}-${c.name}`}>
                <td>{c.name}</td>
                <td>
                  <Badge tone={checkTone(c.status)}>{c.status}</Badge>
                  {c.output && <div className="help-text">{c.output}</div>}
                </td>
                <td>{c.at ? formatDateTime(c.at) : "—"}</td>
              </tr>
            ))}
            {checks.length === 0 && (
              <tr>
                <td colSpan={3} className="muted">
                  Nothing checked yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </TableWrap>
      <div className="form-grid">
        <Field label="Profile">
          <select value={profile} onChange={(e) => setProfile(e.target.value)}>
            {profiles.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <div className="toolbar">
        <button
          disabled={busy || !profile}
          onClick={() => void adopt({ dryRun: true })}
        >
          Dry Run
        </button>
        <button
          disabled={busy || !profile}
          onClick={() => void adopt({ apply: false })}
        >
          Run Checks
        </button>
        {state?.breakGlass && (
          <button onClick={() => setReveal(true)}>
            Reveal Break-Glass Password
          </button>
        )}
      </div>
      {result?.script && (
        <pre className="log-output" aria-label="Rendered script" tabIndex={0}>
          {result.script}
        </pre>
      )}
      {result?.output && (
        <pre className="log-output" aria-label="Output" tabIndex={0}>
          {result.output}
        </pre>
      )}
      {profile && (
        <fieldset>
          <legend>Apply the Profile</legend>
          <p className="help-text">
            Runs every step as root on the guest. Steps already in place are
            left alone.
          </p>
          <Field label={`Type ${guestName} to confirm`}>
            <input
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
          <button
            className="primary"
            disabled={busy || confirm.trim() !== guestName}
            onClick={() => void adopt({ apply: true, confirm })}
          >
            Apply Profile
          </button>
        </fieldset>
      )}
      {reveal && <BreakGlass path={path} onClose={() => setReveal(false)} />}
    </Panel>
  );
}

function BreakGlass({ path, onClose }: { path: string; onClose: () => void }) {
  const [reason, setReason] = useState(""),
    [revealed, setRevealed] = useState<{
      account: string;
      password: string;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title="Reveal Break-Glass Password" onClose={onClose}>
      <ErrorBox error={error} />
      {revealed ? (
        <>
          <p className="help-text">
            Shown once. The reveal is recorded in Activity with your reason.
            Sign in on the console as{" "}
            {revealed.account ? (
              <code>{revealed.account}</code>
            ) : (
              "the image's own user, such as debian"
            )}
            .
          </p>
          <pre className="log-output" aria-label="Password" tabIndex={0}>
            {revealed.password}
          </pre>
        </>
      ) : (
        <>
          <p className="help-text">
            Needs a recent sign-in and a written reason, recorded in Activity.
          </p>
          <Field label="Reason" required>
            <textarea
              rows={3}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
          <div className="toolbar">
            <button onClick={onClose}>Cancel</button>
            <button
              className="primary"
              disabled={busy || reason.trim().length < 10}
              onClick={async () => {
                setBusy(true);
                try {
                  setRevealed(
                    await api<{ account: string; password: string }>(
                      `${path}/break-glass`,
                      "POST",
                      { reason },
                    ),
                  );
                  setError("");
                } catch (e) {
                  setError(message(e));
                } finally {
                  setBusy(false);
                }
              }}
            >
              Reveal Password
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}
