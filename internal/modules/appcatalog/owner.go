package appcatalog

import (
	"context"
	"errors"
	"slices"
	"strings"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/tenancy/workload"
)

// ownLabel is on every service of an installed app, with its install's ID.
const ownLabel = "wemanageit.app"

// errNotOurs is a Stack or containers under the app's name that belong to
// something else.
type errNotOurs struct{ name, server string }

func (e errNotOurs) Error() string {
	return "The Stack " + e.name + " on " + e.server + " does not carry this app's label, so it may be another one. Nothing was changed. Rename or remove it, or put the label " + ownLabel + " back"
}

// carries tells whether a Compose file is an install's: a service has its
// label, and none has another install's.
func carries(definition, id string) bool {
	values, err := appmanifest.LabelValues(definition, ownLabel)
	return err == nil && slices.Contains(values, id) && !slices.ContainsFunc(values, func(v string) bool { return v != "" && v != id })
}

// owns refuses unless what is on the server under an app's name is the
// app's: names are used again, and an action by name alone would reach
// whatever has the name now. Nothing at all under the name is fine.
func (m *Module) owns(ctx context.Context, i *install) error {
	definition, saved, err := m.Stacks.Saved(ctx, i.env, i.name)
	if err != nil {
		return errors.New("The app's Stack could not be read")
	}
	if saved && !carries(definition, i.id) {
		return errNotOurs{i.name, i.server}
	}
	list, err := m.containers(ctx, i.env)
	if err != nil {
		if saved {
			return nil
		}
		return errors.New("The containers on " + i.server + " could not be read, so nothing shows whose " + i.name + " is")
	}
	there, ours := false, false
	for _, c := range list {
		if c.project() != i.name {
			continue
		}
		there = true
		// A tenant's container inherits labels nobody checked, so what it
		// says is no proof; it is never an app of the platform's.
		if workload.LabelsUntrusted(c.Labels, c.name()) {
			return errNotOurs{i.name, i.server}
		}
		switch c.Labels[ownLabel] {
		case i.id:
			ours = true
		case "":
		default:
			return errNotOurs{i.name, i.server}
		}
	}
	if there && !ours {
		return errNotOurs{i.name, i.server}
	}
	return nil
}

// onlyRecord tells whether an app never came up and something else has its
// name now: there is nothing of it on the server to remove.
func onlyRecord(i *install, err error) bool {
	var other errNotOurs
	n := slices.IndexFunc(i.steps, func(s Step) bool { return s.Key == "deploy" })
	return errors.As(err, &other) && (n < 0 || i.steps[n].State != "done") && !slices.ContainsFunc(i.steps, func(s Step) bool { return s.Ref != "" })
}

// hostUsed says what already answers to a host name, or "": another app, a
// container on this server, or anything else Core knows.
func (m *Module) hostUsed(ctx context.Context, host, id string, in *InstallInput, server string, running []container, readErr error) (string, error) {
	var other string
	rows, err := m.DB.Query(ctx, `SELECT name FROM appcat_installs WHERE state<>'removed' AND id::text<>$2 AND options->'domain'->>'host'=$1 LIMIT 1`, host, id)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		err = rows.Scan(&other)
	}
	rows.Close()
	if err = errors.Join(err, rows.Err()); err != nil || other != "" {
		return "the app " + other, err
	}
	for _, c := range running {
		if c.project() != in.Name && slices.Contains(appmanifest.ProxyHosts(c.Labels), host) {
			return c.name() + " on " + server, nil
		}
	}
	if m.HostUsed == nil {
		return "", nil
	}
	// This server's proxy labels were read just now; what was collected
	// before may be older.
	fresh := in.EnvironmentID
	if readErr != nil {
		fresh = ""
	}
	return m.HostUsed(ctx, host, fresh)
}

// planHosts checks every host name the app would answer to that it does not
// already have.
func (m *Module) planHosts(ctx context.Context, v *Plan, id string, b built, in *InstallInput, own *install, server string, running []container, readErr error) {
	hosts, had := slices.Clone(b.inspection.Hosts), []string{}
	if own != nil {
		had = own.inspection().Hosts
	} else if in.Options.Domain.Mode != "none" {
		hosts = append(hosts, in.Options.Domain.Host)
	}
	slices.Sort(hosts)
	clash := false
	for _, h := range slices.Compact(hosts) {
		if slices.Contains(had, h) {
			continue
		}
		by, err := m.hostUsed(ctx, h, id, in, server, running, readErr)
		switch {
		case err != nil:
			clash = true
			v.Check("Domain", "unmet", "Whether "+h+" is free could not be checked. Try again shortly")
		case by != "":
			clash = true
			v.Check("Domain", "unmet", strings.ToUpper(by[:1])+by[1:]+" already uses "+h)
		}
	}
	if len(hosts) > 0 && !clash {
		v.Check("Domain", "met", "Nothing WeManageIt knows of uses "+strings.Join(slices.Compact(hosts), ", "))
	}
}
