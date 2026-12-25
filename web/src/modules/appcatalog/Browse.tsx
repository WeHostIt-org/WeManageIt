import { useState } from "react";
import { Download, Search } from "lucide-react";
import { ListState } from "../../components/ListState";
import { Empty } from "../../components/ui";
import type { Environment } from "../../lib/api";
import type { Read } from "../../lib/liststate";
import { AppIcon } from "./icons";
import { Signed } from "./fields";
import InstallDialog from "./InstallDialog";
import type { Card, Installation, Listing } from "./types";

const title = (s: string) => s.slice(0, 1).toUpperCase() + s.slice(1);

export default function Browse({
  read,
  environments,
  installed,
  onStarted,
}: {
  read: Read<Listing>;
  environments: Environment[];
  installed: Installation[];
  onStarted: (id: string, jobId: string, text: string) => void;
}) {
  const [search, setSearch] = useState(""),
    [category, setCategory] = useState(""),
    [chosen, setChosen] = useState<Card | null>(null);
  const apps = read.data?.apps ?? [];
  const used = (read.data?.categories ?? []).filter((c) =>
    apps.some((a) => a.categories.includes(c)),
  );
  const words = search.toLowerCase();
  const shown = apps.filter(
    (a) =>
      (!category || a.categories.includes(category)) &&
      `${a.name} ${a.summary}`.toLowerCase().includes(words),
  );
  return (
    <section className="rpanel" aria-labelledby="catalog-apps-title">
      <header>
        <h2 id="catalog-apps-title">Apps</h2>
        <div className="rpanel-aside app-filters">
          <label className="app-search">
            <Search size={16} aria-hidden="true" />
            <input
              aria-label="Search apps"
              placeholder="Search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </label>
          <select
            aria-label="Category"
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            <option value="">All categories</option>
            {used.map((c) => (
              <option key={c} value={c}>
                {title(c)}
              </option>
            ))}
          </select>
        </div>
      </header>
      <ListState
        read={read}
        loading="Loading apps…"
        empty={<Empty title="No Apps">No catalog has an app to install.</Empty>}
      >
        <ul className="app-list">
          {shown.map((a) => (
            <li key={a.source + "/" + a.id}>
              <AppIcon name={a.icon} />
              <div className="app-text">
                <strong>{a.name}</strong>
                <span>{a.summary}</span>
                <small>
                  {a.version} · {a.catalog} · {a.licence}
                  {a.installed > 0 && ` · ${a.installed} installed`}
                </small>
                <small>
                  <Signed signed={a.signed} />
                </small>
                {a.warnings > 0 && (
                  <small className="status-text warn">
                    {a.warnings === 1
                      ? "1 risk to accept"
                      : `${a.warnings} risks to accept`}
                  </small>
                )}
              </div>
              <button
                type="button"
                aria-label={"Install " + a.name}
                onClick={() => setChosen(a)}
              >
                <Download size={16} aria-hidden="true" />
                Install
              </button>
            </li>
          ))}
          {shown.length === 0 && (
            <li className="muted">
              Nothing matches.{" "}
              <button
                type="button"
                className="text-button"
                onClick={() => {
                  setSearch("");
                  setCategory("");
                }}
              >
                Clear Filters
              </button>
            </li>
          )}
        </ul>
      </ListState>
      {chosen && (
        <InstallDialog
          card={chosen}
          environments={environments}
          installed={installed}
          onClose={() => setChosen(null)}
          onStarted={(id, jobId, text) => {
            setChosen(null);
            onStarted(id, jobId, text);
          }}
        />
      )}
    </section>
  );
}
