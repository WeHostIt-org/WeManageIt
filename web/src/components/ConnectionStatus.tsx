// The status of a connection to another service, for plugins and any other
// integration. Three facts stay apart: whether the settings are saved, what
// the last explicit test said, and when live data was last read. A
// connection whose reads work is never called "not tested" only because
// nobody pressed Test, and an old passing test never hides failing reads.
import type { ReactNode } from "react";
import { Ago, Facts, Status, type Tone } from "./workspace";

export type ConnectionRecord = {
  /** Every required setting has a value. */
  configured: boolean;
  testedAt?: string | number | null;
  testOk?: boolean | null;
  testError?: string;
  /** When live data was last read with these settings. */
  readAt?: string | number | null;
  /** The last failed read, and why. */
  readFailedAt?: string | number | null;
  readError?: string;
};

/** PartHealth is one capability of the service, such as a tab of a
 * plugin's page, as its own reads last went. */
export type PartHealth = {
  id: string;
  label: string;
  okAt?: number;
  failedAt?: number;
  error?: string;
};

const time = (at: string | number | null | undefined) =>
  at ? new Date(at).getTime() : 0;

export type ConnectionVerdict = {
  tone: Tone;
  text: string;
  /** Live data can be asked for: nothing newer says it fails. */
  usable: boolean;
};

/** connectionVerdict sums a connection up by its newest evidence. */
export function connectionVerdict(r: ConnectionRecord): ConnectionVerdict {
  if (!r.configured)
    return { tone: "warn", text: "Not connected", usable: false };
  const tested = time(r.testedAt),
    read = time(r.readAt),
    failed = time(r.readFailedAt);
  // A passing read after a failed test: the service answers again.
  if (r.testOk === false && tested >= read)
    return { tone: "bad", text: "Connection failed", usable: false };
  if (failed > read && failed > (r.testOk ? tested : 0))
    return { tone: "warn", text: "Last read failed", usable: true };
  if (read || r.testOk)
    return { tone: "good", text: "Connected", usable: true };
  return { tone: "unknown", text: "Not tested", usable: true };
}

export type PartState = { tone: Tone; text: string; at?: number };

/** partState is how one capability's reads last went. */
export function partState(p: PartHealth): PartState {
  const ok = p.okAt ?? 0,
    failed = p.failedAt ?? 0;
  if (!ok && !failed) return { tone: "unknown", text: "Not read yet" };
  if (failed > ok)
    return {
      tone: "bad",
      text: p.error ? `Failed: ${p.error}` : "Failed",
      at: failed,
    };
  return { tone: "good", text: "Works", at: ok };
}

/** ConnectionStatus is the one-line verdict, for a page's header. */
export function ConnectionStatus({ record }: { record: ConnectionRecord }) {
  const v = connectionVerdict(record);
  return <Status tone={v.tone}>{v.text}</Status>;
}

/** ConnectionDetails is a page's line with the three facts, which opens to
 * the health of each part of the service. */
export function ConnectionDetails({
  record: r,
  parts,
}: {
  record: ConnectionRecord;
  parts?: PartHealth[];
}) {
  return (
    <details className="connection-details">
      <summary>
        <span>{r.configured ? "Connection saved" : "Setup incomplete"}</span>
        <span>
          {r.testedAt ? (
            <>
              Last test {r.testOk ? "passed" : "failed"} <Ago at={r.testedAt} />
            </>
          ) : (
            "No test with these settings"
          )}
        </span>
        <span>
          {r.readAt ? (
            <Ago at={r.readAt} prefix="Last successful read " />
          ) : (
            "No successful read yet"
          )}
        </span>
      </summary>
      <ConnectionFacts record={r} parts={parts} />
    </details>
  );
}

/** ConnectionFacts lists the three facts, and the health of each part. */
export function ConnectionFacts({
  record: r,
  parts = [],
}: {
  record: ConnectionRecord;
  parts?: PartHealth[];
}) {
  return (
    <Facts
      className="connection-facts"
      items={[
        [
          "Connection",
          r.configured ? (
            <Status tone="good">Saved</Status>
          ) : (
            <Status tone="warn">Setup incomplete</Status>
          ),
        ],
        [
          "Last Test",
          r.testedAt ? (
            <>
              <Status tone={r.testOk ? "good" : "bad"}>
                {r.testOk
                  ? "Passed"
                  : r.testError
                    ? `Failed: ${r.testError}`
                    : "Failed"}
              </Status>{" "}
              <Ago at={r.testedAt} />
            </>
          ) : (
            "Not run with these settings"
          ),
        ],
        [
          "Last Successful Read",
          r.readAt ? <Ago at={r.readAt} /> : "None with these settings",
        ],
        ...parts.map((p): [string, ReactNode] => {
          const s = partState(p);
          return [
            p.label,
            <>
              <Status tone={s.tone}>{s.text}</Status>{" "}
              {s.at ? <Ago at={s.at} /> : null}
            </>,
          ];
        }),
      ]}
    />
  );
}
