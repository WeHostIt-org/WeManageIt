// Pull Sources (Observe › Ingestion › Pull Sources, administrators): what
// Core or an agent goes and reads, rather than what is sent to it. Scrape
// jobs read Prometheus addresses, SNMP devices are switches, UPSs and
// printers, and subscriptions listen to brokers.
import type { Environment } from "../../../lib/api";
import { ScrapeJobs } from "./ScrapeJobs";
import { SnmpDevices } from "./SnmpDevices";
import { Subscriptions } from "./Subscriptions";

export function PullSourcesTab({
  environments,
}: {
  environments: Environment[];
}) {
  return (
    <div className="ox-panels">
      <ScrapeJobs environments={environments} />
      <SnmpDevices environments={environments} />
      <Subscriptions environments={environments} />
    </div>
  );
}
