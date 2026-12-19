// A tenant's branding, its own domains and the getting started list (phase
// TN6, docs/TENANTS.md). Branding shows only inside the tenant and on the
// sign-in page of the tenant's verified domains; WeManageIt's own name and
// mark always stay.
import {
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type CSSProperties,
  type FormEvent,
} from "react";
import {
  Check,
  CheckCircle2,
  Circle,
  Copy,
  Globe,
  ImageUp,
  RefreshCw,
  ShieldCheck,
  Trash2,
  X,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, StateIcon } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { formatDateTime } from "../../lib/datetime";
import { accentProblem, minAccentContrast, worstContrast } from "./contrast";
import type { Onboarding, TenantBrand, TenantDomain } from "./types";
import "./tenancy.css";

/** brandStyle sets the tenant's accents on its shell; tenancy.css applies
 * each in its own theme. */
export function brandStyle(brand?: TenantBrand): {
  style?: CSSProperties;
  "data-accent-light"?: string;
  "data-accent-dark"?: string;
} {
  if (!brand) return {};
  const style: Record<string, string> = {};
  const out: ReturnType<typeof brandStyle> = {};
  if (brand.accentLight) {
    style["--tenant-accent-light"] = brand.accentLight;
    out["data-accent-light"] = "";
  }
  if (brand.accentDark) {
    style["--tenant-accent-dark"] = brand.accentDark;
    out["data-accent-dark"] = "";
  }
  out.style = style as CSSProperties;
  return out;
}

/** useTenantIcon shows the tenant's icon as the tab's icon while its pages
 * are open, and puts the WeManageIt icon back after. */
export function useTenantIcon(src: string | undefined) {
  useEffect(() => {
    if (!src) return;
    const link = document.querySelector<HTMLLinkElement>('link[rel~="icon"]');
    if (!link) return;
    const before = link.href;
    link.href = src;
    return () => {
      link.href = before;
    };
  }, [src]);
}

/** TenantLogo is the tenant's logo beside the WeManageIt mark. */
export function TenantLogo({
  src,
  name,
  className = "tenancy-logo",
}: {
  src?: string;
  name: string;
  className?: string;
}) {
  if (!src) return null;
  return <img className={className} src={src} alt={name + " logo"} />;
}

/** assetURL is a stored logo or icon, with the version so a browser never
 * shows an old one. */
export const assetURL = (
  base: string,
  asset: "logo" | "icon",
  brand?: TenantBrand,
) => (brand?.[asset] ? `/api${base}/${asset}?v=${brand.version}` : undefined);

function readBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(new Error("Could not read the file"));
    r.readAsDataURL(file);
  });
}

function AccentField({
  theme,
  value,
  onChange,
  disabled,
}: {
  theme: "light" | "dark";
  value: string;
  onChange: (v: string) => void;
  disabled: boolean;
}) {
  const problem = accentProblem(value, theme);
  const valid = value !== "" && !problem;
  const label = theme === "light" ? "Light theme accent" : "Dark theme accent";
  return (
    <div className="tenancy-accent">
      <Field
        label={label}
        hint={`The colour of links: #rrggbb, or empty for Graphite's own. Needs ${minAccentContrast}:1 on every ${theme} background.`}
        keepHint
        error={problem || undefined}
      >
        <input
          name={"accent-" + theme}
          value={value}
          placeholder="#0b5cad"
          spellCheck={false}
          autoComplete="off"
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
        />
      </Field>
      <div className="tenancy-accent-preview">
        <input
          type="color"
          aria-label={label + " picker"}
          value={valid ? value.trim().toLowerCase() : "#000000"}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
        />
        <span
          className={"tenancy-swatch tenancy-swatch-" + theme}
          aria-hidden="true"
        >
          <span style={{ color: valid ? value.trim() : undefined }}>Link</span>
        </span>
        {valid && (
          <p className="muted" role="status">
            Contrast{" "}
            {worstContrast(value.trim().toLowerCase(), theme).toFixed(1)}:1 or
            more on the {theme} theme.
          </p>
        )}
      </div>
    </div>
  );
}
function AssetRow({
  asset,
  brand,
  readOnly,
  onSaved,
  onError,
}: {
  asset: "logo" | "icon";
  brand: TenantBrand;
  readOnly: boolean;
  onSaved: (b: TenantBrand) => void;
  onError: (e: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const label = asset === "logo" ? "Logo" : "Icon";
  const src = assetURL("/tenant/branding", asset, brand);
  async function upload(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    setBusy(true);
    try {
      const data = await readBase64(file);
      onSaved(
        await api<TenantBrand>(`/tenant/branding/${asset}`, "PUT", { data }),
      );
      onError("");
    } catch (err) {
      onError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (
      !(await confirmAction({
        title: `Remove the ${label}?`,
        body: `Members see WeManageIt's mark alone until you upload another.`,
        confirmLabel: `Remove ${label}`,
        danger: true,
      }))
    )
      return;
    setBusy(true);
    try {
      onSaved(await api<TenantBrand>(`/tenant/branding/${asset}`, "DELETE"));
      onError("");
    } catch (err) {
      onError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="tenancy-asset">
      <div className={"tenancy-asset-preview tenancy-asset-" + asset}>
        {src ? (
          <img src={src} alt={"Current " + label.toLowerCase()} />
        ) : (
          <span className="muted">No {label.toLowerCase()}</span>
        )}
      </div>
      <div>
        <h3>{label}</h3>
        <p className="help-text">
          {asset === "logo"
            ? "PNG or JPEG, up to 256 KB, 16 to 1024 pixels a side and at most eight times as wide as tall. Shown in the top bar and on your domain's sign-in page."
            : "A square PNG or JPEG, 16 to 512 pixels, up to 256 KB. Shown as the browser tab's icon on your pages."}
        </p>
        {!readOnly && (
          <div className="tenancy-actions">
            <button
              type="button"
              disabled={busy}
              onClick={() => picker.current?.click()}
            >
              <ImageUp size={16} aria-hidden="true" /> Upload {label}
            </button>
            <input
              ref={picker}
              type="file"
              accept="image/png,image/jpeg"
              className="sr-only"
              tabIndex={-1}
              aria-hidden="true"
              onChange={(e) => void upload(e)}
            />
            {src && (
              <button
                type="button"
                className="danger"
                disabled={busy}
                onClick={() => void remove()}
              >
                <Trash2 size={16} aria-hidden="true" /> Remove {label}
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

/** BrandingPanel is the Branding tab, for Tenant Owners and Admins. */
export function BrandingPanel({
  readOnly,
  onSaved,
}: {
  readOnly: boolean;
  onSaved: () => void;
}) {
  const [brand, setBrand] = useState<TenantBrand | null>(null),
    [light, setLight] = useState(""),
    [dark, setDark] = useState(""),
    [text, setText] = useState(""),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  const take = (b: TenantBrand) => {
    setBrand(b);
    setLight(b.accentLight);
    setDark(b.accentDark);
    setText(b.signInText);
  };
  useEffect(() => {
    api<TenantBrand>("/tenant/branding")
      .then(take)
      .catch((e) => setError(message(e)));
  }, []);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!brand) return;
    setBusy(true);
    setSaved(false);
    try {
      take(
        await api<TenantBrand>("/tenant/branding", "PUT", {
          accentLight: light.trim(),
          accentDark: dark.trim(),
          signInText: text,
          version: brand.version,
        }),
      );
      setError("");
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!brand)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  const invalid =
    !!accentProblem(light, "light") || !!accentProblem(dark, "dark");
  return (
    <section className="panel tenancy-panel" aria-labelledby="branding-title">
      <h2 id="branding-title">Branding</h2>
      <p className="help-text">
        Your logo, icon and accent colours show to your members on these pages
        and on the sign-in page of your own domain. WeManageIt&apos;s name stays
        beside them, and your tenant&apos;s name is the one your provider gave
        it.
      </p>
      <ErrorBox error={error} />
      {saved && (
        <div className="success" role="status">
          Saved.
        </div>
      )}
      <AssetRow
        asset="logo"
        brand={brand}
        readOnly={readOnly}
        onSaved={(b) => {
          take(b);
          onSaved();
        }}
        onError={setError}
      />
      <AssetRow
        asset="icon"
        brand={brand}
        readOnly={readOnly}
        onSaved={(b) => {
          take(b);
          onSaved();
        }}
        onError={setError}
      />
      <form onSubmit={submit}>
        <fieldset disabled={readOnly || busy}>
          <legend>Colours and Sign-In Text</legend>
          <AccentField
            theme="light"
            value={light}
            onChange={setLight}
            disabled={readOnly || busy}
          />
          <AccentField
            theme="dark"
            value={dark}
            onChange={setDark}
            disabled={readOnly || busy}
          />
          <Field
            label="Sign-in text (optional)"
            hint="Plain text of up to 500 characters, shown on your domain's sign-in page, such as who to ask for access."
            keepHint
          >
            <textarea
              name="signInText"
              rows={3}
              maxLength={500}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button className="primary" disabled={invalid}>
              <Check size={16} aria-hidden="true" /> Save Branding
            </button>
          </div>
        </fieldset>
      </form>
      {brand.updatedAt && (
        <p className="help-text">
          Last changed {formatDateTime(brand.updatedAt)}
          {brand.updatedBy ? " by " + brand.updatedBy : ""}.
        </p>
      )}
    </section>
  );
}

function CopyValue({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="tenancy-copy">
      <input readOnly value={value} aria-label={label} className="mono" />
      <button
        type="button"
        onClick={() =>
          void navigator.clipboard?.writeText(value).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 2000);
          })
        }
      >
        <Copy size={16} aria-hidden="true" /> {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

const domainTone = (s: TenantDomain["status"]) =>
  s === "verified" ? "good" : s === "pending" ? "warn" : "neutral";
const domainLabel: Record<TenantDomain["status"], string> = {
  verified: "Verified",
  pending: "Waiting for DNS",
  removed: "Removed",
};

/** DomainsPanel is the Domains tab: the tenant's own sign-in addresses.
 * base is /tenant for the tenant's managers or /tenants/{id} for platform
 * staff, who see removed domains and can take one down. */
export function DomainsPanel({
  base = "/tenant",
  readOnly,
}: {
  base?: string;
  readOnly: boolean;
}) {
  const platform = base !== "/tenant";
  const [list, setList] = useState<TenantDomain[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [domain, setDomain] = useState(""),
    [busy, setBusy] = useState("");
  const load = () =>
    api<TenantDomain[]>(base + "/domains")
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [base]);
  async function add(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy("add");
    setNotice("");
    try {
      await api<TenantDomain>("/tenant/domains", "POST", { domain });
      setDomain("");
      setError("");
      await load();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
    }
  }
  async function verify(d: TenantDomain) {
    setBusy(d.id);
    setNotice("");
    try {
      await api<TenantDomain>(`/tenant/domains/${d.id}/verify`, "POST");
      setError("");
      setNotice(
        `${d.domain} is verified. Sign-in there now opens this tenant.`,
      );
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
      await load();
    }
  }
  async function approve(d: TenantDomain) {
    if (
      !(await confirmAction({
        title: `Approve “${d.domain}”?`,
        body: `${d.needsApproval} Once approved and verified, sign-in there opens this tenant. Check that the name is not meant to pass for your own address or another organisation's.`,
        confirmLabel: "Approve Domain",
      }))
    )
      return;
    setBusy(d.id);
    setNotice("");
    try {
      await api<TenantDomain>(`${base}/domains/${d.id}/approve`, "POST");
      setError("");
      setNotice(`${d.domain} is approved.`);
      await load();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
    }
  }
  async function remove(d: TenantDomain) {
    if (
      !(await confirmAction({
        title: `Remove “${d.domain}”?`,
        body: "Requests for it stop reaching this tenant at once. Adding it again needs a new DNS record.",
        confirmLabel: "Remove Domain",
        danger: true,
      }))
    )
      return;
    setBusy(d.id);
    try {
      await api(
        platform ? `${base}/domains/${d.id}` : `/tenant/domains/${d.id}`,
        "DELETE",
      );
      setError("");
      await load();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
    }
  }
  const open = (list ?? []).filter((d) => d.status !== "removed").length;
  return (
    <section className="panel tenancy-panel" aria-labelledby="domains-title">
      <h2 id="domains-title">Domains</h2>
      <p className="help-text">
        {platform
          ? "The tenant's own sign-in addresses. Route each verified domain to Core in your reverse proxy, with TLS, passing the Host header unchanged. Withhold the Domains section to stop the tenant connecting any."
          : "Your own address for these pages, such as panel.example.com. Add it, publish the TXT record shown, then verify. Your provider routes it to WeManageIt with TLS; ask them before you point the domain itself here."}
      </p>
      <p className="help-text">
        {platform
          ? "Only the tenant's members sign in there: platform staff and support access are refused, people in several tenants need a second factor, and nobody changes their password or second factors there. The TXT record is checked every day; a domain whose record has been missing for 7 days is disconnected. Internationalised names and names that look like your own address wait for your approval."
          : "Only your tenant's members sign in there. People who are also in other tenants need a second factor, and passwords and second factors are changed at the main address. Keep the TXT record: it is checked every day, and a domain whose record has been missing for 7 days is disconnected."}
      </p>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {!platform && !readOnly && (
        <form className="tenancy-copy" onSubmit={add}>
          <Field label="Domain" hint="At most 5." keepHint>
            <input
              name="domain"
              value={domain}
              placeholder="panel.example.com"
              autoComplete="off"
              spellCheck={false}
              required
              disabled={open >= 5 || !!busy}
              onChange={(e) => setDomain(e.target.value)}
            />
          </Field>
          <button className="primary" disabled={open >= 5 || !!busy}>
            <Globe size={16} aria-hidden="true" /> Add Domain
          </button>
        </form>
      )}
      {list === null ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : list.length === 0 ? (
        <Empty title="No Domains">
          {platform
            ? "This tenant has not added a domain."
            : "Members sign in at the shared address until you add one."}
        </Empty>
      ) : (
        <ul className="tenancy-domains">
          {list.map((d) => (
            <li key={d.id} className="tenancy-domain">
              <div className="tenancy-panel-head">
                <h3 className="mono">{d.domain}</h3>
                <Status tone={domainTone(d.status)}>
                  {domainLabel[d.status]}
                </Status>
              </div>
              {d.needsApproval && !d.approvedAt && d.status !== "removed" && (
                <div className="tenancy-banner state-surface state-warn">
                  <StateIcon state="warn" />{" "}
                  {platform
                    ? `Waits for your approval. ${d.needsApproval}`
                    : `Waits for your provider's approval. ${d.needsApproval}`}
                </div>
              )}
              {d.status === "verified" && d.failingSince && (
                <div className="tenancy-banner state-surface state-bad">
                  <StateIcon state="bad" /> The daily check has failed since{" "}
                  {formatDateTime(d.failingSince)}: {d.checkError} Put the
                  record back, or the domain is disconnected 7 days after the
                  first failure.
                </div>
              )}
              {d.status === "verified" && d.failingSince && (
                <>
                  <CopyValue label="Record name" value={d.recordName} />
                  <CopyValue label="Record value" value={d.recordValue} />
                </>
              )}
              {d.status === "pending" && (
                <>
                  <p className="help-text">
                    Add this TXT record at your DNS provider, then verify. DNS
                    changes can take a while to appear.
                  </p>
                  <CopyValue label="Record name" value={d.recordName} />
                  <CopyValue label="Record value" value={d.recordValue} />
                  {d.checkError && (
                    <p className="field-error">
                      Last check {d.checkedAt ? <Ago at={d.checkedAt} /> : ""}:{" "}
                      {d.checkError}
                    </p>
                  )}
                </>
              )}
              <p className="help-text">
                Added {formatDateTime(d.createdAt)}
                {d.createdBy ? " by " + d.createdBy : ""}
                {d.verifiedAt
                  ? ". Verified " + formatDateTime(d.verifiedAt)
                  : ""}
                {d.approvedAt
                  ? ". Approved " +
                    formatDateTime(d.approvedAt) +
                    (d.approvedBy ? " by " + d.approvedBy : "")
                  : ""}
                {d.removedAt
                  ? ". Removed " +
                    formatDateTime(d.removedAt) +
                    (d.removedBy ? " by " + d.removedBy : "")
                  : ""}
                .
              </p>
              {!readOnly && d.status !== "removed" && (
                <div className="tenancy-actions">
                  {platform && d.needsApproval && !d.approvedAt && (
                    <button
                      type="button"
                      className="primary"
                      disabled={!!busy}
                      onClick={() => void approve(d)}
                    >
                      <ShieldCheck size={16} aria-hidden="true" /> Approve
                    </button>
                  )}
                  {!platform && d.status === "pending" && (
                    <button
                      type="button"
                      className="primary"
                      disabled={!!busy}
                      onClick={() => void verify(d)}
                    >
                      <RefreshCw size={16} aria-hidden="true" /> Verify
                    </button>
                  )}
                  <button
                    type="button"
                    className="danger"
                    disabled={!!busy}
                    onClick={() => void remove(d)}
                  >
                    <Trash2 size={16} aria-hidden="true" />{" "}
                    {platform ? "Disconnect" : "Remove"}
                  </button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** GetStarted is the getting started list on a new tenant's Overview, for
 * its Owners and Admins, until every step is done or one dismisses it. */
export function GetStarted({
  readOnly,
  onOpen,
}: {
  readOnly: boolean;
  onOpen: (tab: string) => void;
}) {
  const [list, setList] = useState<Onboarding | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Onboarding>("/tenant/onboarding")
      .then(setList)
      .catch(() => setList(null));
  }, []);
  if (!list || list.dismissed || list.done || list.steps.length === 0)
    return null;
  async function dismiss() {
    try {
      setList(
        await api<Onboarding>("/tenant/onboarding", "PUT", { dismissed: true }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const done = list.steps.filter((s) => s.done).length;
  return (
    <section className="panel tenancy-panel" aria-labelledby="start-title">
      <div className="tenancy-panel-head">
        <h2 id="start-title">Get Started</h2>
        {!readOnly && (
          <button type="button" onClick={() => void dismiss()}>
            <X size={16} aria-hidden="true" /> Dismiss
          </button>
        )}
      </div>
      <p className="help-text">
        {done} of {list.steps.length} done. Each step is checked from what the
        tenant has, whoever did it.
      </p>
      <ErrorBox error={error} />
      <ol className="tenancy-steps">
        {list.steps.map((s) => (
          <li key={s.key} className={s.done ? "done" : undefined}>
            {s.done ? (
              <CheckCircle2 size={18} aria-hidden="true" />
            ) : (
              <Circle size={18} aria-hidden="true" />
            )}
            <span>
              {s.label}
              <span className="sr-only">{s.done ? " (done)" : " (to do)"}</span>
            </span>
            {!s.done && (
              <button
                type="button"
                className="text-button"
                onClick={() => onOpen(s.section.replace("tenant/", ""))}
              >
                Open
              </button>
            )}
          </li>
        ))}
      </ol>
    </section>
  );
}
