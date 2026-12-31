// Create Ads' Video Ads tab: a script in scenes, a picture or video for
// each, a voice, captions and music, put together in the browser (film.ts).
import { useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  Clapperboard,
  Images,
  Mic,
  Play,
  Plus,
  Sparkles,
  Square,
  Trash2,
} from "lucide-react";
import { api } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { invalidateCached } from "../../lib/pagecache";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, TableWrap } from "../../components/ui";
import { Ago, Panel } from "../../components/workspace";
import { BriefForm, NeedsBrand, emptyBrief, useShelves } from "./Create";
import { cannot, film, gather, mix, show, type Parts } from "./film";
import { newId, many, pageHash, sizeName, starts } from "./model";
import {
  AssetPicker,
  EditDialog,
  Media,
  Pick,
  Said,
  Text,
  Thumb,
  Tick,
  Whole,
  blank,
  fileOf,
  maxAge,
  removeKept,
  saveKept,
  sendFile,
  useWork,
} from "./parts";
import type {
  Asset,
  Brand,
  Brief,
  Scene,
  Script,
  Speaker,
  Video,
} from "./types";

const newVideo: Video = {
  ...blank,
  name: "",
  brandId: "",
  sizes: ["story"],
  scenes: [],
  voice: { provider: "", model: "", name: "", style: "" },
  captions: true,
  music: "",
  musicVolume: 20,
  button: "",
  made: [],
};
const newScene = (): Scene => ({
  id: newId(),
  assetId: "",
  shows: "",
  words: "",
  say: "",
  seconds: 3,
  move: "in",
  sound: "",
});

export default function VideoAds({
  open,
  onOpen,
}: {
  open: string;
  onOpen: (id?: string) => void;
}) {
  const shelves = useShelves();
  const read = useList<Video[]>("/advertising/videos", { maxAge });
  const [asking, setAsking] = useState(false);
  const work = useWork();
  const now = read.data?.find((v) => v.id === open);
  if (open && now)
    return (
      <Editor
        key={now.id}
        start={now}
        shelves={shelves}
        onClose={() => onOpen(undefined)}
      />
    );
  return (
    <ListState
      read={shelves.brands}
      loading="Loading brands…"
      empty={<NeedsBrand />}
    >
      <Said {...work} />
      <Panel
        title="Video Ads"
        detail="Scenes from your library, with words, a voice and captions."
        flush
        action={
          <span className="ad-actions">
            <button
              type="button"
              disabled={work.busy}
              onClick={() =>
                void work.run(async () => {
                  const v = await saveKept("videos", {
                    ...newVideo,
                    name: "New Video",
                    brandId: shelves.brands.data?.[0]?.id ?? "",
                    scenes: [newScene()],
                  });
                  invalidateCached("/advertising/videos");
                  onOpen(v.id);
                })
              }
            >
              <Plus size={16} aria-hidden="true" />
              Empty Video
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => setAsking(true)}
            >
              <Sparkles size={16} aria-hidden="true" />
              Write a Script
            </button>
          </span>
        }
      >
        <ListState
          read={read}
          loading="Loading video ads…"
          empty={
            <Empty title="No Video Ads Yet">
              Write a Script gives you scenes to start from. The video is put
              together in your browser.
            </Empty>
          }
        >
          <TableWrap label="Video ads" className="ad-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Scenes</th>
                  <th scope="col">Sizes</th>
                  <th scope="col">Made</th>
                  <th scope="col">Changed</th>
                </tr>
              </thead>
              <tbody>
                {(read.data ?? []).map((v) => (
                  <tr key={v.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="ad-open"
                        onClick={() => onOpen(v.id)}
                      >
                        {v.name}
                      </button>
                    </th>
                    <td>{v.scenes.length}</td>
                    <td>{v.sizes.map(sizeName).join(", ")}</td>
                    <td>{many(v.made.length, "video")}</td>
                    <td>
                      {v.updatedBy}, <Ago at={v.updatedAt} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </ListState>
      </Panel>
      {asking && (
        <EditDialog<Brief & { seconds: number; scenes: number }>
          title="Write a Script"
          saveLabel="Write It"
          medium
          start={{
            ...emptyBrief,
            brandId: shelves.brands.data?.[0]?.id ?? "",
            seconds: 15,
            scenes: 5,
          }}
          save={async (v) => {
            const s = await api<Script>(
              "/advertising/create/script",
              "POST",
              v,
            );
            const made = await saveKept("videos", {
              ...newVideo,
              name: s.name || "New Video",
              brandId: v.brandId,
              scenes: s.scenes,
              button: s.button,
            });
            invalidateCached("/advertising/videos");
            onOpen(made.id);
          }}
          onClose={() => setAsking(false)}
        >
          {(v, set) => (
            <>
              <BriefForm brief={v} set={set} shelves={shelves} />
              <div className="form-grid">
                <Whole
                  label="Seconds"
                  min={6}
                  max={90}
                  value={v.seconds}
                  onChange={(seconds) => set({ seconds })}
                />
                <Whole
                  label="Scenes"
                  min={2}
                  max={12}
                  value={v.scenes}
                  onChange={(scenes) => set({ scenes })}
                />
              </div>
            </>
          )}
        </EditDialog>
      )}
    </ListState>
  );
}

const movements: [Scene["move"], string][] = [
  ["none", "Still"],
  ["in", "Closer"],
  ["out", "Away"],
  ["left", "To the Left"],
  ["right", "To the Right"],
];

function Editor({
  start,
  shelves,
  onClose,
}: {
  start: Video;
  shelves: ReturnType<typeof useShelves>;
  onClose: () => void;
}) {
  const [v, setV] = useState(start),
    [saved, setSaved] = useState(start),
    [picking, setPicking] = useState<{ scene: number } | "music" | null>(null),
    [lengths, setLengths] = useState<Record<string, number>>({}),
    [making, setMaking] = useState<{ size: string; share: number } | null>(
      null,
    ),
    [assets, setAssets] = useState<Record<string, Asset>>({});
  const work = useWork(),
    abort = useRef<AbortController | null>(null);
  useEffect(() => () => abort.current?.abort(), []);
  const speakers = useList<Speaker[]>("/advertising/create/speakers", {
    maxAge,
  });
  const usable = (speakers.data ?? []).filter((s) => s.usable);
  const brand = shelves.brands.data?.find((b) => b.id === v.brandId);
  const set = (change: Partial<Video>) =>
    setV((now) => ({ ...now, ...change }));
  const scene = (i: number, change: Partial<Scene>) =>
    setV((now) => ({
      ...now,
      scenes: now.scenes.map((s, j) => (j === i ? { ...s, ...change } : s)),
    }));
  const move = (i: number, by: number) => {
    const list = [...v.scenes],
      [s] = list.splice(i, 1);
    list.splice(i + by, 0, s);
    set({ scenes: list });
  };
  const dirty = v !== saved;
  const save = async (now = v) => {
    const s = await saveKept("videos", now);
    invalidateCached("/advertising/videos");
    setV(s);
    setSaved(s);
    return s;
  };
  // What each scene shows decides how it is drawn.
  const wanted = [...new Set(v.scenes.map((s) => s.assetId).filter(Boolean))]
    .filter((id) => !assets[id])
    .join(",");
  useEffect(() => {
    if (!wanted) return;
    let gone = false;
    void Promise.allSettled(
      wanted.split(",").map((id) => api<Asset>("/advertising/library/" + id)),
    ).then((list) => {
      if (gone) return;
      setAssets((now) => ({
        ...now,
        ...Object.fromEntries(
          list.flatMap((r) =>
            r.status === "fulfilled" ? [[r.value.id, r.value]] : [],
          ),
        ),
      }));
    });
    return () => {
      gone = true;
    };
  }, [wanted]);
  const kindOf = (id: string) => assets[id]?.kind ?? "image";
  const speaker = usable.find((s) => s.provider === v.voice.provider);
  const speak = async (list: number[]) => {
    let next = v;
    for (const i of list) {
      const s = next.scenes[i];
      const a = await api<Asset>("/advertising/create/speech", "POST", {
        voice: v.voice,
        text: s.say,
        name: `${v.name}, scene ${i + 1}`.slice(0, 200),
      });
      next = {
        ...next,
        scenes: next.scenes.map((x, j) =>
          j === i ? { ...x, sound: a.id } : x,
        ),
      };
      setV(next);
    }
    await save(next);
  };
  const unsaid = v.scenes.flatMap((s, i) => (s.say && !s.sound ? [i] : []));
  const length = starts(
    v.scenes.map((s) => ({
      seconds: s.seconds || 0,
      sound: lengths[s.sound] ?? 0,
    })),
  ).at(-1)!;

  const make = () =>
    work.run(async () => {
      const why = await cannot(!!v.music || v.scenes.some((s) => s.sound));
      if (why) throw new Error(why);
      let now = dirty ? await save() : v;
      const stop = (abort.current = new AbortController());
      const parts = await gather(now, brand, fileOf, kindOf);
      const bundle = newId(),
        made: string[] = [];
      try {
        for (const size of now.sizes) {
          const shape = shelves.catalog?.shapes.find((s) => s.id === size);
          if (!shape) continue;
          setMaking({ size, share: 0 });
          const blob = await film(
            now,
            parts,
            brand,
            shape,
            (share) => setMaking({ size, share }),
            stop.signal,
          );
          const a = await sendFile(blob, {
            name: now.name,
            source: "made",
            bundle,
            size,
            brand: now.brandId,
          });
          made.push(a.id);
        }
      } finally {
        setMaking(null);
        if (made.length)
          now = await save({ ...now, made: [...now.made, ...made] });
      }
    }, "Your video is in the library.");

  return (
    <>
      <div className="ad-bar">
        <button
          type="button"
          onClick={async () => {
            if (
              !dirty ||
              (await confirmAction({
                title: "Leave Without Saving?",
                body: "Your last changes to this video are lost.",
                confirmLabel: "Leave",
                danger: true,
              }))
            )
              onClose();
          }}
        >
          All Video Ads
        </button>
        <span className="ad-grow" />
        <button
          type="button"
          className="danger"
          onClick={async () => {
            if (
              (await confirmAction({
                title: `Delete ${v.name}?`,
                body: "Its script is deleted. Videos already made stay in the library.",
                confirmLabel: "Delete",
                danger: true,
              })) &&
              (await work.run(() => removeKept("videos", v.id)))
            )
              onClose();
          }}
        >
          Delete
        </button>
        <button
          type="button"
          disabled={!dirty || work.busy}
          onClick={() => void work.run(() => save(), "Saved.")}
        >
          Save
        </button>
        <button
          type="button"
          className="primary"
          disabled={work.busy || !v.scenes.length || !v.sizes.length}
          onClick={() => void make()}
        >
          <Clapperboard size={16} aria-hidden="true" />
          Make {many(v.sizes.length, "Video")}
        </button>
      </div>
      <Said {...work} />
      {making && (
        <div className="notice ad-actions" role="status">
          <span className="ad-grow">
            Making {sizeName(making.size)}: {Math.round(making.share * 100)}%.
            Keep this page open and in front.
          </span>
          <button type="button" onClick={() => abort.current?.abort()}>
            Stop
          </button>
        </div>
      )}
      <div className="ad-work ad-work-wide">
        <div className="ad-stack">
          <Panel
            title="Scenes"
            meta={`${many(v.scenes.length, "scene")}, ${Math.round(length)} seconds`}
            action={
              <button
                type="button"
                disabled={v.scenes.length >= 20}
                onClick={() => set({ scenes: [...v.scenes, newScene()] })}
              >
                <Plus size={16} aria-hidden="true" />
                Add Scene
              </button>
            }
          >
            <ol className="ad-scenes">
              {v.scenes.map((s, i) => (
                <li key={s.id}>
                  <div className="ad-scene-side">
                    <button
                      type="button"
                      className="ad-pick"
                      aria-label={`Choose what scene ${i + 1} shows`}
                      onClick={() => setPicking({ scene: i })}
                    >
                      {s.assetId ? (
                        <Thumb id={s.assetId} kind={kindOf(s.assetId)} alt="" />
                      ) : (
                        <span className="ad-thumb ad-thumb-none">
                          <Images size={20} aria-hidden="true" />
                        </span>
                      )}
                    </button>
                    <span className="row-actions">
                      <button
                        type="button"
                        className="icon-button"
                        disabled={i === 0}
                        aria-label={`Move scene ${i + 1} up`}
                        onClick={() => move(i, -1)}
                      >
                        <ArrowUp size={16} />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        disabled={i === v.scenes.length - 1}
                        aria-label={`Move scene ${i + 1} down`}
                        onClick={() => move(i, 1)}
                      >
                        <ArrowDown size={16} />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove scene ${i + 1}`}
                        onClick={() =>
                          set({ scenes: v.scenes.filter((_, j) => j !== i) })
                        }
                      >
                        <Trash2 size={16} />
                      </button>
                    </span>
                  </div>
                  <div>
                    <Text
                      label={`Scene ${i + 1}: Words on Screen`}
                      max={200}
                      value={s.words}
                      onChange={(words) => scene(i, { words })}
                    />
                    <Text
                      label="Read Aloud"
                      rows={2}
                      max={1000}
                      value={s.say}
                      onChange={(say) => scene(i, { say, sound: "" })}
                    />
                    <Text
                      label="What It Shows"
                      max={1000}
                      value={s.shows}
                      onChange={(shows) => scene(i, { shows })}
                      hint="For whoever finds or draws the picture."
                    />
                    <div className="form-grid">
                      <Whole
                        label="Seconds at Least"
                        min={1}
                        max={60}
                        value={s.seconds}
                        onChange={(seconds) => scene(i, { seconds })}
                      />
                      <Pick
                        label="Movement"
                        value={s.move}
                        options={movements}
                        onChange={(m) => scene(i, { move: m })}
                      />
                    </div>
                    {s.sound && (
                      <div className="ad-actions">
                        <audio
                          className="ad-sound"
                          controls
                          preload="metadata"
                          src={fileOf(s.sound)}
                          aria-label={`Voice of scene ${i + 1}`}
                          onLoadedMetadata={(e) => {
                            const d = e.currentTarget.duration;
                            if (Number.isFinite(d))
                              setLengths((now) => ({ ...now, [s.sound]: d }));
                          }}
                        />
                        <button
                          type="button"
                          onClick={() => scene(i, { sound: "" })}
                        >
                          Remove Voice
                        </button>
                      </div>
                    )}
                  </div>
                </li>
              ))}
            </ol>
          </Panel>
          <Panel title="Voice">
            {usable.length === 0 ? (
              <p className="muted">
                No AI provider of yours reads aloud.{" "}
                {speakers.data?.find((s) => s.why)?.why} Add Gemini or an
                OpenAI-compatible server under{" "}
                <a href="#AI%20providers">Providers</a>, or make the video
                without a voice.
              </p>
            ) : (
              <>
                <div className="form-grid">
                  <Pick
                    label="Read By"
                    value={v.voice.provider}
                    options={[
                      ["", "Nobody"],
                      ...usable.map((s) => [s.provider, s.title] as const),
                    ]}
                    onChange={(provider) => {
                      const s = usable.find((x) => x.provider === provider);
                      set({
                        voice: {
                          provider,
                          model: s?.models[0] ?? "",
                          name: s?.voices[0] ?? "",
                          style: v.voice.style,
                        },
                      });
                    }}
                  />
                  {speaker &&
                    (speaker.models.length ? (
                      <Pick
                        label="Model"
                        value={v.voice.model}
                        options={speaker.models.map((m) => [m, m] as const)}
                        onChange={(model) =>
                          set({ voice: { ...v.voice, model } })
                        }
                      />
                    ) : (
                      <Text
                        label="Model"
                        required
                        value={v.voice.model}
                        onChange={(model) =>
                          set({ voice: { ...v.voice, model } })
                        }
                      />
                    ))}
                  {speaker &&
                    (speaker.voices.length ? (
                      <Pick
                        label="Voice"
                        value={v.voice.name}
                        options={speaker.voices.map((m) => [m, m] as const)}
                        onChange={(name) =>
                          set({ voice: { ...v.voice, name } })
                        }
                      />
                    ) : (
                      <Text
                        label="Voice"
                        required
                        value={v.voice.name}
                        onChange={(name) =>
                          set({ voice: { ...v.voice, name } })
                        }
                      />
                    ))}
                  {speaker && (
                    <Text
                      label="How It Sounds"
                      max={200}
                      value={v.voice.style}
                      placeholder="Calm and warm"
                      onChange={(style) =>
                        set({ voice: { ...v.voice, style } })
                      }
                    />
                  )}
                </div>
                {speaker && (
                  <div className="ad-actions">
                    <button
                      type="button"
                      disabled={work.busy || !unsaid.length || !v.voice.name}
                      onClick={() => void work.run(() => speak(unsaid))}
                    >
                      <Mic size={16} aria-hidden="true" />
                      Read {many(unsaid.length, "Scene")} Aloud
                    </button>
                    <p className="muted small ad-grow">
                      The voice is made by AI. Some countries and networks ask
                      you to say so in the ad.
                    </p>
                  </div>
                )}
              </>
            )}
          </Panel>
        </div>
        <div className="ad-stack">
          <Preview
            v={v}
            brand={brand}
            kindOf={kindOf}
            ready={!wanted}
            shape={
              shelves.catalog?.shapes.find((s) => s.id === v.sizes[0]) ?? {
                wide: 1080,
                high: 1920,
              }
            }
          />
          <Panel title="Settings">
            <Text
              label="Name"
              required
              max={120}
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <Pick
              label="Brand"
              value={v.brandId}
              onChange={(brandId) => set({ brandId })}
              options={(shelves.brands.data ?? []).map(
                (b) => [b.id, b.name] as const,
              )}
            />
            <Text
              label="Button in the Last Scene"
              max={40}
              value={v.button}
              onChange={(button) => set({ button })}
            />
            <fieldset className="ad-shapes">
              <legend>Sizes</legend>
              {(shelves.catalog?.shapes ?? []).map((s) => (
                <button
                  key={s.id}
                  type="button"
                  aria-pressed={v.sizes.includes(s.id)}
                  onClick={() =>
                    set({
                      sizes: v.sizes.includes(s.id)
                        ? v.sizes.filter((x) => x !== s.id)
                        : [...v.sizes, s.id],
                    })
                  }
                >
                  {s.name} {s.ratio}
                </button>
              ))}
            </fieldset>
            <Tick
              label="Captions of what is said"
              detail="Most people watch without sound."
              checked={v.captions}
              onChange={(captions) => set({ captions })}
            />
            <div className="ad-actions">
              <button type="button" onClick={() => setPicking("music")}>
                {v.music ? "Change Music" : "Add Music"}
              </button>
              {v.music && (
                <button type="button" onClick={() => set({ music: "" })}>
                  Remove Music
                </button>
              )}
            </div>
            {v.music && (
              <>
                <Media asset={{ id: v.music, kind: "audio", name: "Music" }} />
                <Whole
                  label="Music, Percent"
                  min={0}
                  max={100}
                  value={v.musicVolume}
                  onChange={(musicVolume) => set({ musicVolume })}
                  hint="Use only music you have the rights to."
                />
              </>
            )}
          </Panel>
          {v.made.length > 0 && (
            <Panel title="Made">
              <ul className="ad-lines">
                {v.made
                  .slice(-6)
                  .reverse()
                  .map((id) => (
                    <li key={id}>
                      <Media asset={{ id, kind: "video", name: v.name }} />
                      <a href={pageHash("library", { asset: id })}>
                        Open in the Library
                      </a>
                    </li>
                  ))}
              </ul>
            </Panel>
          )}
        </div>
      </div>
      {picking && (
        <AssetPicker
          title={
            picking === "music" ? "Choose Music" : "Choose What the Scene Shows"
          }
          kinds={picking === "music" ? ["audio"] : ["image", "video"]}
          onPick={([a]) => {
            setAssets((now) => ({ ...now, [a.id]: a }));
            if (picking === "music") set({ music: a.id });
            else scene(picking.scene, { assetId: a.id });
          }}
          onClose={() => setPicking(null)}
        />
      )}
    </>
  );
}

// Preview plays the video as it will be, sound included.
function Preview({
  v,
  brand,
  kindOf,
  ready,
  shape,
}: {
  v: Video;
  brand?: Brand;
  kindOf: (id: string) => string;
  ready: boolean;
  shape: { wide: number; high: number };
}) {
  const canvas = useRef<HTMLCanvasElement>(null),
    playing = useRef<{ stop: () => void } | null>(null);
  const [parts, setParts] = useState<Parts | null>(null),
    [error, setError] = useState(""),
    [on, setOn] = useState(false),
    [at, setAt] = useState(0);
  // Loading again only when what is shown or heard changes.
  const what = useMemo(
    () =>
      JSON.stringify([
        v.scenes.map((s) => [s.assetId, s.sound, s.seconds]),
        v.music,
        brand?.logo,
      ]),
    [v.scenes, v.music, brand?.logo],
  );
  const latest = useRef({ v, brand, kindOf });
  latest.current = { v, brand, kindOf };
  useEffect(() => {
    if (!ready) return;
    let gone = false;
    const wait = window.setTimeout(() => {
      const l = latest.current;
      gather(l.v, l.brand, fileOf, l.kindOf).then(
        (p) => {
          if (gone) return;
          setError("");
          setParts(p);
        },
        () => !gone && setError("Something in this video cannot be read."),
      );
    }, 400);
    return () => {
      gone = true;
      window.clearTimeout(wait);
    };
  }, [what, ready]);
  useEffect(() => {
    const g = canvas.current?.getContext("2d");
    if (g && parts && !on) void show(g, v, parts, brand, at);
  }, [v, brand, parts, at, on, shape]);
  useEffect(() => () => playing.current?.stop(), []);
  const length = parts?.starts.at(-1) ?? 0;
  const play = async () => {
    const g = canvas.current?.getContext("2d");
    if (!g || !parts) return;
    const sound = await mix(v, parts),
      c = new AudioContext(),
      s = c.createBufferSource();
    if (sound) {
      s.buffer = sound;
      s.connect(c.destination);
    }
    const from = at >= length - 0.1 ? 0 : at,
      began = c.currentTime;
    if (sound) s.start(0, from);
    let live = true;
    playing.current = {
      stop: () => {
        live = false;
        void c.close();
        setOn(false);
      },
    };
    setOn(true);
    const step = async () => {
      if (!live) return;
      const now = from + c.currentTime - began;
      if (now >= length) {
        setAt(length - 0.05);
        playing.current?.stop();
        return;
      }
      setAt(now);
      await show(g, v, parts, brand, now);
      requestAnimationFrame(() => void step());
    };
    void step();
  };
  return (
    <Panel
      title="Preview"
      action={
        <button
          type="button"
          disabled={!parts || !v.scenes.length}
          onClick={() => (on ? playing.current?.stop() : void play())}
        >
          {on ? (
            <Square size={16} aria-hidden="true" />
          ) : (
            <Play size={16} aria-hidden="true" />
          )}
          {on ? "Stop" : "Play"}
        </button>
      }
    >
      <canvas
        ref={canvas}
        className="ad-screen"
        width={shape.wide / 2}
        height={shape.high / 2}
        role="img"
        aria-label={"Preview of " + v.name}
      />
      <input
        type="range"
        min={0}
        max={Math.max(length - 0.05, 0.1)}
        step={0.05}
        value={Math.min(at, length)}
        disabled={on || !parts}
        aria-label="Moment"
        aria-valuetext={`${at.toFixed(1)} of ${length.toFixed(1)} seconds`}
        onChange={(e) => setAt(e.target.valueAsNumber)}
      />
      {error && <p className="error">{error}</p>}
    </Panel>
  );
}
