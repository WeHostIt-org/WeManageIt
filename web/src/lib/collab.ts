import * as Y from "yjs";
import {
  Awareness,
  applyAwarenessUpdate,
  encodeAwarenessUpdate,
  removeAwarenessStates,
} from "y-protocols/awareness";

// joinRoom connects a Yjs document to a co-editing room in Core
// (wmi.collab.v1: /api/actions/{id}/collaborate, /api/flows/{id}/collaborate).
// Core relays Yjs updates and presence between the people editing one item
// and keeps the room's updates so late joiners get the same document.
// Saving still goes through the item's API; Core announces each saved
// version.

export type Peer = { id: number; name: string; color: string };
export type CollabStatus = "connecting" | "live" | "offline";
export type RoomEvents = {
  onPeers: (peers: Peer[]) => void;
  onStatus: (status: CollabStatus) => void;
  // onReady says the shared document has arrived. With seed, the room was
  // empty and this browser loads the saved item into it.
  onReady: (seed: boolean) => void;
  onSaved: (version: number, by: string, draft: boolean) => void;
  onDeleted: (by: string) => void;
};

const UPDATE = 0,
  AWARENESS = 1,
  SNAPSHOT = 2;

// REMOTE is the transaction origin of updates from the room.
export const REMOTE = "remote";

export const peerColor = (c: string | undefined) =>
  c && /^#[0-9a-f]{6}$/i.test(c) ? c : "#888888";

// Labels on cursors are user names; keep them to characters safe in CSS.
export const peerLabel = (name: string) =>
  name.replace(/[^\w .@-]/g, "").slice(0, 40);

export function joinRoom(
  path: string,
  doc: Y.Doc,
  awareness: Awareness,
  isEmpty: () => boolean,
  events: RoomEvents,
): () => void {
  const peers = new Map<number, Peer>();
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  const socket = new WebSocket(
    `${scheme}//${location.host}/api${path}`,
    "wmi.collab.v1",
  );
  socket.binaryType = "arraybuffer";
  let seed = false,
    waiting = false,
    ready = false,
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
  const begin = (asSeed: boolean) => {
    if (ready || closed) return;
    ready = true;
    events.onReady(asSeed);
    events.onStatus("live");
  };
  const onUpdate = (update: Uint8Array, origin: unknown) => {
    if (origin !== REMOTE) send(UPDATE, update);
    // Someone else seeded an empty room while we waited. Begin after this
    // update: a binding made inside it would apply the same change twice.
    else if (waiting && !isEmpty()) {
      waiting = false;
      setTimeout(() => begin(false), 0);
    }
  };
  doc.on("update", onUpdate);
  const onAwareness = (
    changes: { added: number[]; updated: number[]; removed: number[] },
    origin: unknown,
  ) => {
    if (origin === REMOTE) return;
    const clients = [...changes.added, ...changes.updated, ...changes.removed];
    send(AWARENESS, encodeAwarenessUpdate(awareness, clients));
  };
  awareness.on("update", onAwareness);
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
          // The room's updates have arrived: begin, or wait for the seed.
          if (seed || !isEmpty()) begin(seed && isEmpty());
          else waiting = true;
          break;
        case "seed":
          seed = true;
          begin(isEmpty());
          break;
        case "join":
          peers.set(m.peer.id, m.peer);
          report();
          break;
        case "leave":
          peers.delete(m.peer.id);
          if (m.peer.clientId)
            removeAwarenessStates(awareness, [m.peer.clientId], REMOTE);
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
    if (frame[0] === UPDATE) Y.applyUpdate(doc, payload, REMOTE);
    else if (frame[0] === AWARENESS)
      applyAwarenessUpdate(awareness, payload, REMOTE);
  };
  socket.onclose = () => {
    // The editor keeps what it has and becomes a local editor again.
    peers.clear();
    report();
    doc.off("update", onUpdate);
    awareness.off("update", onAwareness);
    if (!closed) events.onStatus("offline");
  };
  return () => {
    closed = true;
    doc.off("update", onUpdate);
    awareness.off("update", onAwareness);
    socket.close();
  };
}
