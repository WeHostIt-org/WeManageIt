import type * as monaco from "monaco-editor/esm/vs/editor/editor.api";
import * as Y from "yjs";
import { MonacoBinding } from "y-monaco";
import { Awareness } from "y-protocols/awareness";
import {
  joinRoom,
  peerColor,
  peerLabel,
  type CollabStatus,
  type Peer,
} from "../../lib/collab";

// Co-editing an Action through Core (wmi.collab.v1, see lib/collab.ts):
// the script is one Y.Text bound to the Monaco editor.

export type { CollabStatus, Peer };
export type CollabEvents = {
  onPeers: (peers: Peer[]) => void;
  onStatus: (status: CollabStatus) => void;
  onSaved: (version: number, by: string, draft: boolean) => void;
  onDeleted: (by: string) => void;
};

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
    style = document.createElement("style");
  document.head.appendChild(style);
  let binding: MonacoBinding | null = null;
  const paint = () => {
    const rules: string[] = [];
    awareness.getStates().forEach((state, client) => {
      const user = state.user as { name?: string; color?: string } | undefined;
      if (client === doc.clientID || !user?.color) return;
      const color = peerColor(user.color);
      rules.push(
        `.yRemoteSelection-${client}{background:${color}33}`,
        `.yRemoteSelectionHead-${client}{position:absolute;border-left:2px solid ${color};height:100%}`,
        `.yRemoteSelectionHead-${client}::after{position:absolute;top:-1.3em;left:-2px;padding:0 4px;border-radius:3px;font-size:0.75rem;white-space:nowrap;color:#0f1215;background:${color};content:"${peerLabel(user.name ?? "")}"}`,
      );
    });
    style.textContent = rules.join("\n");
  };
  awareness.on("change", paint);
  // Until the shared document arrives, the editor shows the saved script
  // read-only, so nothing typed is lost to the first sync.
  editor.updateOptions({ readOnly: true });
  const leave = joinRoom(
    `/actions/${actionId}/collaborate`,
    doc,
    awareness,
    () => text.length === 0,
    {
      onPeers: events.onPeers,
      onSaved: events.onSaved,
      onDeleted: events.onDeleted,
      onReady: (seed) => {
        if (seed) text.insert(0, model.getValue());
        binding = new MonacoBinding(text, model, new Set([editor]), awareness);
        editor.updateOptions({ readOnly: false });
      },
      onStatus: (status) => {
        if (status === "offline") {
          // The editor keeps the text and becomes a local editor again.
          binding?.destroy();
          binding = null;
          editor.updateOptions({ readOnly: false });
        }
        events.onStatus(status);
      },
    },
  );
  return () => {
    leave();
    binding?.destroy();
    awareness.destroy();
    doc.destroy();
    style.remove();
    editor.updateOptions({ readOnly: false });
  };
}
