// Default Favourites (docs/QUICK-ACCESS.md): favourites an administrator
// gives everyone, a group or one person, with the same Applies To as
// Sections, shown under them in Identity & Access. Each person receives a
// default once; one they remove never comes back. Changes are audited.
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Pin, Star, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { isView, pageOfKey, safeHref } from "../../lib/quickaccess";
import { sectionCatalogue } from "../../lib/sections";
import { areaTitle, navTitle, pageTitle } from "../../lib/workspaces";
import { ErrorBox, Field, TableWrap } from "../../components/ui";
import { AppliesTo, type Target } from "./Sections";

export type QuickAccessDefault = {
  id: string;
  scope: Target["scope"];
  scopeId: string;
  scopeName?: string;
  kind: "page" | "view";
  pageKey: string;
  href?: string;
  label?: string;
  position: number;
};

export function QuickAccessDefaults({
  people,
}: {
  people: { id: string; username: string }[];
}) {
  // A favourite is a page; a workspace's own tab of one is a view of it.
  const catalogue = useMemo(
    () =>
      sectionCatalogue().map((e) => ({
        ...e,
        pages: e.pages.filter((p) => !p.copy),
      })),
    [],
  );
  const [defaults, setDefaults] = useState<QuickAccessDefault[] | null>(null);
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  const [target, setTarget] = useState<Target>({ scope: "instance", id: "" });
  const [pageKey, setPageKey] = useState("");
  const [href, setHref] = useState("");
  const [label, setLabel] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    void Promise.all([
      api<{ defaults: QuickAccessDefault[] }>("/quick-access/defaults"),
      api<{ id: string; name: string }[]>("/iam/groups").catch(() => []),
    ])
      .then(([d, g]) => {
        setDefaults(d.defaults ?? []);
        setGroups(g.map(({ id, name }) => ({ id, name })));
      })
      .catch((e) => setError(message(e)));
  }, []);
  const shown = (defaults ?? []).filter(
    (d) => d.scope === target.scope && (d.scopeId ?? "") === target.id,
  );
  const counts = (scope: string, id: string) =>
    (defaults ?? []).filter((d) => d.scope === scope && d.scopeId === id)
      .length;
  const name = (d: QuickAccessDefault) => {
    const page = pageOfKey(d.pageKey);
    return d.label || (page ? pageTitle(page) : d.pageKey);
  };
  const linkProblem =
    href.trim() && !safeHref(href.trim())
      ? "Use a link inside WeManageIt, starting with #, such as #observe/explore?…"
      : "";
  async function change(
    work: () => Promise<{ defaults: QuickAccessDefault[] }>,
    done: string,
  ) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      setDefaults((await work()).defaults ?? []);
      setNotice(done);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  async function add(e: FormEvent) {
    e.preventDefault();
    if (!pageKey || linkProblem) return;
    const link = href.trim();
    const ok = await change(
      () =>
        api("/quick-access/defaults", "POST", {
          scope: target.scope,
          scopeId: target.id,
          kind: link ? "view" : "page",
          pageKey,
          ...(link ? { href: link } : {}),
          label: label.trim(),
        }),
      "Added.",
    );
    if (ok) {
      setHref("");
      setLabel("");
    }
  }
  return (
    <section
      className="panel sections-policies quick-defaults"
      aria-labelledby="quick-defaults"
    >
      <h3 id="quick-defaults">
        <Star size={20} aria-hidden="true" />
        Default Favourites
      </h3>
      <p className="help-text">
        Favourites to start people with. Each person receives one once, the next
        time they open WeManageIt; one they remove is not added again.
      </p>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <AppliesTo
        target={target}
        groups={groups}
        people={people}
        counts={counts}
        onChange={(t) => {
          setTarget(t);
          setNotice("");
        }}
      />
      {defaults === null ? (
        <p className="muted">Loading…</p>
      ) : shown.length === 0 ? (
        <p className="muted">No default favourites for them.</p>
      ) : (
        <TableWrap label="Default Favourites">
          <table className="sections-table">
            <thead>
              <tr>
                <th scope="col">Favourite</th>
                <th scope="col">Page</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((d) => {
                const page = pageOfKey(d.pageKey);
                return (
                  <tr key={d.id}>
                    <th scope="row">
                      {isView(d) ? (
                        <>
                          <Pin
                            className="qa-pin"
                            size={14}
                            aria-hidden="true"
                          />
                          <span className="sr-only">Pinned View: </span>
                        </>
                      ) : null}
                      {name(d)}
                      {d.href && (
                        <small className="muted quick-default-link">
                          {d.href}
                        </small>
                      )}
                    </th>
                    <td>
                      {page
                        ? `${areaTitle(catalogue.find((c) => c.pages.some((p) => p.key === d.pageKey))?.area ?? "Overview")} › ${navTitle(page)}`
                        : d.pageKey}
                    </td>
                    <td>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove ${name(d)} from the defaults`}
                        title="Remove"
                        disabled={busy}
                        onClick={() =>
                          void change(
                            () =>
                              api(
                                "/quick-access/defaults/" +
                                  encodeURIComponent(d.id),
                                "DELETE",
                              ),
                            `Removed ${name(d)}. People who received it keep it.`,
                          )
                        }
                      >
                        <X size={16} aria-hidden="true" />
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      <form className="quick-default-form" onSubmit={(e) => void add(e)}>
        <Field label="Page">
          <select
            value={pageKey}
            required
            onChange={(e) => setPageKey(e.target.value)}
          >
            <option value="">Choose a page</option>
            {catalogue.map((c) => (
              <optgroup key={c.key} label={areaTitle(c.area)}>
                {c.pages.map((p) => (
                  <option key={p.key} value={p.key}>
                    {navTitle(p.page)}
                  </option>
                ))}
              </optgroup>
            ))}
          </select>
        </Field>
        <Field
          label="Link (Optional)"
          hint="A view of that page, such as an Explore query, copied from the address after #."
          error={linkProblem}
        >
          <input
            value={href}
            placeholder="#observe/explore?…"
            maxLength={2000}
            onChange={(e) => setHref(e.target.value)}
          />
        </Field>
        <Field label="Label (Optional)">
          <input
            value={label}
            maxLength={80}
            onChange={(e) => setLabel(e.target.value)}
          />
        </Field>
        <div className="sections-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || !pageKey || !!linkProblem}
          >
            Add Default
          </button>
        </div>
      </form>
    </section>
  );
}
