/** A small Guacamole protocol client for Remote Access graphical sessions
 * (docs/REMOTE-ACCESS.md, "Graphical sessions"): it parses instructions,
 * draws them on canvases, and turns mouse and keyboard input into
 * instructions. The same display replays recordings.
 *
 * Everything from the desktop is untrusted: instructions are parsed with
 * size limits, images are decoded by the browser's image decoder only,
 * text is never parsed as HTML, and files are offered with a Save button,
 * never downloaded by themselves. */

export type Instruction = { opcode: string; args: string[] };

/** Limits, matching Core's (internal/guac): one instruction is at most
 * 16 KiB and 128 elements. */
export const maxInstruction = 16 << 10;
export const maxElements = 128;
/** The biggest layer the display allocates, per side. */
export const maxSide = 8192;
/** At most this many layers and buffers at once. */
export const maxLayers = 256;
/** An image is at most this large, once its blobs are joined. */
export const maxImageBytes = 16 << 20;
/** Stream indexes are 0 to 63, as Core allows; at most that many are
 * open at once. */
export const maxStreams = 64;
/** Everything streams hold at once, before they end. */
export const maxBuffered = 64 << 20;
/** An image is at most this many pixels, read from its header before it
 * is decoded. */
export const maxImagePixels = 4096 * 4096;
/** All layers and buffers together are at most this many pixels. */
export const maxCanvasArea = 64 << 20;

/** streamIndex accepts canonical decimal stream indexes 0 to 63 only. */
export function streamIndex(s: string | undefined): boolean {
  return (
    s !== undefined && /^(0|[1-9][0-9]?)$/.test(s) && Number(s) < maxStreams
  );
}

/** StreamIndexes hands out the indexes of streams this page opens (the
 * clipboard and uploads): the lowest free one from 0 to 63, never one
 * still open. An upload waits for the desktop's answer to each part. */
export class StreamIndexes {
  private used = new Set<string>();
  private waiting = new Map<string, (ok: boolean) => void>();
  take(): string | null {
    for (let i = 0; i < maxStreams; i++) {
      const s = String(i);
      if (!this.used.has(s)) {
        this.used.add(s);
        return s;
      }
    }
    return null;
  }
  open(s: string | undefined): boolean {
    return s !== undefined && this.used.has(s);
  }
  /** wait resolves with the next answer for s: true for OK, false for a
   * refusal or no answer within the time. */
  wait(s: string, ms = 30000): Promise<boolean> {
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        this.waiting.delete(s);
        resolve(false);
      }, ms);
      this.waiting.set(s, (ok) => {
        clearTimeout(timer);
        resolve(ok);
      });
    });
  }
  answer(s: string | undefined, ok: boolean): void {
    if (s === undefined) return;
    const w = this.waiting.get(s);
    this.waiting.delete(s);
    w?.(ok);
  }
  release(s: string): void {
    this.used.delete(s);
    this.answer(s, false);
  }
}

/** headOf joins the first n bytes of parts. */
export function headOf(parts: Uint8Array[], n: number): Uint8Array {
  const out = new Uint8Array(
    Math.min(
      n,
      parts.reduce((t, p) => t + p.length, 0),
    ),
  );
  let at = 0;
  for (const p of parts) {
    if (at >= out.length) break;
    const take = p.subarray(0, out.length - at);
    out.set(take, at);
    at += take.length;
  }
  return out;
}

/** imageSize reads a PNG, JPEG or WebP image's width and height from its
 * header, or null when it cannot. */
export function imageSize(
  mime: string,
  b: Uint8Array,
): { width: number; height: number } | null {
  const u32 = (i: number) =>
    ((b[i] << 24) | (b[i + 1] << 16) | (b[i + 2] << 8) | b[i + 3]) >>> 0;
  const u16 = (i: number) => (b[i] << 8) | b[i + 1];
  if (mime === "image/png") {
    if (b.length < 24 || b[0] !== 0x89 || b[1] !== 0x50) return null;
    return { width: u32(16), height: u32(20) };
  }
  if (mime === "image/jpeg") {
    let i = 2;
    while (i + 9 < b.length) {
      if (b[i] !== 0xff) return null;
      const marker = b[i + 1];
      if (
        marker >= 0xc0 &&
        marker <= 0xcf &&
        ![0xc4, 0xc8, 0xcc].includes(marker)
      )
        return { height: u16(i + 5), width: u16(i + 7) };
      i += 2 + u16(i + 2);
    }
    return null;
  }
  if (mime === "image/webp") {
    if (b.length < 30) return null;
    const tag = String.fromCharCode(b[12], b[13], b[14], b[15]);
    if (tag === "VP8X")
      return {
        width: 1 + (b[24] | (b[25] << 8) | (b[26] << 16)),
        height: 1 + (b[27] | (b[28] << 8) | (b[29] << 16)),
      };
    if (tag === "VP8 ")
      return {
        width: (b[26] | (b[27] << 8)) & 0x3fff,
        height: (b[28] | (b[29] << 8)) & 0x3fff,
      };
    if (tag === "VP8L") {
      const bits = b[21] | (b[22] << 8) | (b[23] << 16) | (b[24] << 24);
      return {
        width: (bits & 0x3fff) + 1,
        height: ((bits >> 14) & 0x3fff) + 1,
      };
    }
  }
  return null;
}

/** encode writes one instruction: each element as its length in code
 * points, a dot and its value. */
export function encode(opcode: string, ...args: (string | number)[]): string {
  return (
    [opcode, ...args.map(String)]
      .map((v) => `${[...v].length}.${v}`)
      .join(",") + ";"
  );
}

/** Parser reads instructions from text that may arrive in pieces. A
 * malformed or oversized instruction is an error, never guessed at. */
export class Parser {
  private buf = "";
  constructor(private onInstruction: (i: Instruction) => void) {}

  /** push adds text and handles every whole instruction in it. */
  push(text: string): void {
    this.buf += text;
    let pos = 0;
    for (;;) {
      const r = readOne(this.buf, pos);
      if (r === "partial") break;
      if (typeof r === "string") throw new Error(r);
      pos = r.end;
      this.onInstruction(r.ins);
    }
    this.buf = this.buf.slice(pos);
    if (this.buf.length > maxInstruction * 2)
      throw new Error("An instruction is over the size limit");
  }
}

/** readOne reads the instruction starting at pos. */
function readOne(
  s: string,
  pos: number,
): { ins: Instruction; end: number } | "partial" | string {
  const parts: string[] = [];
  const start = pos;
  for (;;) {
    if (parts.length >= maxElements) return "Too many elements";
    const dot = s.indexOf(".", pos);
    if (dot < 0) {
      if (s.length - pos > 10) return "No length";
      return "partial";
    }
    const lenText = s.slice(pos, dot);
    if (!/^\d{1,8}$/.test(lenText)) return "Bad length";
    const len = Number(lenText);
    if (len > maxInstruction) return "An element is over the size limit";
    // len counts code points: walk them.
    let i = dot + 1;
    for (let n = 0; n < len; n++) {
      if (i >= s.length) return "partial";
      const c = s.codePointAt(i)!;
      i += c > 0xffff ? 2 : 1;
    }
    if (i >= s.length) return "partial";
    parts.push(s.slice(dot + 1, i));
    if (i - start > maxInstruction)
      return "An instruction is over the size limit";
    const sep = s[i];
    pos = i + 1;
    if (sep === ";") break;
    if (sep !== ",") return "Bad separator";
  }
  return { ins: { opcode: parts[0], args: parts.slice(1) }, end: pos };
}

/** base64Bytes decodes a blob, or returns null when it is not base64. */
export function base64Bytes(b64: string): Uint8Array | null {
  try {
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  } catch {
    return null;
  }
}

const keysyms: Record<string, number> = {
  Backspace: 0xff08,
  Tab: 0xff09,
  Enter: 0xff0d,
  Escape: 0xff1b,
  Delete: 0xffff,
  Home: 0xff50,
  ArrowLeft: 0xff51,
  ArrowUp: 0xff52,
  ArrowRight: 0xff53,
  ArrowDown: 0xff54,
  PageUp: 0xff55,
  PageDown: 0xff56,
  End: 0xff57,
  Insert: 0xff63,
  ContextMenu: 0xff67,
  NumLock: 0xff7f,
  CapsLock: 0xffe5,
  ScrollLock: 0xff14,
  Pause: 0xff13,
  PrintScreen: 0xff61,
  ShiftLeft: 0xffe1,
  ShiftRight: 0xffe2,
  ControlLeft: 0xffe3,
  ControlRight: 0xffe4,
  MetaLeft: 0xffeb,
  MetaRight: 0xffec,
  AltLeft: 0xffe9,
  AltRight: 0xfe03,
};

/** keysym is the X11 keysym of a key event, or 0 when it has none. */
export function keysym(e: Pick<KeyboardEvent, "key" | "code">): number {
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(e.key))
    return 0xffbe + Number(e.key.slice(1)) - 1;
  const byCode = keysyms[e.code];
  if (byCode && (e.key.length !== 1 || e.code.startsWith("Shift")))
    return byCode;
  const byKey = keysyms[e.key];
  if (byKey) return byKey;
  if ([...e.key].length === 1) {
    const cp = e.key.codePointAt(0)!;
    if (cp < 0x20) return 0;
    return cp <= 0xff ? cp : 0x01000000 | cp;
  }
  return 0;
}

/** composite is the canvas operation for a Guacamole channel mask. */
export function composite(mask: number): GlobalCompositeOperation {
  switch (mask) {
    case 0x2:
      return "destination-in";
    case 0x3:
      return "destination-out";
    case 0x4:
      return "source-in";
    case 0x6:
      return "source-atop";
    case 0x8:
      return "source-out";
    case 0x9:
      return "destination-atop";
    case 0xa:
      return "xor";
    case 0xb:
      return "destination-over";
    case 0xc:
      return "copy";
    case 0xf:
      return "lighter";
    default:
      return "source-over";
  }
}

type Stream = {
  kind: "img" | "clipboard" | "file" | "audio" | "body";
  layer?: number;
  x?: number;
  y?: number;
  mask?: number;
  mime: string;
  name?: string;
  parts: Uint8Array[];
  bytes: number;
};

export type Offered = { name: string; mime: string; blob: Blob };

export type Callbacks = {
  /** send writes instructions to the desktop (live sessions only). */
  send?: (text: string) => void;
  onSize?: (width: number, height: number) => void;
  onClipboard?: (text: string) => void;
  onFile?: (file: Offered) => void;
  onAborted?: (reason: string) => void;
  onError?: (text: string) => void;
  /** audio says whether to play the desktop's sound. */
  audio?: boolean;
  /** limit caps a file or clipboard text the desktop sends. */
  limit?: number;
};

/** Display draws instructions onto canvases in a container. Layer 0 is the
 * desktop; other non-negative layers are canvases stacked over it;
 * negative ones are off-screen buffers. */
export class Display {
  private layers = new Map<number, HTMLCanvasElement>();
  private streams = new Map<string, Stream>();
  private buffered = 0;
  private queue: Promise<void> = Promise.resolve();
  private audioCtx: AudioContext | null = null;
  private audioAt = 0;
  width = 0;
  height = 0;
  constructor(
    private root: HTMLElement,
    private cb: Callbacks = {},
  ) {
    root.style.position = "relative";
    this.layer(0);
  }

  /** desktop is the canvas of layer 0. */
  get desktop(): HTMLCanvasElement {
    return this.layer(0)!;
  }

  private layer(n: number): HTMLCanvasElement | null {
    let c = this.layers.get(n);
    if (c) return c;
    if (this.layers.size >= maxLayers) return null;
    c = document.createElement("canvas");
    c.width = c.height = 0;
    if (n >= 0) {
      c.style.position = "absolute";
      c.style.left = c.style.top = "0";
      c.setAttribute("aria-hidden", n === 0 ? "false" : "true");
      if (n === 0) c.dataset.layer = "desktop";
      this.root.appendChild(c);
    }
    this.layers.set(n, c);
    return c;
  }

  private ctx(n: number): CanvasRenderingContext2D | null {
    const c = this.layer(n);
    return c ? c.getContext("2d") : null;
  }

  /** handle draws one instruction. Images decode in order: a sync waits
   * for every image before it. */
  handle(ins: Instruction): void {
    const a = ins.args;
    const num = (i: number) => Number(a[i]) || 0;
    if (
      ["img", "clipboard", "file", "audio", "blob", "end"].includes(
        ins.opcode,
      ) &&
      !streamIndex(a[0])
    )
      return;
    if (
      ["img", "clipboard", "file", "audio"].includes(ins.opcode) &&
      (this.streams.has(a[0]) || this.streams.size >= maxStreams)
    ) {
      // A stream still open is dropped, not joined to the new one.
      this.drop(a[0]);
      if (this.streams.size >= maxStreams) {
        this.cb.send?.(encode("ack", a[0], "Too many streams", 776));
        return;
      }
    }
    switch (ins.opcode) {
      case "size": {
        const w = Math.min(Math.max(num(1), 0), maxSide),
          h = Math.min(Math.max(num(2), 0), maxSide);
        this.queue = this.queue.then(() => {
          const c = this.layer(num(0));
          if (!c) return;
          // All canvases together stay within maxCanvasArea.
          if (this.area() - c.width * c.height + w * h > maxCanvasArea) {
            this.cb.onError?.(
              "The desktop asked for more drawing space than allowed",
            );
            return;
          }
          // Resizing a canvas clears it: keep what is drawn.
          const keep = document.createElement("canvas");
          keep.width = c.width;
          keep.height = c.height;
          if (c.width && c.height) keep.getContext("2d")!.drawImage(c, 0, 0);
          c.width = w;
          c.height = h;
          if (keep.width && keep.height)
            c.getContext("2d")!.drawImage(keep, 0, 0);
          if (num(0) === 0) {
            this.width = w;
            this.height = h;
            this.root.style.width = w + "px";
            this.root.style.height = h + "px";
            this.cb.onSize?.(w, h);
          }
        });
        return;
      }
      case "img":
        // img,stream,mask,layer,mime,x,y
        this.streams.set(a[0], {
          kind: "img",
          mask: num(1),
          layer: num(2),
          mime: a[3],
          x: num(4),
          y: num(5),
          parts: [],
          bytes: 0,
        });
        this.ack(a[0]);
        return;
      case "clipboard":
        this.streams.set(a[0], {
          kind: "clipboard",
          mime: a[1],
          parts: [],
          bytes: 0,
        });
        this.ack(a[0]);
        return;
      case "file":
        this.streams.set(a[0], {
          kind: "file",
          mime: a[1],
          name: a[2],
          parts: [],
          bytes: 0,
        });
        this.ack(a[0]);
        return;
      case "audio":
        this.streams.set(a[0], {
          kind: "audio",
          mime: a[1],
          parts: [],
          bytes: 0,
        });
        this.ack(a[0]);
        return;
      case "blob": {
        const s = this.streams.get(a[0]);
        const bytes = base64Bytes(a[1] ?? "");
        if (!s || !bytes) return;
        if (s.kind === "audio") {
          this.play(s.mime, bytes);
          this.ack(a[0]);
          return;
        }
        s.bytes += bytes.length;
        const cap =
          s.kind === "img" ? maxImageBytes : (this.cb.limit ?? maxImageBytes);
        if (s.bytes > cap || this.buffered + bytes.length > maxBuffered) {
          this.drop(a[0]);
          this.cb.send?.(encode("ack", a[0], "Over the size limit", 781));
          if (s.kind !== "img") this.cb.onAborted?.("Over the size limit");
          return;
        }
        s.parts.push(bytes);
        this.buffered += bytes.length;
        this.ack(a[0]);
        return;
      }
      case "end": {
        const s = this.streams.get(a[0]);
        this.drop(a[0]);
        if (!s) return;
        this.finish(s);
        return;
      }
      case "wmi-abort": {
        this.drop(a[0]);
        this.cb.onAborted?.(a[1] ?? "The transfer stopped");
        return;
      }
      case "rect":
        this.queue = this.queue.then(() => {
          // Rectangles add to the layer's path until a fill uses it.
          this.ctx(num(0))?.rect(num(1), num(2), num(3), num(4));
        });
        return;
      case "cfill":
        // cfill,mask,layer,r,g,b,a
        this.queue = this.queue.then(() => {
          const g = this.ctx(num(1));
          if (!g) return;
          g.globalCompositeOperation = composite(num(0));
          g.fillStyle = `rgba(${num(2)},${num(3)},${num(4)},${num(5) / 255})`;
          g.fill();
          g.beginPath();
          g.globalCompositeOperation = "source-over";
        });
        return;
      case "copy":
      case "transfer":
        // copy,src,sx,sy,w,h,mask,dst,dx,dy (transfer draws like a copy)
        this.queue = this.queue.then(() => {
          const src = this.layer(num(0)),
            g = this.ctx(num(6));
          if (!src || !g || !src.width || !src.height) return;
          const w = num(3),
            h = num(4);
          if (w <= 0 || h <= 0) return;
          g.globalCompositeOperation =
            ins.opcode === "copy" ? composite(num(5)) : "source-over";
          g.drawImage(src, num(1), num(2), w, h, num(7), num(8), w, h);
          g.globalCompositeOperation = "source-over";
        });
        return;
      case "cursor":
        // cursor,hx,hy,src,sx,sy,w,h
        this.queue = this.queue.then(() => {
          const src = this.layer(num(2));
          const w = Math.min(num(5), 256),
            h = Math.min(num(6), 256);
          if (!src || w <= 0 || h <= 0) return;
          const c = document.createElement("canvas");
          c.width = w;
          c.height = h;
          c.getContext("2d")!.drawImage(src, num(3), num(4), w, h, 0, 0, w, h);
          this.root.style.cursor = `url(${c.toDataURL("image/png")}) ${num(0)} ${num(1)}, default`;
        });
        return;
      case "move":
        // move,layer,parent,x,y,z
        this.queue = this.queue.then(() => {
          const c = this.layer(num(0));
          if (!c || num(0) <= 0) return;
          c.style.left = num(2) + "px";
          c.style.top = num(3) + "px";
          c.style.zIndex = String(num(4));
        });
        return;
      case "shade":
        this.queue = this.queue.then(() => {
          const c = this.layer(num(0));
          if (c && num(0) > 0) c.style.opacity = String(num(1) / 255);
        });
        return;
      case "dispose":
        this.queue = this.queue.then(() => {
          const n = num(0);
          if (n === 0) return;
          const c = this.layers.get(n);
          c?.remove();
          this.layers.delete(n);
        });
        return;
      case "sync": {
        const ts = a[0];
        this.queue = this.queue.then(() => this.cb.send?.(encode("sync", ts)));
        return;
      }
      case "error":
        this.cb.onError?.(a[0] ?? "The desktop reported an error");
        return;
      default:
        // Other drawing (arcs, lines, gradients) and anything unknown is
        // left out: the desktop stays usable without it.
        return;
    }
  }

  /** area is the pixels every layer and buffer holds. */
  private area(): number {
    let n = 0;
    for (const c of this.layers.values()) n += c.width * c.height;
    return n;
  }

  /** drop forgets a stream and what it held. */
  private drop(stream: string) {
    const s = this.streams.get(stream);
    if (s) this.buffered -= s.bytes;
    this.streams.delete(stream);
  }

  private ack(stream: string) {
    this.cb.send?.(encode("ack", stream, "OK", 0));
  }

  private finish(s: Stream) {
    // Blob copies the bytes into a fresh ArrayBuffer-backed part each.
    const blob = new Blob(
      s.parts.map((p) => p.slice().buffer as ArrayBuffer),
      { type: s.mime },
    );
    if (s.kind === "img") {
      if (!/^image\/(png|jpeg|webp)$/.test(s.mime)) return;
      // The size is read before decoding: an image too large is skipped.
      const size = imageSize(s.mime, headOf(s.parts, 64 << 10));
      if (
        !size ||
        size.width > maxSide ||
        size.height > maxSide ||
        size.width * size.height > maxImagePixels
      )
        return;
      const { layer = 0, x = 0, y = 0, mask = 0xe } = s;
      const decoded = createImageBitmap(blob).catch(() => null);
      this.queue = this.queue.then(async () => {
        const bmp = await decoded;
        const g = this.ctx(layer);
        if (!bmp || !g) return;
        g.globalCompositeOperation = composite(mask);
        g.drawImage(bmp, x, y);
        g.globalCompositeOperation = "source-over";
        bmp.close();
      });
      return;
    }
    if (s.kind === "clipboard") {
      void blob.text().then((t) => this.cb.onClipboard?.(t));
      return;
    }
    if (s.kind === "file")
      this.cb.onFile?.({
        name: s.name || "download",
        mime: "application/octet-stream",
        blob: new Blob([blob], { type: "application/octet-stream" }),
      });
  }

  /** play schedules raw PCM (audio/L16 or audio/L8) from the desktop. */
  private play(mime: string, bytes: Uint8Array) {
    if (!this.cb.audio) return;
    const m = /^audio\/L(8|16);rate=(\d+),channels=(\d)/.exec(mime);
    if (!m) return;
    const bits = Number(m[1]),
      rate = Math.min(Math.max(Number(m[2]), 8000), 96000),
      channels = Math.min(Math.max(Number(m[3]), 1), 2);
    try {
      this.audioCtx ??= new AudioContext();
    } catch {
      return;
    }
    const ctx = this.audioCtx;
    const frames = Math.floor(bytes.length / ((bits / 8) * channels));
    if (frames <= 0) return;
    const buf = ctx.createBuffer(channels, frames, rate);
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    for (let ch = 0; ch < channels; ch++) {
      const out = buf.getChannelData(ch);
      for (let i = 0; i < frames; i++) {
        const at = (i * channels + ch) * (bits / 8);
        out[i] =
          bits === 16
            ? view.getInt16(at, true) / 32768
            : (view.getUint8(at) - 128) / 128;
      }
    }
    const src = ctx.createBufferSource();
    src.buffer = buf;
    src.connect(ctx.destination);
    this.audioAt = Math.max(this.audioAt, ctx.currentTime + 0.05);
    src.start(this.audioAt);
    this.audioAt += buf.duration;
  }

  /** settled resolves once everything handled so far is drawn. */
  settled(): Promise<void> {
    return this.queue;
  }

  /** clear removes every layer but the desktop and blanks it. */
  clear(): void {
    for (const [n, c] of this.layers) {
      if (n !== 0) {
        c.remove();
        this.layers.delete(n);
      }
    }
    const d = this.desktop;
    d.getContext("2d")?.clearRect(0, 0, d.width, d.height);
    this.streams.clear();
    this.buffered = 0;
    this.queue = Promise.resolve();
  }

  dispose(): void {
    void this.audioCtx?.close();
    this.audioCtx = null;
    for (const c of this.layers.values()) c.remove();
    this.layers.clear();
    this.streams.clear();
    this.buffered = 0;
  }
}

/** mouseMask is the Guacamole button mask of a pointer event's buttons. */
export function mouseMask(buttons: number): number {
  // Pointer events: 1 left, 2 right, 4 middle. Guacamole: 1 left, 2
  // middle, 4 right.
  return (buttons & 1) | ((buttons & 4) >> 1) | ((buttons & 2) << 1);
}

/** chunks splits bytes into base64 blobs small enough for one
 * instruction each. */
export function chunks(bytes: Uint8Array, size = 6144): string[] {
  const out: string[] = [];
  for (let i = 0; i < bytes.length; i += size) {
    let bin = "";
    const part = bytes.subarray(i, i + size);
    for (let j = 0; j < part.length; j++) bin += String.fromCharCode(part[j]);
    out.push(btoa(bin));
  }
  return out;
}
