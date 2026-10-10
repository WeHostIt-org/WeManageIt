import type * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import * as Y from "yjs";
import { MonacoBinding } from "y-monaco";
import {
  Awareness,
  applyAwarenessUpdate,
  encodeAwarenessUpdate,
  removeAwarenessStates,
} from "y-protocols/awareness";

// Co-editing an Action through Core (wmi.collab.v1). Core relays Yjs
// updates and presence between administrators editing the same Action and
// keeps the room's updates so late joiners get the same document. Saving
// still goes through the Action's API; Core announces each saved version.

export type Peer = { id: number; name: string; color: string };
export type CollabStatus = "connecting" | "live" | "offline";
export type CollabEvents = {
  onPeers: (peers: Peer[]) => void;
  onStatus: (status: CollabStatus) => void;
  onSaved: (version: number, by: string, draft: boolean) => void;
  onDeleted: (by: string) => void;
};

const UPDATE = 0,
  AWARENESS = 1,
  SNAPSHOT = 2;

// Cursor labels are user names; keep them to characters safe in CSS.
const label = (name: string) => name.replace(/[^\w .@-]/g, "").slice(0, 40);

export function collaborate(
  actionId: string,
  editor: monaco.editor.IStandaloneCodeEditor,
  events: CollabEvents,
): () => void {
  const model = editor.getModel();
  if (!model) return () => undefined;
  const doc = new Y.Doc(),
    text = doc.getText("script"),
    awareness = new Awareness(doc),
    peers = new Map<number, Peer>(),
    style = document.createElement("style");
  document.head.appendChild(style);
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  const socket = new WebSocket(
    `${scheme}//${location.host}/api/actions/${actionId}/collaborate`,
    "wmi.collab.v1",
  );
  socket.binaryType = "arraybuffer";
  let binding: MonacoBinding | null = null,
    seed = false,
    waiting = false,
    closed = false;
  events.onStatus("connecting");
  const send = (tag: number, payload: Uint8Array) => {
    if (socket.readyState !== WebSocket.OPEN) return;
    const frame = new Uint8Array(payload.length + 1);
    frame[0] = tag;
    frame.set(payload, 1);
    socket.send(frame);
  };
  const report = () => events.onPeers([...peers.values()]);
  // Until the shared document arrives, the editor shows the saved script
  // read-only, so nothing typed is lost to the first sync.
  editor.updateOptions({ readOnly: true });
  const bind = () => {
    if (binding || closed) return;
    if (seed && text.length === 0) text.insert(0, model.getValue());
    binding = new MonacoBinding(text, model, new Set([editor]), awareness);
    editor.updateOptions({ readOnly: false });
    events.onStatus("live");
  };
  const paint = () => {
    const rules: string[] = [];
    awareness.getStates().forEach((state, client) => {
      const user = state.user as { name?: string; color?: string } | undefined;
      if (client === doc.clientID || !user?.color) return;
      const color = /^#[0-9a-f]{6}$/i.test(user.color) ? user.color : "#888888";
      rules.push(
        `.yRemoteSelection-${client}{background:${color}33}`,
        `.yRemoteSelectionHead-${client}{position:absolute;border-left:2px solid ${color};height:100%}`,
        `.yRemoteSelectionHead-${client}::after{position:absolute;top:-1.3em;left:-2px;padding:0 4px;border-radius:3px;font-size:11px;white-space:nowrap;color:#0f1215;background:${color};content:"${label(user.name ?? "")}"}`,
      );
    });
    style.textContent = rules.join("\n");
  };
  doc.on("update", (update: Uint8Array, origin: unknown) => {
    if (origin !== "remote") send(UPDATE, update);
  });
  awareness.on("change", paint);
  awareness.on(
    "update",
    (
      changes: { added: number[]; updated: number[]; removed: number[] },
      origin: unknown,
    ) => {
      if (origin === "remote") return;
      const clients = [
        ...changes.added,
        ...changes.updated,
        ...changes.removed,
      ];
      send(AWARENESS, encodeAwarenessUpdate(awareness, clients));
    },
  );
  text.observe(() => {
    // Someone else seeded an empty room while we waited. Bind after this
    // event: a binding created inside it would receive the same insert and
    // apply it to the editor a second time.
    if (waiting && !binding && text.length > 0) {
      waiting = false;
      setTimeout(bind, 0);
    }
  });
  socket.onmessage = (event) => {
    if (typeof event.data === "string") {
      const m = JSON.parse(event.data);
      switch (m.type) {
        case "hello":
          seed = m.seed;
          for (const p of m.peers as Peer[]) peers.set(p.id, p);
          report();
          socket.send(
            JSON.stringify({ type: "client", clientId: doc.clientID }),
          );
          awareness.setLocalStateField("user", {
            name: m.you.name,
            color: m.you.color,
          });
          break;
        case "synced":
          // The room's updates have arrived: bind, or wait for the seed.
          if (seed || text.length > 0) bind();
          else waiting = true;
          break;
        case "seed":
          seed = true;
          bind();
          break;
        case "join":
          peers.set(m.peer.id, m.peer);
          report();
          break;
        case "leave":
          peers.delete(m.peer.id);
          if (m.peer.clientId)
            removeAwarenessStates(awareness, [m.peer.clientId], "remote");
          report();
          break;
        case "compact":
          send(SNAPSHOT, Y.encodeStateAsUpdate(doc));
          break;
        case "saved":
          events.onSaved(m.version, m.by, !!m.draft);
          break;
        case "deleted":
          events.onDeleted(m.by);
          break;
      }
      return;
    }
    const frame = new Uint8Array(event.data as ArrayBuffer),
      payload = frame.subarray(1);
    if (frame[0] === UPDATE) {
      Y.applyUpdate(doc, payload, "remote");
    } else if (frame[0] === AWARENESS) {
      applyAwarenessUpdate(awareness, payload, "remote");
    }
  };
  socket.onclose = () => {
    // The editor keeps the text and becomes a local editor again.
    binding?.destroy();
    binding = null;
    editor.updateOptions({ readOnly: false });
    peers.clear();
    report();
    if (!closed) events.onStatus("offline");
  };
  return () => {
    closed = true;
    binding?.destroy();
    socket.close();
    awareness.destroy();
    doc.destroy();
    style.remove();
    editor.updateOptions({ readOnly: false });
  };
}
