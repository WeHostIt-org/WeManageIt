// A section that shows a page of the connected service itself, in a closed
// frame (plugin API 25). The person is signed in there as themselves: Core
// passes nothing to it and reads nothing from it.
import { useState } from "react";
import { ExternalLink } from "lucide-react";
import { Panel } from "../../components/workspace";
import { Failure } from "./parts";
import { framed } from "./frames";

export function FrameSection({
  title,
  name,
  help,
  address,
  answer,
  error,
}: {
  title: string;
  // name is the plugin's, for the button.
  name: string;
  help?: string;
  address?: string;
  // answer is what the plugin's handler said; undefined while it is asked.
  answer: unknown;
  error: unknown;
}) {
  const [loaded, setLoaded] = useState("");
  const { page, open, note } = framed(address, answer);
  const waiting = answer === undefined && !error;
  return (
    <Panel
      title={title}
      detail={help}
      className="plugin-frame-panel"
      flush
      action={
        !waiting && open ? (
          <a
            className="wv-open"
            href={open}
            target="_blank"
            rel="noopener noreferrer"
          >
            <ExternalLink size={16} aria-hidden="true" />
            Open In {name}
          </a>
        ) : undefined
      }
    >
      {error ? (
        <div className="plugin-frame-note">
          <Failure error={error} />
        </div>
      ) : waiting ? (
        <p className="plugin-frame-note" role="status">
          Loading…
        </p>
      ) : !page ? (
        <p className="plugin-frame-note">{note}</p>
      ) : (
        <div className="plugin-frame">
          <iframe
            key={page}
            src={page}
            title={title}
            // Its links open as ordinary tabs, so they are out of the box; the
            // frame itself can neither move this page nor download.
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox"
            referrerPolicy="no-referrer"
            allow="fullscreen"
            onLoad={() => setLoaded(page)}
          />
          {loaded !== page && (
            <p className="plugin-frame-veil" role="status">
              Loading…
            </p>
          )}
        </div>
      )}
    </Panel>
  );
}
