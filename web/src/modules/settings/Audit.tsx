import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { SectionTitle, ErrorBox, Badge, Empty } from "../../components/ui";
type Event = {
  id: number;
  actor: string;
  action: string;
  resource: string;
  outcome: string;
  at: string;
};
export default function Audit() {
  const [events, setEvents] = useState<Event[]>([]),
    [more, setMore] = useState(false),
    [error, setError] = useState("");
  // Pages of 200, newest first; older pages continue from the last entry.
  async function load(older = false) {
    try {
      const last = events[events.length - 1];
      const page = await api<Event[]>(
        older && last ? "/audit?before=" + last.id : "/audit",
      );
      setEvents(older ? [...events, ...page] : page);
      setMore(page.length === 200);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  return (
    <>
      <SectionTitle
        eyebrow="ACCOUNTABILITY"
        title="Activity"
        description="A record of who changed what, newest first."
        action={<button onClick={() => void load()}>Refresh activity</button>}
      />
      <ErrorBox error={error} />
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>ACTION</th>
              <th>PERSON</th>
              <th>RESOURCE</th>
              <th>RESULT</th>
              <th>WHEN</th>
            </tr>
          </thead>
          <tbody>
            {events.map((e) => (
              <tr key={e.id}>
                <td>
                  <strong>{e.action}</strong>
                </td>
                <td>{e.actor}</td>
                <td className="mono">{e.resource.slice(0, 24)}</td>
                <td>
                  <Badge tone={e.outcome === "success" ? "good" : "bad"}>
                    {e.outcome}
                  </Badge>
                </td>
                <td>{new Date(e.at).toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {events.length === 0 && (
          <Empty title="A fresh page">
            Recorded changes and operations will appear here.
          </Empty>
        )}
      </div>
      {more && (
        <div className="table-footer">
          {events.length} events shown
          <button onClick={() => void load(true)}>Load older activity</button>
        </div>
      )}
    </>
  );
}
