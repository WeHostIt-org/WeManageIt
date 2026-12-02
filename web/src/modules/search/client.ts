// searchGet reads a Search endpoint like api() does, but can be aborted
// (the palette cancels the previous request as the person types) and keeps
// the position a 400 reports ({error, at}), so the query bar can underline
// the bad part.
import { requestIdOf } from "../../lib/api";

export class SearchError extends Error {
  /** requestId names the failed request, when Core sent one. */
  requestId?: string;
  constructor(
    message: string,
    readonly status: number,
    // A UTF-8 byte offset into the (trimmed) query.
    readonly at?: number,
  ) {
    super(message);
  }
}

export async function searchGet<T>(path: string, signal?: AbortSignal) {
  const res = await fetch("/api" + path, {
    credentials: "same-origin",
    headers: { "X-WMI-Request": "1" },
    signal,
  });
  const data = await res
    .json()
    .catch(() => ({ error: "The server returned an unreadable response" }));
  if (!res.ok) {
    if (res.status === 401) window.dispatchEvent(new Event("session-expired"));
    throw Object.assign(
      new SearchError(
        data?.error || "Search failed",
        res.status,
        typeof data?.at === "number" ? data.at : undefined,
      ),
      { requestId: requestIdOf(data, res.headers) },
    );
  }
  return data as T;
}

// remember tells the server a result was opened, to rank it higher for
// this person; it is a boost, so failures are ignored.
export function remember(type: string, id: string) {
  void fetch("/api/search/recent", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: JSON.stringify({ type, id }),
    keepalive: true,
  }).catch(() => {});
}
