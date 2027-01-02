package devices

import "wemanageit/internal/agentprotocol"

// tidyExtra bounds what a device says about its accounts, roles, programs
// and what its roles serve.
func tidyExtra(l *agentprotocol.Live) {
	l.Users, _ = cut(l.Users, 2000)
	for i := range l.Users {
		u := &l.Users[i]
		u.Name, u.FullName, u.Description = clean(u.Name, 200), clean(u.FullName, 256), clean(u.Description, 500)
		u.LastSignIn, u.PasswordSet, u.Groups = when(u.LastSignIn), when(u.PasswordSet), cleanAll(u.Groups, 200, 256)
	}
	l.Groups, _ = cut(l.Groups, 1000)
	for i := range l.Groups {
		g := &l.Groups[i]
		g.Name, g.Description, g.Members = clean(g.Name, 256), clean(g.Description, 500), cleanAll(g.Members, 1000, 300)
	}
	l.Roles, _ = cut(l.Roles, 1000)
	for i := range l.Roles {
		r := &l.Roles[i]
		r.Name, r.Title, r.Description, r.Kind = clean(r.Name, 200), clean(r.Title, 300), clean(r.Description, 1000), oneOf(r.Kind, "feature", "role", "service", "feature")
	}
	l.Has = cleanAll(l.Has, 10, 20)
	l.Managers = cleanAll(l.Managers, 10, 40)
	l.Programs, _ = cut(l.Programs, 2000)
	for i := range l.Programs {
		p := &l.Programs[i]
		p.ID, p.Name, p.Version, p.Newer, p.From = clean(p.ID, 200), clean(p.Name, 300), clean(p.Version, 100), clean(p.Newer, 100), oneOf(p.From, "", "winget", "chocolatey")
	}
	l.Sites, _ = cut(l.Sites, 1000)
	for i := range l.Sites {
		s := &l.Sites[i]
		s.Name, s.Path, s.Pool = clean(s.Name, 300), clean(s.Path, 1000), clean(s.Pool, 300)
		s.Bindings, _ = cut(s.Bindings, 100)
		for j := range s.Bindings {
			b := &s.Bindings[j]
			b.Address, b.Certificate, b.Until = clean(b.Address, 500), clean(b.Certificate, 300), when(b.Until)
		}
	}
	l.Pools, _ = cut(l.Pools, 1000)
	for i := range l.Pools {
		p := &l.Pools[i]
		p.Name, p.Runtime, p.Account = clean(p.Name, 300), clean(p.Runtime, 100), clean(p.Account, 300)
	}
	l.VMs, _ = cut(l.VMs, 2000)
	for i := range l.VMs {
		v := &l.VMs[i]
		v.ID, v.Name, v.State, v.Started = clean(v.ID, 64), clean(v.Name, 300), oneOf(v.State, "changing", "running", "off", "saved", "paused", "changing"), when(v.Started)
		v.Addresses, v.Switches, v.Replication = cleanAll(v.Addresses, 50, 64), cleanAll(v.Switches, 50, 200), oneOf(v.Replication, "", "normal", "warning", "critical")
	}
	if d := l.Domain; d != nil {
		d.Name, d.Forest, d.Level = clean(d.Name, 256), clean(d.Forest, 256), clean(d.Level, 100)
		d.Controllers, _ = cut(d.Controllers, 500)
		for i := range d.Controllers {
			c := &d.Controllers[i]
			c.Name, c.System, c.Site, c.Jobs = clean(c.Name, 256), clean(c.System, 200), clean(c.Site, 200), cleanAll(c.Jobs, 10, 40)
		}
		d.Partners, _ = cut(d.Partners, 500)
		for i := range d.Partners {
			p := &d.Partners[i]
			p.Name, p.LastSuccess = clean(p.Name, 256), when(p.LastSuccess)
		}
		d.Users, _ = cut(d.Users, 500)
		for i := range d.Users {
			u := &d.Users[i]
			u.Name, u.FullName, u.Path = clean(u.Name, 256), clean(u.FullName, 256), clean(u.Path, 1000)
			u.LastSignIn, u.PasswordSet, u.Groups = when(u.LastSignIn), when(u.PasswordSet), cleanAll(u.Groups, 200, 256)
		}
	}
	l.Instances, _ = cut(l.Instances, 50)
	for i := range l.Instances {
		s := &l.Instances[i]
		s.Name, s.Version, s.Edition, s.Problem = clean(s.Name, 128), clean(s.Version, 64), clean(s.Edition, 128), clean(s.Problem, 500)
		s.Databases, _ = cut(s.Databases, 2000)
		for j := range s.Databases {
			b := &s.Databases[j]
			b.Name, b.State, b.Recovery = clean(b.Name, 128), clean(b.State, 40), clean(b.Recovery, 40)
			b.LastBackup, b.LastLog = when(b.LastBackup), when(b.LastLog)
		}
	}
	if w := l.Work; w != nil {
		w.What, w.Action, w.Name, w.Text = clean(w.What, 40), clean(w.Action, 40), clean(w.Name, 300), clean(w.Text, 1000)
		w.State, w.Started, w.Ended = oneOf(w.State, "running", "running", "done", "failed"), when(w.Started), when(w.Ended)
	}
}
