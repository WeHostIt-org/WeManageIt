// The Connection tab of a database's page.
import CopyRow from "./CopyRow";
import { Facts, Panel } from "../../components/workspace";
import { address, engineLabel, type Instance } from "./model";
/** ConnectionPanels is the Connection tab: how to give the monitoring
 * login read access (administrators) and where the database is. */
export function ConnectionPanels({
  instance: i,
  detail,
  admin,
}: {
  instance: Instance;
  detail: Instance | null;
  admin: boolean;
}) {
  return (
    <>
      {admin &&
        detail?.setup &&
        (i.source === "core"
          ? detail.setup.commands.length > 0
          : !i.hasLogin) && (
          <Panel
            title={
              i.source === "core" ? "Read Access" : "Monitoring Login Setup"
            }
          >
            <p className="help-text">{detail.setup.note}</p>
            {detail.setup.commands.map((c, n) => (
              <CopyRow key={c} label={`Step ${n + 1}`} text={c} />
            ))}
          </Panel>
        )}
      <Panel title="Connection">
        <Facts
          items={[
            ["Engine", engineLabel(i.engine)],
            [
              "Address",
              i.source === "core" ? "Core's own connection" : address(i),
            ],
            ["Server", i.environmentName || undefined],
            ["Container", i.container || undefined],
            ["Stack", i.stackName || undefined],
            ["Image", i.image || undefined],
            ["TLS Mode", i.source === "core" ? undefined : i.tlsMode],
            ["User", i.username || undefined],
            ["Database", i.database || undefined],
            [
              "Background Interval",
              `Every ${i.backgroundSecondsUsed} s${i.backgroundSeconds === null ? " (default)" : ""}`,
            ],
            ["Role", i.role || undefined],
          ]}
        />
      </Panel>
    </>
  );
}
