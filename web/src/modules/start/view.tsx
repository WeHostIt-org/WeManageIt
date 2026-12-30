import { useId } from "react";
import { ExternalLink } from "lucide-react";
import { Ago, Panel, Status } from "../../components/workspace";
import { Empty } from "../../components/ui";
import { appIcons } from "../appcatalog/icons";
import {
  matches,
  statusWords,
  target,
  widgetPages,
  widgetTitles,
  type Definition,
  type Live,
  type Tile,
  type TileStatus,
  type WidgetView,
} from "./types";
import { Gauges, Month } from "./widgets";

/** TileIcon shows a built-in icon, a small image, or the title's first
 * letter. Images are data: addresses Core checked, never a site's. */
export function TileIcon({ tile }: { tile: Pick<Tile, "icon" | "title"> }) {
  const Icon = appIcons[tile.icon];
  return (
    <span className="app-logo start-icon" aria-hidden="true">
      {/^data:image\/(png|jpeg|gif|webp|x-icon);base64,/.test(tile.icon) ? (
        <img src={tile.icon} alt="" width={24} height={24} />
      ) : Icon ? (
        <Icon size={20} />
      ) : (
        <b>{(tile.title.trim()[0] ?? "?").toUpperCase()}</b>
      )}
    </span>
  );
}

function TileCard({ tile, status }: { tile: Tile; status?: TileStatus }) {
  const to = target(tile.url),
    [tone, label] = statusWords(status?.state ?? "");
  const body = (
    <>
      <TileIcon tile={tile} />
      <span className="start-words">
        <span className="start-title">
          {tile.title}
          {to?.outside && (
            <>
              <ExternalLink size={14} aria-hidden="true" />
              <span className="sr-only"> (opens in a new tab)</span>
            </>
          )}
        </span>
        {tile.note && <span className="start-note">{tile.note}</span>}
        {status && (
          <span className="start-state">
            <Status tone={tone}>{label}</Status>
            {status.state === "up" && status.latencyMs !== null && (
              <span className="start-note">{status.latencyMs} ms</span>
            )}
          </span>
        )}
      </span>
    </>
  );
  return to ? (
    <a
      className="start-tile"
      href={to.href}
      {...(to.outside
        ? { target: "_blank", rel: "noopener noreferrer" }
        : undefined)}
    >
      {body}
    </a>
  ) : (
    <div className="start-tile">{body}</div>
  );
}

function WidgetPanel({
  widget,
  wall,
  at,
}: {
  widget: WidgetView;
  wall: boolean;
  at: string;
}) {
  const title = widget.title || widgetTitles[widget.kind];
  const page = widgetPages[widget.kind];
  return (
    <Panel
      title={title}
      className="start-widget"
      action={
        !wall && page && widget.state === "ok" ? (
          <a className="button" href={page} aria-label={"Open " + title}>
            Open
          </a>
        ) : undefined
      }
    >
      {widget.kind === "announcement" ? (
        <p className="start-announcement">{widget.summary}</p>
      ) : (
        <p>
          <Status tone={widget.state === "ok" ? widget.tone : "unknown"}>
            {widget.summary}
          </Status>
        </p>
      )}
      {widget.kind === "gauges" && <Gauges servers={widget.servers} />}
      {widget.kind === "calendar" && widget.state === "ok" && (
        <Month events={widget.events} at={at} />
      )}
      {widget.items.length > 0 && (
        <ul className="start-lines">
          {widget.items.map((i, n) => (
            <li key={n}>
              <span>{i.label}</span>
              <span className="start-note">
                {i.detail}
                {i.detail && i.at && ", "}
                {i.at && <Ago at={i.at} />}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function TileGroup({
  name,
  tiles,
  live,
}: {
  name: string;
  tiles: Tile[];
  live: Live | null;
}) {
  const id = useId();
  return (
    <section aria-labelledby={name ? id : undefined} className="start-group">
      {name && <h2 id={id}>{name}</h2>}
      <ul>
        {tiles.map((t) => (
          <li key={t.id}>
            <TileCard tile={t} status={live?.statuses[t.id]} />
          </li>
        ))}
      </ul>
    </section>
  );
}

/** PageView draws a page: its widgets, then its groups of tiles. */
export default function PageView({
  definition,
  live,
  search = "",
  wall = false,
}: {
  definition: Definition;
  live: Live | null;
  search?: string;
  wall?: boolean;
}) {
  const groups = [
    ...definition.groups,
    ...(live?.auto.length
      ? [{ name: "Installed Apps", tiles: live.auto }]
      : []),
  ]
    .map((g) => ({ ...g, tiles: g.tiles.filter((t) => matches(t, search)) }))
    .filter((g) => g.tiles.length > 0);
  return (
    <div className={"start-view " + definition.density}>
      {!search && live && live.widgets.length > 0 && (
        <div className="start-widgets">
          {live.widgets.map((w, i) => (
            <WidgetPanel key={i} widget={w} wall={wall} at={live.at} />
          ))}
        </div>
      )}
      {groups.map((g, i) => (
        <TileGroup key={i} name={g.name} tiles={g.tiles} live={live} />
      ))}
      {search && groups.length === 0 && (
        <Empty title="No Matches">No tile on this page matches.</Empty>
      )}
    </div>
  );
}
