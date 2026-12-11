package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// tenantRecord is one tenant of GET /api/tenants.
type tenantRecord struct {
	ID           int64  `json:"id"`
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	StatusReason string `json:"statusReason"`
	OwnerContact string `json:"ownerContact"`
	ExternalRef  string `json:"externalRef"`
	RetainUntil  string `json:"retainUntil,omitempty"`
	Version      int    `json:"version"`
	Usage        struct {
		Members            int `json:"members"`
		PendingInvitations int `json:"pendingInvitations"`
		OpenSupport        int `json:"openSupport"`
		ActiveSessions     int `json:"activeSessions"`
	} `json:"usage"`
}

type tenantInvitation struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Note      string `json:"note"`
	ExpiresAt string `json:"expiresAt"`
	State     string `json:"state"`
	Token     string `json:"token,omitempty"`
	Path      string `json:"path,omitempty"`
}

const tenantUsage = "usage: wmi tenant list | show <tenant> | create <slug> --name NAME [--contact C] [--ref R] [--owner-invite] [--days N] | suspend <tenant> --reason R | resume <tenant> | members <tenant> | invite <tenant> --role ROLE [--note N] [--days N] | invitations <tenant> | export <tenant> [--out FILE] | sections <tenant> | usage <tenant> | plans"

// tenants runs platform tenant administration (docs/TENANTS.md). It needs
// an API key of someone with the Tenant administration right. Archive and
// support access need a browser session, so they are not here.
func (c *CLI) tenants(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("tenant", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	name := fs.String("name", "", "the tenant's name")
	contact := fs.String("contact", "", "owner contact")
	ref := fs.String("ref", "", "external reference, such as a customer number")
	ownerInvite := fs.Bool("owner-invite", false, "create the first owner's invitation")
	days := fs.Int("days", 7, "invitation lifetime in days (1 to 30)")
	reason := fs.String("reason", "", "why the tenant is suspended; its members see it")
	role := fs.String("role", "", "owner, admin, operator, billing or viewer")
	note := fs.String("note", "", "a note shown with the invitation")
	out := fs.String("out", "", "write the export to FILE")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(tenantUsage)
	}
	// find names a tenant by slug or ID.
	find := func(ref string) (tenantRecord, error) {
		var list []tenantRecord
		if err := c.api(ctx, "GET", "/api/tenants", nil, &list); err != nil {
			return tenantRecord{}, err
		}
		ref = strings.ToLower(strings.TrimSpace(ref))
		for _, t := range list {
			if t.Slug == ref || strconv.FormatInt(t.ID, 10) == ref {
				return t, nil
			}
		}
		return tenantRecord{}, fmt.Errorf("no tenant %q", ref)
	}
	one := func() (tenantRecord, error) {
		if len(rest) != 2 {
			return tenantRecord{}, usageError(tenantUsage)
		}
		return find(rest[1])
	}
	path := func(t tenantRecord, suffix string) string {
		return "/api/tenants/" + strconv.FormatInt(t.ID, 10) + suffix
	}
	showTenant := func(t tenantRecord) error {
		if *asJSON {
			return c.printJSON(t)
		}
		fmt.Fprintf(c.Stdout, "%s (%s), ID %d: %s\n", t.Name, t.Slug, t.ID, t.Status)
		if t.StatusReason != "" {
			fmt.Fprintf(c.Stdout, "Reason: %s\n", t.StatusReason)
		}
		if t.RetainUntil != "" {
			fmt.Fprintf(c.Stdout, "Data kept until: %s\n", t.RetainUntil)
		}
		fmt.Fprintf(c.Stdout, "Members %d, open invitations %d, support access %d, sessions %d\n", t.Usage.Members, t.Usage.PendingInvitations, t.Usage.OpenSupport, t.Usage.ActiveSessions)
		fmt.Fprintf(c.Stdout, "Sign-in address: /t/%s\n", t.Slug)
		return nil
	}
	showInvitation := func(i tenantInvitation) {
		fmt.Fprintf(c.Stdout, "Invitation for %s, until %s. Shown once; send it privately:\n%s\n", i.Role, i.ExpiresAt, i.Path)
	}
	switch rest[0] {
	case "list", "ls":
		var list []tenantRecord
		if err := c.api(ctx, "GET", "/api/tenants", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		if len(list) == 0 {
			fmt.Fprintln(c.Stdout, "No tenants.")
			return nil
		}
		rows := [][]string{}
		for _, t := range list {
			rows = append(rows, []string{strconv.FormatInt(t.ID, 10), t.Slug, t.Name, t.Status, strconv.Itoa(t.Usage.Members)})
		}
		c.table("ID\tSLUG\tNAME\tSTATUS\tMEMBERS", rows)
		return nil
	case "show":
		t, err := one()
		if err != nil {
			return err
		}
		return showTenant(t)
	case "create":
		if len(rest) != 2 || *name == "" {
			return usageError(tenantUsage)
		}
		var created struct {
			Tenant     tenantRecord      `json:"tenant"`
			Invitation *tenantInvitation `json:"invitation"`
		}
		body := map[string]any{"slug": rest[1], "name": *name, "ownerContact": *contact, "externalRef": *ref, "ownerInvitation": *ownerInvite, "invitationDays": *days}
		if err := c.api(ctx, "POST", "/api/tenants", body, &created); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(created)
		}
		if err := showTenant(created.Tenant); err != nil {
			return err
		}
		if created.Invitation != nil {
			showInvitation(*created.Invitation)
		}
		return nil
	case "suspend":
		t, err := one()
		if err != nil {
			return err
		}
		if strings.TrimSpace(*reason) == "" {
			return usageError("give --reason; the tenant's members see it")
		}
		if err := c.api(ctx, "POST", path(t, "/suspend"), map[string]string{"reason": *reason}, &t); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "%s is suspended: read-only for its members from their next request. Its servers keep running.\n", t.Slug)
		return nil
	case "resume":
		t, err := one()
		if err != nil {
			return err
		}
		if err := c.api(ctx, "POST", path(t, "/resume"), nil, &t); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "%s is active again.\n", t.Slug)
		return nil
	case "members":
		t, err := one()
		if err != nil {
			return err
		}
		var members []struct {
			Username  string `json:"username"`
			Role      string `json:"role"`
			MFA       bool   `json:"mfa"`
			RemovedAt string `json:"removedAt,omitempty"`
		}
		if err := c.api(ctx, "GET", path(t, "/members"), nil, &members); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(members)
		}
		if len(members) == 0 {
			fmt.Fprintln(c.Stdout, "No members yet.")
			return nil
		}
		rows := [][]string{}
		for _, m := range members {
			state := "active"
			if m.RemovedAt != "" {
				state = "removed " + m.RemovedAt
			}
			second := "no"
			if m.MFA {
				second = "yes"
			}
			rows = append(rows, []string{m.Username, m.Role, second, state})
		}
		c.table("USERNAME\tROLE\tSECOND FACTOR\tSTATE", rows)
		return nil
	case "invite":
		t, err := one()
		if err != nil {
			return err
		}
		if *role == "" {
			return usageError("give --role: owner, admin, operator, billing or viewer")
		}
		var inv tenantInvitation
		if err := c.api(ctx, "POST", path(t, "/invitations"), map[string]any{"role": *role, "note": *note, "days": *days}, &inv); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(inv)
		}
		showInvitation(inv)
		return nil
	case "invitations":
		t, err := one()
		if err != nil {
			return err
		}
		var list []tenantInvitation
		if err := c.api(ctx, "GET", path(t, "/invitations"), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		if len(list) == 0 {
			fmt.Fprintln(c.Stdout, "No invitations.")
			return nil
		}
		rows := [][]string{}
		for _, i := range list {
			rows = append(rows, []string{i.ID, i.Role, i.State, i.ExpiresAt, i.Note})
		}
		c.table("ID\tROLE\tSTATE\tEXPIRES\tNOTE", rows)
		return nil
	case "export":
		t, err := one()
		if err != nil {
			return err
		}
		var doc map[string]any
		if err := c.api(ctx, "GET", path(t, "/export"), nil, &doc); err != nil {
			return err
		}
		if *out == "" {
			return c.printJSON(doc)
		}
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		saved := c.Stdout
		c.Stdout = f
		err = c.printJSON(doc)
		c.Stdout = saved
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			fmt.Fprintf(c.Stdout, "Wrote %s.\n", *out)
		}
		return err
	case "sections":
		t, err := one()
		if err != nil {
			return err
		}
		var s struct {
			Catalog []struct {
				Key   string `json:"key"`
				Label string `json:"label"`
				Fixed bool   `json:"fixed"`
			} `json:"catalog"`
			Withheld []string `json:"withheld"`
		}
		if err := c.api(ctx, "GET", path(t, "/sections"), nil, &s); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(s)
		}
		rows := [][]string{}
		for _, sec := range s.Catalog {
			state := "available"
			if sec.Fixed {
				state = "always on"
			}
			for _, w := range s.Withheld {
				if w == sec.Key {
					state = "withheld"
				}
			}
			rows = append(rows, []string{sec.Key, sec.Label, state})
		}
		c.table("SECTION\tNAME\tSTATE", rows)
		return nil
	case "usage":
		t, err := one()
		if err != nil {
			return err
		}
		var q struct {
			PlanName string `json:"planName"`
			Usage    []struct {
				Label string `json:"label"`
				Unit  string `json:"unit"`
				Used  int64  `json:"used"`
				Soft  *int64 `json:"soft"`
				Hard  *int64 `json:"hard"`
				State string `json:"state"`
			} `json:"usage"`
		}
		if err := c.api(ctx, "GET", path(t, "/quota"), nil, &q); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(q)
		}
		plan := q.PlanName
		if plan == "" {
			plan = "none"
		}
		fmt.Fprintf(c.Stdout, "Plan: %s\n", plan)
		limit := func(p *int64) string {
			if p == nil {
				return "-"
			}
			return strconv.FormatInt(*p, 10)
		}
		rows := [][]string{}
		for _, u := range q.Usage {
			rows = append(rows, []string{u.Label, strconv.FormatInt(u.Used, 10), limit(u.Soft), limit(u.Hard), u.State})
		}
		c.table("QUANTITY\tUSED\tWARNING AT\tLIMIT\tSTATE", rows)
		return nil
	case "plans":
		var plans []struct {
			ID       int64  `json:"id"`
			Name     string `json:"name"`
			Archived bool   `json:"archived"`
			Tenants  int    `json:"tenants"`
			Limits   map[string]struct {
				Hard *int64 `json:"hard"`
			} `json:"limits"`
		}
		if err := c.api(ctx, "GET", "/api/tenancy/plans", nil, &plans); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(plans)
		}
		rows := [][]string{}
		for _, p := range plans {
			var limits []string
			for k, l := range p.Limits {
				if l.Hard != nil {
					limits = append(limits, k+"="+strconv.FormatInt(*l.Hard, 10))
				}
			}
			sort.Strings(limits)
			state := "active"
			if p.Archived {
				state = "archived"
			}
			rows = append(rows, []string{strconv.FormatInt(p.ID, 10), p.Name, state, strconv.Itoa(p.Tenants), strings.Join(limits, " ")})
		}
		c.table("ID\tPLAN\tSTATE\tTENANTS\tLIMITS", rows)
		return nil
	case "archive", "support":
		return usageError("archive, support access and withholding sections need a browser session with a fresh sign-in: use Security & access, Tenants")
	}
	return usageError("unknown tenant command " + rest[0])
}
