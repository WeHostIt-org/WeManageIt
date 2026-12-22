// viewEnvironment is what View Containers and View Cluster on an
// environment's card open: the Server's Containers tab, or the cluster.
export function viewEnvironment(
  e: { id: string; kind: string },
  onServer: (id: string, tab: string) => void,
  onCluster: (id: string) => void,
) {
  if (e.kind === "kubernetes") onCluster(e.id);
  else onServer(e.id, "containers");
}
