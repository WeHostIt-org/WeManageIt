package main

// macOS keeps the agent's files under /Library/Application Support; Docker
// Desktop provides /var/run/docker.sock.
func defaultPaths() (keyFile, identity, socket string) {
	dir := "/Library/Application Support/WeManageIt"
	return dir + "/enrollment.key", dir + "/identity.json", "/var/run/docker.sock"
}
