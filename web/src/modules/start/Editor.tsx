import { useRef, useState } from "react";
import { GripVertical, Plus } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Empty, Field } from "../../components/ui";
import { AddTiles, TileDialog } from "./tiles";
import {
  hostOf,
  move,
  moveTile,
  type Definition,
  type Group,
  type Tile,
} from "./types";
import { TileIcon } from "./view";

type Dialog =
  | { kind: "find"; group: number }
  | { kind: "tile"; group: number; tile?: Tile }
  | null;

/** Editor arranges groups and tiles: by dragging, or with the same moves in
 * each menu for the keyboard. Nothing is saved here. */
export default function Editor({
  definition,
  onChange,
  tenant = false,
  pageId,
}: {
  definition: Definition;
  onChange: (d: Definition) => void;
  /** tenant leaves out what only the platform has: monitors, and finding
   * apps on its servers. */
  tenant?: boolean;
  /** pageId is the page being changed, whose editors may look at sites. */
  pageId?: string;
}) {
  const [dialog, setDialog] = useState<Dialog>(null),
    [said, setSaid] = useState("");
  const dragged = useRef("");
  const groups = definition.groups;
  const set = (g: Group[], text = "") => {
    onChange({ ...definition, groups: g });
    setSaid(text);
  };
  const title = (g: Group, i: number) => g.name || `Group ${i + 1}`;
  const edit = (i: number, g: Partial<Group>) =>
    set(groups.map((x, n) => (n === i ? { ...x, ...g } : x)));
  const drop = (group: number, at: number) => {
    if (dragged.current) set(moveTile(groups, dragged.current, group, at));
    dragged.current = "";
  };
  const tileMoves = (t: Tile, i: number, g: number): RowAction[] => [
    {
      label: "Move Earlier",
      disabled: i === 0,
      reason: "It is the first",
      onSelect: () =>
        set(
          moveTile(groups, t.id, g, i - 1),
          `${t.title} is now number ${i} in ${title(groups[g], g)}`,
        ),
    },
    {
      label: "Move Later",
      disabled: i === groups[g].tiles.length - 1,
      reason: "It is the last",
      onSelect: () =>
        set(
          moveTile(groups, t.id, g, i + 1),
          `${t.title} is now number ${i + 2} in ${title(groups[g], g)}`,
        ),
    },
    ...groups.flatMap((to, n) =>
      n === g
        ? []
        : [
            {
              label: "Move To " + title(to, n),
              onSelect: () =>
                set(
                  moveTile(groups, t.id, n, to.tiles.length),
                  `${t.title} is now in ${title(to, n)}`,
                ),
            },
          ],
    ),
    {
      label: "Remove",
      danger: true,
      onSelect: () =>
        edit(g, { tiles: groups[g].tiles.filter((x) => x.id !== t.id) }),
    },
  ];
  return (
    <div className="start-editor">
      <p className="sr-only" role="status">
        {said}
      </p>
      {groups.map((g, i) => (
        <section
          key={i}
          className="rpanel"
          aria-label={title(g, i)}
          onDragOver={(e) => dragged.current && e.preventDefault()}
          onDrop={() => drop(i, g.tiles.length)}
        >
          <header>
            <Field label="Group Name">
              <input
                value={g.name}
                maxLength={80}
                placeholder="Optional"
                onChange={(e) => edit(i, { name: e.target.value })}
              />
            </Field>
            <div className="rpanel-aside">
              {!tenant && (
                <button
                  type="button"
                  onClick={() => setDialog({ kind: "find", group: i })}
                >
                  Find Apps
                </button>
              )}
              <button
                type="button"
                onClick={() => setDialog({ kind: "tile", group: i })}
              >
                <Plus size={16} aria-hidden="true" /> Add Link
              </button>
              <RowMenu
                label={title(g, i)}
                actions={[
                  {
                    label: "Move Up",
                    disabled: i === 0,
                    reason: "It is the first",
                    onSelect: () =>
                      set(move(groups, i, i - 1), `${title(g, i)} moved up`),
                  },
                  {
                    label: "Move Down",
                    disabled: i === groups.length - 1,
                    reason: "It is the last",
                    onSelect: () =>
                      set(move(groups, i, i + 1), `${title(g, i)} moved down`),
                  },
                  {
                    label: "Remove Group",
                    danger: true,
                    onSelect: () => set(groups.filter((_, n) => n !== i)),
                  },
                ]}
              />
            </div>
          </header>
          {g.tiles.length === 0 ? (
            <Empty title="No Tiles">
              Add a link{tenant ? "" : ", or find the apps you already run"}.
            </Empty>
          ) : (
            <ul className="start-rows">
              {g.tiles.map((t, n) => (
                <li
                  key={t.id}
                  draggable
                  onDragStart={(e) => {
                    dragged.current = t.id;
                    e.dataTransfer.effectAllowed = "move";
                  }}
                  onDragEnd={() => (dragged.current = "")}
                  onDragOver={(e) => dragged.current && e.preventDefault()}
                  onDrop={(e) => {
                    e.stopPropagation();
                    drop(i, n);
                  }}
                >
                  <GripVertical size={16} aria-hidden="true" />
                  <TileIcon tile={t} />
                  <span className="start-words">
                    <span className="start-title">{t.title}</span>
                    <span className="start-note">
                      {hostOf(t.url)}
                      {t.note && `, ${t.note}`}
                    </span>
                  </span>
                  <ActionGroup
                    target={t.title}
                    main={[
                      {
                        label: "Edit",
                        onSelect: () =>
                          setDialog({ kind: "tile", group: i, tile: t }),
                      },
                    ]}
                    more={tileMoves(t, n, i)}
                  />
                </li>
              ))}
            </ul>
          )}
        </section>
      ))}
      <button
        type="button"
        className="start-add"
        onClick={() => set([...groups, { name: "", tiles: [] }])}
      >
        <Plus size={16} aria-hidden="true" /> Add Group
      </button>
      {dialog?.kind === "tile" && (
        <TileDialog
          tile={dialog.tile}
          tenant={tenant}
          pageId={pageId}
          onClose={() => setDialog(null)}
          onDone={(t) => {
            const old = dialog.tile;
            edit(dialog.group, {
              tiles: old
                ? groups[dialog.group].tiles.map((x) =>
                    x.id === old.id ? t : x,
                  )
                : [...groups[dialog.group].tiles, t],
            });
            setDialog(null);
          }}
        />
      )}
      {dialog?.kind === "find" && (
        <AddTiles
          have={groups.flatMap((x) => x.tiles.map((t) => t.url))}
          onClose={() => setDialog(null)}
          onDone={(tiles) => {
            edit(dialog.group, {
              tiles: [...groups[dialog.group].tiles, ...tiles],
            });
            setDialog(null);
          }}
        />
      )}
    </div>
  );
}
