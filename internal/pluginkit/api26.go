package pluginkit

// QuietTimes (plugin API 26) lets a plugin say when Servers are to be left
// alone, such as while an event is live. Source, a read handler, answers a
// list of {id, title, from, to, now}; Core asks it every five minutes. The
// plugin names no Server and holds nothing back itself: an administrator
// chooses the Servers and the rules per connection, on the section of type
// "quiet" the plugin puts on its page.
type QuietTimes struct {
	Source string `json:"source"`
}

// QuietTimes is the handler of the plugin's quietTimes contribution, "" for
// none or an older API.
func (m *Manifest) QuietTimes() string {
	if m.API < 26 || m.Contributes == nil || m.Contributes.QuietTimes == nil {
		return ""
	}
	return m.Contributes.QuietTimes.Source
}

func (m *Manifest) api26Problems(handler func(where, name, mode string), bad func(string, ...any)) {
	shown := false
	m.eachSection(func(v View, _ bool) { shown = shown || v.Type == "quiet" })
	if m.Contributes == nil || m.Contributes.QuietTimes == nil {
		return
	}
	if m.API < 26 {
		bad("contributes.quietTimes needs api 26")
	}
	handler("contributes.quietTimes", m.Contributes.QuietTimes.Source, "read")
	if !shown {
		bad("contributes.quietTimes needs a section of type quiet on the page, where administrators choose the Servers")
	}
}

// grants26 names what API 26 asks consent for: proposing quiet times.
func (m *Manifest) grants26() []string {
	if m.QuietTimes() == "" {
		return nil
	}
	return []string{"quiet-times"}
}
