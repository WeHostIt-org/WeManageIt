// A shared Start page on a wall screen, opened by link without signing in
// (docs/START-PAGE.md "Wall links"). It only reads, every five seconds.
import { useCallback, useEffect, useState } from "react";
import { Brand, ErrorBox } from "../../components/ui";
import { Status } from "../../components/workspace";
import { failure, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { usePoll } from "../../lib/poll";
import type { Definition, Live } from "./types";
import PageView from "./view";
import "./start.css";

type Shown = {
  name: string;
  definition: Definition;
  version: number;
  expiresAt: string;
};

async function read<T>(token: string, part: string): Promise<T> {
  const res = await fetch(`/start-links/${encodeURIComponent(token)}${part}`, {
    credentials: "omit",
  });
  const data = await res.json();
  if (!res.ok)
    throw Object.assign(
      failure(data.error || "The page could not be read", data, res.headers),
      { gone: res.status === 404 },
    );
  return data as T;
}

export default function Wall({ token }: { token: string }) {
  const [page, setPage] = useState<Shown | null>(null),
    [live, setLive] = useState<Live | null>(null),
    [gone, setGone] = useState(""),
    [late, setLate] = useState(false);
  const refresh = useCallback(async () => {
    try {
      const now = await read<Live>(token, "/live");
      setPage((p) => {
        if (!p || p.version !== now.version)
          void read<Shown>(token, "").then(setPage, () => setLate(true));
        return p;
      });
      setLive(now);
      setLate(false);
    } catch (e) {
      // A link that ended stops here; anything else is tried again.
      if ((e as { gone?: boolean }).gone) {
        setGone(message(e));
        setPage(null);
        setLive(null);
      } else setLate(true);
    }
  }, [token]);
  useEffect(() => void refresh(), [refresh]);
  usePoll(() => void refresh(), gone ? null : 5000);
  return (
    <main className="start-wall">
      <header>
        <Brand />
        <h1>{page?.name ?? "Start"}</h1>
        {live && (
          <Status tone={late ? "warn" : "neutral"}>
            {late ? "Not updated since " : "Updated "}
            {formatDateTime(live.at)}
          </Status>
        )}
      </header>
      <ErrorBox error={gone} />
      {page && <PageView definition={page.definition} live={live} wall />}
    </main>
  );
}
