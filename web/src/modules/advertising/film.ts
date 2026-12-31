// Puts a video ad together in the browser: scenes drawn on a canvas, their
// voices and the music mixed, and both encoded as an MP4 that every ad
// network takes. Nothing leaves the browser until it is uploaded.
import { ArrayBufferTarget, Muxer } from "mp4-muxer";
import { placed, starts, wrap } from "./model";
import type { Brand, Shape, Video } from "./types";

const FPS = 30,
  RATE = 48_000;

type Ground = {
  source: CanvasImageSource | null;
  width: number;
  height: number;
  video?: HTMLVideoElement;
};
export type Parts = {
  grounds: Ground[];
  sounds: (AudioBuffer | null)[];
  music: AudioBuffer | null;
  logo: Ground | null;
  /** starts are when each scene begins, with the end last. */
  starts: number[];
};

async function picture(url: string): Promise<Ground> {
  const img = new Image();
  img.src = url;
  await img.decode();
  return {
    source: img,
    width: img.naturalWidth,
    height: img.naturalHeight,
  };
}

const once = (el: HTMLMediaElement, event: string) =>
  new Promise<void>((done, fail) => {
    el.addEventListener(event, () => done(), { once: true });
    el.addEventListener(
      "error",
      () => fail(new Error("A video cannot be read")),
      {
        once: true,
      },
    );
  });

async function clipOf(url: string): Promise<Ground> {
  const video = document.createElement("video");
  video.muted = true;
  video.playsInline = true;
  video.preload = "auto";
  video.src = url;
  await once(video, "loadeddata");
  return {
    source: video,
    width: video.videoWidth,
    height: video.videoHeight,
    video,
  };
}

async function sound(url: string) {
  const res = await fetch(url, { credentials: "same-origin" });
  if (!res.ok) throw new Error("A sound cannot be read");
  return new OfflineAudioContext(2, RATE, RATE).decodeAudioData(
    await res.arrayBuffer(),
  );
}

/** gather loads what a video is made of. kindOf says what an asset is. */
export async function gather(
  v: Video,
  brand: Brand | undefined,
  fileOf: (id: string) => string,
  kindOf: (id: string) => string,
): Promise<Parts> {
  const sounds = await Promise.all(
    v.scenes.map((s) => (s.sound ? sound(fileOf(s.sound)) : null)),
  );
  return {
    grounds: await Promise.all(
      v.scenes.map((s) =>
        !s.assetId
          ? { source: null, width: 1, height: 1 }
          : kindOf(s.assetId) === "video"
            ? clipOf(fileOf(s.assetId))
            : picture(fileOf(s.assetId)),
      ),
    ),
    sounds,
    music: v.music ? await sound(fileOf(v.music)) : null,
    logo: brand?.logo ? await picture(fileOf(brand.logo)) : null,
    starts: starts(
      v.scenes.map((s, i) => ({
        seconds: s.seconds,
        sound: sounds[i]?.duration ?? 0,
      })),
    ),
  };
}

const ink = (hex: string) => {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
  return (r * 299 + g * 587 + b * 114) / 1000 > 140 ? "#111111" : "#ffffff";
};

function words(
  g: CanvasRenderingContext2D,
  text: string,
  size: number,
  weight: number,
  top: (height: number) => number,
  colors: { ground: string; ink: string },
  font: string,
) {
  const w = g.canvas.width;
  g.font = `${weight} ${size}px ${font}`;
  g.textAlign = "center";
  g.textBaseline = "middle";
  const lines = wrap(text, w * 0.8, (t) => g.measureText(t).width),
    row = size * 1.35,
    height = lines.length * row + size * 0.6;
  let y = top(height);
  g.fillStyle = colors.ground;
  const wide =
    Math.max(...lines.map((l) => g.measureText(l).width)) + size * 1.2;
  g.beginPath();
  g.roundRect((w - wide) / 2, y, wide, height, size * 0.35);
  g.fill();
  g.fillStyle = colors.ink;
  y += size * 0.3 + row / 2;
  for (const l of lines) {
    g.fillText(l, w / 2, y, w * 0.86);
    y += row;
  }
}

/** paint draws the moment at of a video. */
export function paint(
  g: CanvasRenderingContext2D,
  v: Video,
  p: Parts,
  brand: Brand | undefined,
  at: number,
) {
  const { width: w, height: h } = g.canvas;
  let i = v.scenes.length - 1;
  while (i > 0 && at < p.starts[i]) i--;
  const s = v.scenes[i];
  g.globalAlpha = 1;
  g.fillStyle = brand?.main ?? "#172027";
  g.fillRect(0, 0, w, h);
  if (!s) return;
  const from = p.starts[i],
    long = p.starts[i + 1] - from,
    part = Math.min(1, Math.max(0, (at - from) / long));
  const ground = p.grounds[i];
  if (ground?.source) {
    const r = placed(ground, { width: w, height: h }, s.move, part);
    g.drawImage(ground.source, r.x, r.y, r.width, r.height);
  }
  const size = Math.round(Math.min(w, h) * 0.066),
    font = `"${brand?.font || "Lexend"}", Lexend, system-ui, sans-serif`,
    main = brand?.main ?? "#172027",
    accent = brand?.accent ?? "#ffffff";
  // The first and last tenths of a tall screen are under the network's own
  // buttons.
  const edge = h > w * 1.5 ? h * 0.14 : h * 0.06;
  // Words come in over a fifth of a second.
  g.globalAlpha = Math.min(1, (at - from) / 0.2 + 0.05);
  if (s.words)
    words(
      g,
      s.words,
      size,
      700,
      () => edge,
      { ground: main, ink: ink(main) },
      font,
    );
  g.globalAlpha = 1;
  const last = i === v.scenes.length - 1;
  let floor = h - edge;
  if (last && v.button) {
    words(
      g,
      v.button,
      size,
      700,
      (height) => (floor -= height),
      { ground: accent, ink: ink(accent) },
      font,
    );
    floor -= size * 0.5;
  }
  if (v.captions && s.say)
    words(
      g,
      s.say,
      Math.round(size * 0.62),
      500,
      (height) => floor - height,
      { ground: "rgba(0,0,0,0.72)", ink: "#ffffff" },
      font,
    );
  if (last && p.logo?.source) {
    const most = Math.min(w, h) * 0.3,
      k = Math.min(most / p.logo.width, most / p.logo.height);
    g.drawImage(
      p.logo.source,
      (w - p.logo.width * k) / 2,
      (h - p.logo.height * k) / 2,
      p.logo.width * k,
      p.logo.height * k,
    );
  }
}

/** show moves the videos of the scenes to a moment, then paints it. */
export async function show(
  g: CanvasRenderingContext2D,
  v: Video,
  p: Parts,
  brand: Brand | undefined,
  at: number,
) {
  for (const [i, ground] of p.grounds.entries()) {
    const clip = ground.video;
    if (!clip || at < p.starts[i] || at >= p.starts[i + 1]) continue;
    const want = (at - p.starts[i]) % Math.max(0.1, clip.duration || 0.1);
    if (Math.abs(clip.currentTime - want) > 0.5 / FPS) {
      const there = once(clip, "seeked");
      clip.currentTime = want;
      await there;
    }
  }
  paint(g, v, p, brand, at);
}

/** mix puts the voices and the music under each other. */
export async function mix(v: Video, p: Parts) {
  const length = p.starts[p.starts.length - 1];
  if (!p.music && !p.sounds.some(Boolean)) return null;
  const c = new OfflineAudioContext(2, Math.ceil(length * RATE), RATE);
  p.sounds.forEach((b, i) => {
    if (!b) return;
    const s = c.createBufferSource();
    s.buffer = b;
    s.connect(c.destination);
    s.start(p.starts[i]);
  });
  if (p.music) {
    const s = c.createBufferSource(),
      gain = c.createGain();
    s.buffer = p.music;
    s.loop = true;
    const loud = v.musicVolume / 100;
    gain.gain.setValueAtTime(loud, 0);
    gain.gain.setValueAtTime(loud, Math.max(0, length - 1));
    gain.gain.linearRampToValueAtTime(0, length);
    s.connect(gain).connect(c.destination);
    s.start(0);
  }
  return c.startRendering();
}

const h264 = ["avc1.640028", "avc1.4d0028", "avc1.420028"];

/** cannot says why this browser makes no video, or nothing. */
export async function cannot(sounds: boolean) {
  const other =
    "Open this page in Chrome or Edge on Windows or macOS, or in Safari.";
  if (!isSecureContext)
    return "Browsers make videos only on a secure page. Open WeManageIt at its https address.";
  if (typeof VideoEncoder === "undefined")
    return "This browser cannot make videos. " + other;
  if (!(await codecFor(1080, 1920)))
    return "This browser cannot write MP4 video. " + other;
  if (
    sounds &&
    (typeof AudioEncoder === "undefined" ||
      !(await AudioEncoder.isConfigSupported(aac)).supported)
  )
    return "This browser cannot write the sound ad networks take. " + other;
  return "";
}

const aac = {
  codec: "mp4a.40.2",
  sampleRate: RATE,
  numberOfChannels: 2,
  bitrate: 160_000,
};

async function codecFor(width: number, height: number) {
  for (const codec of h264) {
    const config = {
      codec,
      width,
      height,
      framerate: FPS,
      bitrate: 6_000_000,
    };
    if ((await VideoEncoder.isConfigSupported(config)).supported) return config;
  }
  return null;
}

/** film makes the MP4 of one size. */
export async function film(
  v: Video,
  p: Parts,
  brand: Brand | undefined,
  shape: Pick<Shape, "wide" | "high">,
  progress: (share: number) => void,
  stop: AbortSignal,
) {
  const canvas = document.createElement("canvas");
  canvas.width = shape.wide;
  canvas.height = shape.high;
  const g = canvas.getContext("2d")!;
  const config = await codecFor(shape.wide, shape.high);
  if (!config) throw new Error("This browser cannot make a video of this size");
  const audio = await mix(v, p);
  const target = new ArrayBufferTarget();
  const muxer = new Muxer({
    target,
    fastStart: "in-memory",
    video: { codec: "avc", width: shape.wide, height: shape.high },
    ...(audio && {
      audio: { codec: "aac", sampleRate: RATE, numberOfChannels: 2 },
    }),
  });
  let failed: Error | null = null;
  const error = (e: DOMException) => (failed ??= e);
  const video = new VideoEncoder({
    output: (chunk, meta) => muxer.addVideoChunk(chunk, meta),
    error,
  });
  let sounds: AudioEncoder | null = null;
  try {
    video.configure(config);
    if (audio) {
      sounds = new AudioEncoder({
        output: (chunk, meta) => muxer.addAudioChunk(chunk, meta),
        error,
      });
      sounds.configure(aac);
      const step = RATE; // a second at a time
      for (let at = 0; at < audio.length; at += step) {
        const n = Math.min(step, audio.length - at),
          data = new Float32Array(n * 2);
        for (const c of [0, 1])
          data.set(audio.getChannelData(c).subarray(at, at + n), c * n);
        const block = new AudioData({
          format: "f32-planar",
          sampleRate: RATE,
          numberOfFrames: n,
          numberOfChannels: 2,
          timestamp: Math.round((at / RATE) * 1e6),
          data,
        });
        sounds.encode(block);
        block.close();
      }
    }
    const frames = Math.ceil(p.starts[p.starts.length - 1] * FPS);
    for (let i = 0; i < frames; i++) {
      stop.throwIfAborted();
      if (failed) throw failed;
      await show(g, v, p, brand, i / FPS);
      const frame = new VideoFrame(canvas, {
        timestamp: Math.round((i / FPS) * 1e6),
        duration: Math.round(1e6 / FPS),
      });
      video.encode(frame, { keyFrame: i % (FPS * 2) === 0 });
      frame.close();
      // Leave room for the page, and do not pile up frames.
      while (video.encodeQueueSize > 8 && !failed)
        await new Promise((r) => setTimeout(r, 4));
      if (i % 10 === 0) {
        progress(i / frames);
        await new Promise((r) => setTimeout(r));
      }
    }
    await video.flush();
    await sounds?.flush();
    if (failed) throw failed;
    muxer.finalize();
    progress(1);
    return new Blob([target.buffer], { type: "video/mp4" });
  } finally {
    if (video.state !== "closed") video.close();
    if (sounds && sounds.state !== "closed") sounds.close();
  }
}
