// The database a container runs, on the container's Observe tab: the same
// charts as the database's own History.
import { Panel } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import { DatabaseHistory } from "./History";
import { databaseHash, databaseIn, engineLabel, type Instance } from "./model";

export default function ContainerHistory({
  environment,
  container,
}: {
  environment: string;
  container: string;
}) {
  const read = useList<Instance[]>("/databases");
  const found = databaseIn(read.data ?? [], environment, container);
  if (!found) return null;
  const monitored = found.status === "monitored" || found.status === "core";
  return (
    <>
      <Panel
        title="Database"
        meta={`${engineLabel(found.engine)}${found.version ? " " + found.version : ""}`}
        action={
          <a
            className="button"
            href={databaseHash(found.id, monitored ? "" : "connection")}
          >
            Open Database
          </a>
        }
      >
        <p className="muted">
          {monitored
            ? "The charts below are what this database reported."
            : "This container runs a database that is not monitored. Add a monitoring login on its page to record its connections, transactions and memory."}
        </p>
      </Panel>
      {monitored && <DatabaseHistory id={found.id} engine={found.engine} />}
    </>
  );
}
