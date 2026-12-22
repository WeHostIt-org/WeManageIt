import { assert, test } from "../observe/lib/testing";
import { detailHash } from "../../lib/workspaces";
import { viewEnvironment } from "./open";

const opened = (kind: string) => {
  let at = "";
  viewEnvironment(
    { id: "e1", kind },
    (id, tab) => (at = detailHash({ kind: "server", environment: id, tab })),
    (id) => (at = "cluster " + id),
  );
  return at;
};

test("View Containers opens the Server's Containers tab", () => {
  assert.equal(opened("docker"), "#server/e1/containers");
});

test("View Cluster opens the cluster", () => {
  assert.equal(opened("kubernetes"), "cluster e1");
});
