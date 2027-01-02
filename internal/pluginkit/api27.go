package pluginkit

// Plugin API 27 adds host `servers.read`: ctx.servers.state() says how the
// Servers are doing that an administrator chose for the connection under
// Quiet Times (api26.go), so a service can show its own people the state of
// what it runs on. The plugin cannot ask for others.
func (m *Manifest) api27Problems(bad func(string, ...any)) {
	if !m.HostAllowed("servers.read") {
		return
	}
	if m.API < 27 {
		bad("host servers.read needs api 27")
	}
	if m.QuietTimes() == "" {
		bad("host servers.read needs contributes.quietTimes, where administrators choose the Servers")
	}
}
