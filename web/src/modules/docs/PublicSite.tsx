// DW5: a public space's site. Only pages published one by one are served,
// as the revision that was published; later edits stay drafts until they
// are published again. The link audit names what the site leaves out.
import { useContext, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago } from "../../components/workspace";
import type { Space } from "./model";
import { SiteRoutePanel } from "./SiteRoute";
import { InTenant } from "../../lib/in-tenant";

export type PublicSite = {
  configured: boolean;
  enabled: boolean;
  slug: string;
  title: string;
  accent: string;
  footer: string;
  noIndex: boolean;
  hostname: string;
  hostState: "none" | "pending" | "verified" | "failed" | "expired";
  hostRecord?: string;
  hostToken?: string;
  hostError?: string;
  checkedAt?: string;
  gate: "none" | "password" | "signin";
  passwordSet: boolean;
  path: string;
  url: string;
  published: number;
  version: number;
  publishable: boolean;
};

export type PublicPage = {
  pageId: string;
  title: string;
  path: string;
  revision: number;
  publishedRevision: number;
  draft: boolean;
  publishedAt?: string;
  publishedByName?: string;
  blocked?: string;
  issues: string[];
};

const accents: [string, string][] = [
  ["teal", "Teal"],
  ["blue", "Blue"],
  ["violet", "Violet"],
  ["green", "Green"],
  ["orange", "Orange"],
  ["slate", "Slate"],
];

const hostStates: Record<PublicSite["hostState"], string> = {
  none: "",
  pending: "Waiting for Verification",
  verified: "Verified",
  failed: "Not Verified",
  expired: "Claim Expired",
};

/** slugOf is a site address from a space key. */
function slugOf(key: string) {
  const s = key
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return s.length >= 3 ? s.slice(0, 50) : `${s}-docs`;
}

/** PublicSiteDialog sets a space's public site and publishes its pages. */
export function PublicSiteDialog({
  space,
  onClose,
}: {
  space: Space;
  onClose: () => void;
}) {
  const inTenant = useContext(InTenant);
  const [site, setSite] = useState<PublicSite | null>(null);
  const [pages, setPages] = useState<PublicPage[]>([]);
  const [form, setForm] = useState({
    enabled: false,
    slug: slugOf(space.key),
    title: space.name,
    accent: inTenant ? "brand" : "teal",
    footer: "",
    noIndex: false,
    hostname: "",
    gate: "none" as PublicSite["gate"],
    password: "",
  });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [saved, setSaved] = useState("");
  const base = `/docs/spaces/${encodeURIComponent(space.key)}/site`;
  function take(s: PublicSite) {
    setSite(s);
    if (s.configured)
      setForm({
        enabled: s.enabled,
        slug: s.slug,
        title: s.title,
        accent: s.accent,
        footer: s.footer,
        noIndex: s.noIndex,
        hostname: s.hostname,
        gate: s.gate,
        password: "",
      });
  }
  async function loadPages() {
    setPages(await api<PublicPage[]>(`${base}/pages`));
  }
  useEffect(() => {
    api<PublicSite>(base)
      .then((s) => {
        take(s);
        if (s.configured) void loadPages().catch((e) => setError(message(e)));
      })
      .catch((e) => setError(message(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [base]);
  async function save() {
    setBusy("save");
    setError("");
    setSaved("");
    try {
      take(
        await api<PublicSite>(base, "PUT", {
          ...form,
          version: site?.version ?? 0,
        }),
      );
      setSaved("Saved.");
      await loadPages();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function verify() {
    setBusy("verify");
    setError("");
    try {
      take(await api<PublicSite>(`${base}/verify`, "POST"));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function publish(p: PublicPage, on: boolean) {
    setBusy(p.pageId);
    setError("");
    try {
      await api(
        `/docs/pages/${p.pageId}/${on ? "publish" : "unpublish"}`,
        "POST",
        on ? { revision: p.revision } : undefined,
      );
      await loadPages();
      take(await api<PublicSite>(base));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) =>
    setForm((f) => ({ ...f, [k]: v }));
  if (!site)
    return (
      <Modal title="Public Site" onClose={onClose}>
        <ErrorBox error={error} />
      </Modal>
    );
  return (
    <Modal title={`Public Site of ${space.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      <p className="help-text">
        Anyone can read the pages you publish here, without signing in. Each
        page is published as it is now; later edits stay drafts until you
        publish them again. Live blocks, raw HTML and links to pages that are
        not published never reach the site.
      </p>
      {!site.publishable && (
        <p className="docs-site-note" role="note">
          <strong>Not Public:</strong> only a space whose visibility is Public
          can have a site. Change it in Space Settings first.
        </p>
      )}
      {site.configured && site.enabled && site.publishable && (
        <p>
          <span className="docs-import-state">Online</span>{" "}
          <a href={site.url} target="_blank" rel="noopener noreferrer">
            {site.url}
          </a>{" "}
          <span className="docs-muted">
            {site.published === 1
              ? "1 page published"
              : `${site.published} pages published`}
          </span>
        </p>
      )}
      <Field label="Site Title">
        <input
          value={form.title}
          maxLength={120}
          onChange={(e) => set("title", e.target.value)}
        />
      </Field>
      <Field
        label="Address"
        hint={`The site is at /pub/docs/${form.slug || "…"}/ on this server.`}
      >
        <input
          value={form.slug}
          maxLength={50}
          pattern="[a-z0-9][a-z0-9-]{1,48}[a-z0-9]"
          onChange={(e) => set("slug", e.target.value)}
        />
      </Field>
      <Field label="Accent Colour">
        <select
          value={form.accent}
          onChange={(e) => set("accent", e.target.value)}
        >
          {inTenant && <option value="brand">From Your Branding</option>}
          {accents.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Footer" hint="Plain text, at most 300 characters.">
        <input
          value={form.footer}
          maxLength={300}
          onChange={(e) => set("footer", e.target.value)}
        />
      </Field>
      <fieldset className="docs-restricted">
        <legend>Own Host Name</legend>
        <p className="help-text">
          Optional. Point the name at this server through your reverse proxy,
          then add the TXT record below and verify. Until then the site answers
          only at its address here.
        </p>
        <Field label="Host Name" hint="Such as docs.example.com.">
          <input
            value={form.hostname}
            maxLength={253}
            onChange={(e) => set("hostname", e.target.value)}
          />
        </Field>
        {site.hostname && site.hostRecord && (
          <div className="docs-site-host">
            <p>
              <span className="docs-import-state">
                {hostStates[site.hostState]}
              </span>
              {site.checkedAt && (
                <span className="docs-muted">
                  {" "}
                  Checked <Ago at={site.checkedAt} />
                </span>
              )}
            </p>
            {site.hostError && <p className="docs-muted">{site.hostError}</p>}
            {site.hostState !== "verified" && site.hostToken && (
              <dl className="docs-site-record">
                <dt>TXT Record</dt>
                <dd>
                  <code>{site.hostRecord}</code>
                </dd>
                <dt>Value</dt>
                <dd>
                  <code>{site.hostToken}</code>
                </dd>
              </dl>
            )}
            <Button onClick={() => verify()}>Verify Host Name</Button>
          </div>
        )}
        {!inTenant && site.configured && site.hostname && (
          <SiteRoutePanel
            base={base}
            hostVerified={site.hostState === "verified"}
            hostname={site.hostname}
          />
        )}
      </fieldset>
      <fieldset className="docs-restricted">
        <legend>Access</legend>
        <Field label="Readers">
          <select
            value={form.gate}
            onChange={(e) => set("gate", e.target.value as PublicSite["gate"])}
          >
            <option value="none">Anyone</option>
            <option value="password">Anyone with the Password</option>
            <option value="signin">People Signed In to WeManageIt</option>
          </select>
        </Field>
        {form.gate === "signin" && (
          <p className="muted">
            Readers sign in to WeManageIt, with single sign-on where it is set
            up, and stay in for 12 hours. On the site&apos;s own host name they
            are sent to WeManageIt&apos;s public address to sign in.
          </p>
        )}
        {form.gate === "password" && (
          <Field
            label={site.passwordSet ? "New Password" : "Password"}
            hint={
              site.passwordSet
                ? "Leave empty to keep the current one. A new password signs every reader out."
                : "10 to 72 characters."
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              value={form.password}
              maxLength={72}
              onChange={(e) => set("password", e.target.value)}
            />
          </Field>
        )}
        <label className="docs-check">
          <input
            type="checkbox"
            checked={form.noIndex}
            onChange={(e) => set("noIndex", e.target.checked)}
          />{" "}
          Ask Search Engines Not to List the Site
        </label>
      </fieldset>
      <label className="docs-check">
        <input
          type="checkbox"
          checked={form.enabled}
          disabled={!site.publishable && !form.enabled}
          onChange={(e) => set("enabled", e.target.checked)}
        />{" "}
        Site Online
      </label>
      <div className="form-actions">
        <span role="status" className="docs-muted">
          {saved}
        </span>
        <Button onClick={() => save()}>Save Site</Button>
      </div>
      {site.configured && (
        <section aria-labelledby="docs-site-pages">
          <h3 id="docs-site-pages">Pages</h3>
          {pages.length === 0 ? (
            <p className="docs-muted">This space has no pages yet.</p>
          ) : (
            <div className="table-wrap">
              <table className="docs-site-pages">
                <caption className="sr-only">
                  Pages of the space and what the site serves
                </caption>
                <thead>
                  <tr>
                    <th scope="col">Page</th>
                    <th scope="col">State</th>
                    <th scope="col">Link Audit</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {pages.map((p) => (
                    <tr key={p.pageId}>
                      <td>
                        {p.title}
                        <br />
                        <code className="docs-muted">{p.path}</code>
                      </td>
                      <td>
                        {p.blocked ? (
                          <span>Cannot Be Published: {p.blocked}</span>
                        ) : p.publishedRevision === 0 ? (
                          "Not Published"
                        ) : p.draft ? (
                          <>
                            Published (Revision {p.publishedRevision}); Draft
                            Changes Since
                          </>
                        ) : (
                          <>
                            Published
                            {p.publishedAt && (
                              <span className="docs-muted">
                                {" "}
                                <Ago at={p.publishedAt} />
                              </span>
                            )}
                          </>
                        )}
                      </td>
                      <td>
                        {p.issues.length === 0 ? (
                          <span className="docs-muted">Nothing left out</span>
                        ) : (
                          <ul className="docs-site-issues">
                            {p.issues.map((i) => (
                              <li key={i}>{i}</li>
                            ))}
                          </ul>
                        )}
                      </td>
                      <td className="docs-site-actions">
                        {!p.blocked &&
                          (p.publishedRevision === 0 || p.draft) && (
                            <Button
                              disabled={!site.publishable}
                              aria-label={`Publish ${p.title}`}
                              onClick={() => publish(p, true)}
                            >
                              Publish
                            </Button>
                          )}
                        {p.publishedRevision > 0 && (
                          <Button
                            aria-label={`Unpublish ${p.title}`}
                            onClick={() => publish(p, false)}
                          >
                            Unpublish
                          </Button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
