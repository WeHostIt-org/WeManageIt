// DW6: comments on a page, @mentions and watching. The server sends only
// what the reader may see and tells mentioned people and watchers only
// when they may read the page.
import { useEffect, useState } from "react";
import { Bell, BellOff, MessageSquare } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field } from "../../components/ui";
import { Ago } from "../../components/workspace";
import type { Page } from "./model";

export type DocsComment = {
  id: string;
  pageId: string;
  parentId?: string;
  authorId: string;
  authorName: string;
  body: string;
  createdAt: string;
  editedAt?: string;
  deleted: boolean;
  mine: boolean;
  canDelete: boolean;
  deletedBy?: string;
  deletedAt?: string;
  earlier?: { body: string; editedBy: string; editedAt: string }[];
};

type Comments = { comments: DocsComment[]; watching: boolean };

const maxComment = 4000;

/** PageComments shows a page's comments with a form to add one, and the
 * Watch Page switch. */
export function PageComments({ page }: { page: Page }) {
  const [data, setData] = useState<Comments | null>(null);
  const [error, setError] = useState("");
  const [body, setBody] = useState("");
  const [replyTo, setReplyTo] = useState<DocsComment | null>(null);
  const [editing, setEditing] = useState<DocsComment | null>(null);
  const [editText, setEditText] = useState("");
  const load = () =>
    api<Comments>(`/docs/pages/${page.id}/comments`)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [page.id]);
  if (!data) return error ? <ErrorBox error={error} /> : null;
  const top = data.comments.filter((c) => !c.parentId);
  const replies = (id: string) =>
    data.comments.filter((c) => c.parentId === id);
  const send = async () => {
    try {
      await api(`/docs/pages/${page.id}/comments`, "POST", {
        body,
        parentId: replyTo?.id ?? "",
      });
      setBody("");
      setReplyTo(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  };
  const save = async () => {
    if (!editing) return;
    try {
      await api(`/docs/comments/${editing.id}`, "PUT", { body: editText });
      setEditing(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  };
  const remove = async (c: DocsComment) => {
    if (!window.confirm("Delete this comment? Its text will no longer show."))
      return;
    try {
      await api(`/docs/comments/${c.id}`, "DELETE");
      await load();
    } catch (e) {
      setError(message(e));
    }
  };
  const watch = async () => {
    try {
      await api(
        `/docs/pages/${page.id}/watch`,
        data.watching ? "DELETE" : "PUT",
      );
      await load();
    } catch (e) {
      setError(message(e));
    }
  };
  const one = (c: DocsComment) => (
    <li key={c.id} className="docs-comment">
      <p className="docs-comment-head">
        <strong>{c.authorName || "Someone"}</strong>{" "}
        <span className="docs-muted">
          <Ago at={c.createdAt} />
          {c.editedAt && !c.deleted ? " · Edited" : ""}
        </span>
      </p>
      {c.deleted ? (
        <p className="docs-muted">
          {c.deletedBy
            ? `Deleted by ${c.deletedBy}.`
            : "This comment was deleted."}
        </p>
      ) : editing?.id === c.id ? (
        <div className="docs-comment-edit">
          <Field label="Edit Comment">
            <textarea
              value={editText}
              maxLength={maxComment}
              rows={3}
              onChange={(e) => setEditText(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <Button onClick={save} disabled={!editText.trim()}>
              Save Comment
            </Button>
            <button type="button" onClick={() => setEditing(null)}>
              Cancel
            </button>
          </div>
        </div>
      ) : (
        <>
          <p className="docs-comment-body">{c.body}</p>
          {c.earlier && c.earlier.length > 0 && (
            <details className="docs-comment-earlier">
              <summary>
                Earlier Versions ({c.earlier.length}), shown to page
                administrators
              </summary>
              <ol>
                {c.earlier.map((e, i) => (
                  <li key={i}>
                    <span className="docs-muted">
                      {e.editedBy} · <Ago at={e.editedAt} />
                    </span>
                    <p className="docs-comment-body">{e.body}</p>
                  </li>
                ))}
              </ol>
            </details>
          )}
        </>
      )}
      {!c.deleted && editing?.id !== c.id && (
        <div className="docs-comment-actions">
          {!c.parentId && (
            <button
              type="button"
              className="docs-link-button"
              onClick={() => setReplyTo(c)}
              aria-label={`Reply to ${c.authorName}`}
            >
              Reply
            </button>
          )}
          {c.mine && (
            <button
              type="button"
              className="docs-link-button"
              onClick={() => {
                setEditing(c);
                setEditText(c.body);
              }}
            >
              Edit
            </button>
          )}
          {c.canDelete && (
            <button
              type="button"
              className="docs-link-button"
              onClick={() => void remove(c)}
            >
              Delete
            </button>
          )}
        </div>
      )}
      {replies(c.id).length > 0 && (
        <ul className="docs-comments docs-replies">{replies(c.id).map(one)}</ul>
      )}
    </li>
  );
  const heading = `docs-comments-${page.id}`;
  return (
    <section aria-labelledby={heading} className="docs-comments-panel">
      <div className="docs-comments-top">
        <h2 id={heading}>
          <MessageSquare size={16} aria-hidden="true" /> Comments
          {top.length > 0 && (
            <span className="docs-muted"> ({data.comments.length})</span>
          )}
        </h2>
        <button
          type="button"
          aria-pressed={data.watching}
          onClick={() => void watch()}
          title="Watchers hear of comments and changes to this page"
        >
          {data.watching ? (
            <>
              <BellOff size={16} aria-hidden="true" /> Stop Watching
            </>
          ) : (
            <>
              <Bell size={16} aria-hidden="true" /> Watch Page
            </>
          )}
        </button>
      </div>
      <ErrorBox error={error} />
      {top.length === 0 ? (
        <p className="docs-muted">No comments yet.</p>
      ) : (
        <ul className="docs-comments">{top.map(one)}</ul>
      )}
      {page.deletedAt ? null : (
        <div className="docs-comment-form">
          <Field
            label={replyTo ? `Reply to ${replyTo.authorName}` : "Add a Comment"}
            hint="Write @username to tell someone who may read this page."
          >
            <textarea
              value={body}
              maxLength={maxComment}
              rows={3}
              onChange={(e) => setBody(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <Button onClick={send} disabled={!body.trim()}>
              {replyTo ? "Post Reply" : "Post Comment"}
            </Button>
            {replyTo && (
              <button type="button" onClick={() => setReplyTo(null)}>
                Cancel Reply
              </button>
            )}
          </div>
        </div>
      )}
    </section>
  );
}
