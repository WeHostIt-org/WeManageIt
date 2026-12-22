import { pageHash } from "../../lib/workspaces";

// PullHint says where the image comes from. Registries opens in a new tab,
// so the form is kept.
export function PullHint() {
  return (
    <p className="editor-hint">
      Without a pull, the image must already exist on the engine. Private images
      are pulled with the credentials saved for their registry under{" "}
      <a href={pageHash("Registries")} target="_blank" rel="noreferrer">
        Integrations › Registries
      </a>
      .
    </p>
  );
}
