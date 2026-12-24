// What's New: the changes since this person last looked, from Core's own
// list (internal/onboarding/whatsnew.json). It opens by itself once after an
// upgrade and stays under Help. Nothing is fetched from outside.
import { useEffect, useId, useRef, useState } from "react";
import { ArrowRight, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useEdition } from "../../lib/edition";
import { wikiHash } from "../../lib/wiki";
import { pageHash, pageTitle, type Page } from "../../lib/workspaces";
import { ErrorBox, outsideBox } from "../../components/ui";
import { isPage, newsFor } from "./items";
import { changeOnboarding, type News } from "./model";

export default function WhatsNew({
  shown,
  onClose,
}: {
  shown: (page: Page) => boolean;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null),
    done = useRef<HTMLButtonElement>(null);
  const [news, setNews] = useState<News | null>(null),
    [error, setError] = useState("");
  const edition = useEdition();
  const title = useId();
  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const d = dialog.current;
    d?.showModal();
    done.current?.focus();
    api<News>("/me/onboarding/whats-new")
      .then((n) => {
        setNews(n);
        // Opening it is having seen it, however it is closed.
        void changeOnboarding({ newsSeen: true }).catch(() => {});
      })
      .catch((e) => setError(message(e)));
    return () => {
      d?.close();
      if (opener?.isConnected && opener !== document.body) opener.focus();
      else document.getElementById("main-content")?.focus();
    };
  }, []);
  const entries = newsFor(news?.entries ?? [], shown);
  const fresh = entries.filter((e) => e.new).length;
  return (
    <dialog
      ref={dialog}
      className="news-panel"
      aria-labelledby={title}
      onCancel={onClose}
      onClick={(e) => {
        if (
          e.target === e.currentTarget &&
          outsideBox(
            e.currentTarget.getBoundingClientRect(),
            e.clientX,
            e.clientY,
          )
        )
          onClose();
      }}
    >
      <header>
        <div>
          <h2 id={title}>
            What&apos;s New
            {news &&
              ` In ${/^\d/.test(news.version) ? news.version : edition.product}`}
          </h2>
          {news && (
            <p>
              {news.updated && `Updated on ${formatDate(news.updated)}. `}
              {fresh === 0
                ? "You have seen these changes."
                : fresh === 1
                  ? "1 change that affects what you can see."
                  : `${fresh} changes that affect what you can see.`}
            </p>
          )}
        </div>
        <button
          type="button"
          className="icon-button tour-close"
          aria-label="Close What's New"
          onClick={onClose}
        >
          <X size={20} aria-hidden="true" />
        </button>
      </header>
      <ErrorBox error={error} />
      <ul className="news-list" tabIndex={0} aria-label="Changes">
        {!news && !error && <li role="status">Loading…</li>}
        {news && entries.length === 0 && <li>Nothing new for you yet.</li>}
        {entries.map((e) => (
          <li key={e.number}>
            <span className="news-tag">
              {e.kind === "new" ? "New" : "Changed"} · {e.area}
            </span>
            <h3>{e.title}</h3>
            <p>{e.text}</p>
            {isPage(e.page) && (
              <a href={pageHash(e.page)} onClick={onClose}>
                Open {pageTitle(e.page)}
                <ArrowRight size={14} aria-hidden="true" />
              </a>
            )}
          </li>
        ))}
      </ul>
      <footer>
        <p className="news-note">
          You only see changes for pages you can use. This panel shows once per
          version; find it again under Help → What&apos;s New.
        </p>
        <div>
          <a href={wikiHash("changelog")} onClick={onClose}>
            All Release Notes
          </a>
          <button
            ref={done}
            type="button"
            className="primary"
            onClick={onClose}
          >
            Got It
          </button>
        </div>
      </footer>
    </dialog>
  );
}
