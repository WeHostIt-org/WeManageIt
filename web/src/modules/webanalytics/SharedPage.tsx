// A shared site report, at /analytics/<token>: whoever has the link reads
// it, signed in or not (docs/WEB-ANALYTICS.md).
import { useEffect, useState } from "react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox } from "../../components/ui";
import { message } from "../../lib/api";
import { ChoiceBar, ReportView } from "./ReportView";
import { choiceFrom, choiceQuery, type Report } from "./model";

export default function SharedPage() {
  const token = location.pathname.split("/")[2] ?? "";
  const [choice, setChoice] = useState(() =>
      choiceFrom(new URLSearchParams(location.search)),
    ),
    [report, setReport] = useState<Report | null>(null),
    [error, setError] = useState("");
  const query = choiceQuery(choice);
  useEffect(() => {
    const stop = new AbortController();
    fetch(`/hooks/web-analytics/shared/${encodeURIComponent(token)}?${query}`, {
      credentials: "omit",
      signal: stop.signal,
    })
      .then(async (res) => {
        const body = await res.json();
        if (!res.ok) throw new Error(body.error ?? "Could not load the report");
        setReport(body);
        setError("");
      })
      .catch((e) => {
        if (!stop.signal.aborted) setError(message(e));
      });
    return () => stop.abort();
  }, [token, query]);
  useEffect(() => {
    if (report) document.title = `${report.site}: Web Analytics`;
  }, [report]);
  return (
    <main className="wa-shared" id="main">
      <h1>{report ? report.site : "Web Analytics"}</h1>
      <ErrorBox error={error} />
      {report ? (
        <>
          <ChoiceBar choice={choice} onChange={setChoice} />
          <ReportView
            report={report}
            onFilter={(k, v) =>
              setChoice({ ...choice, filters: { ...choice.filters, [k]: v } })
            }
          />
        </>
      ) : (
        !error && <LoadingPlaceholder label="Loading the report…" />
      )}
    </main>
  );
}
