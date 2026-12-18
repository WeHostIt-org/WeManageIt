package proxmox

// Proxmox backup jobs (Datacenter, Backup): list, create, edit, run now
// and remove, with the schedule, the guests, the mode, retention, the
// storage and the notes template.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func (m *Module) registerBackupJobs(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/backup-jobs", m.backupJobs)
	mux.HandleFunc("POST /api/proxmox/{id}/backup-jobs", m.saveBackupJob)
	mux.HandleFunc("PUT /api/proxmox/{id}/backup-jobs/{job}", m.saveBackupJob)
	mux.HandleFunc("DELETE /api/proxmox/{id}/backup-jobs/{job}", m.removeBackupJob)
	mux.HandleFunc("POST /api/proxmox/{id}/backup-jobs/{job}/run", m.runBackupJobNow)
	m.Jobs.Handle("proxmox.backup-job", m.runBackupJob)
}

// PVEBackupJob is a Proxmox backup job.
type PVEBackupJob struct {
	ID       string `json:"id"`
	Enabled  bool   `json:"enabled"`
	Schedule string `json:"schedule"`
	Storage  string `json:"storage"`
	Mode     string `json:"mode"`
	// All backs up every guest but Exclude; otherwise VMIDs, or Pool.
	All      bool   `json:"all"`
	VMIDs    []int  `json:"vmids"`
	Exclude  []int  `json:"exclude"`
	Pool     string `json:"pool"`
	Node     string `json:"node"`
	Compress string `json:"compress"`
	// Retention is Proxmox's prune-backups (keep-last=3,keep-daily=7).
	Retention     string `json:"retention"`
	NotesTemplate string `json:"notesTemplate"`
	Comment       string `json:"comment"`
	NextRun       *int64 `json:"nextRun,omitempty"`
	// Other are the job's options this form does not edit (bandwidth,
	// fleecing, notifications and the like): kept as they are on a change
	// unless named in RemoveOptions. Script is a hook script, shown only.
	Other         map[string]string `json:"other,omitempty"`
	Script        string            `json:"script,omitempty"`
	RemoveOptions []string          `json:"removeOptions,omitempty"`
}

// formKeys are the options the form edits; jobOnlyKeys say which guests
// and when, and are not vzdump options.
var (
	formKeys    = []string{"id", "enabled", "schedule", "storage", "mode", "all", "vmid", "exclude", "pool", "node", "compress", "prune-backups", "notes-template", "comment", "type", "next-run", "script"}
	jobOnlyKeys = []string{"id", "enabled", "schedule", "type", "next-run", "comment", "repeat-missed", "all", "exclude", "pool", "vmid", "node", "starttime", "dow"}
	optionKey   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)
)

// otherOptions are a job's options outside formKeys, as text.
func otherOptions(v map[string]any) map[string]string {
	out := map[string]string{}
	for k, x := range v {
		if slices.Contains(formKeys, k) || !optionKey.MatchString(k) || len(out) >= 50 {
			continue
		}
		switch t := x.(type) {
		case string:
			out[k] = clean(t, 500)
		case float64:
			out[k] = strconv.FormatFloat(t, 'f', -1, 64)
		}
	}
	return out
}

var (
	backupJobID  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{2,40}$`)
	calendarSpec = regexp.MustCompile(`^[A-Za-z0-9 :*/,.~-]{1,64}$`)
	retentionKey = []string{"keep-last", "keep-hourly", "keep-daily", "keep-weekly", "keep-monthly", "keep-yearly", "keep-all"}
	poolName     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
)

func intList(s string) []int {
	out := []int{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if n, err := strconv.Atoi(f); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

func (m *Module) backupJobs(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var raw []map[string]any
	if err := c.Get(r.Context(), "/cluster/backup", &raw); err != nil {
		platform.Error(w, 502, "Could not read the backup jobs: "+err.Error())
		return
	}
	out := []PVEBackupJob{}
	str := func(v map[string]any, k string) string { s, _ := v[k].(string); return clean(s, 1024) }
	for _, v := range raw {
		j := PVEBackupJob{ID: str(v, "id"), Schedule: str(v, "schedule"), Storage: str(v, "storage"), Mode: str(v, "mode"), Pool: str(v, "pool"), Node: str(v, "node"),
			Compress: str(v, "compress"), Retention: str(v, "prune-backups"), NotesTemplate: str(v, "notes-template"), Comment: str(v, "comment"),
			VMIDs: intList(fmt.Sprint(v["vmid"])), Exclude: intList(fmt.Sprint(v["exclude"]))}
		if !backupJobID.MatchString(j.ID) {
			continue
		}
		j.Other, j.Script = otherOptions(v), str(v, "script")
		j.Enabled = fmt.Sprint(v["enabled"]) != "0"
		j.All = fmt.Sprint(v["all"]) == "1"
		if n, ok := v["next-run"].(float64); ok {
			t := int64(n)
			j.NextRun = &t
		}
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b PVEBackupJob) int { return strings.Compare(a.ID, b.ID) })
	platform.JSON(w, 200, out)
}

// backupJobForm checks a job against the cluster and builds the form.
func backupJobForm(j PVEBackupJob, inv Inventory, create bool) (url.Values, error) {
	f := url.Values{}
	j.Schedule, j.Storage = strings.TrimSpace(j.Schedule), strings.TrimSpace(j.Storage)
	if !calendarSpec.MatchString(j.Schedule) {
		return nil, errors.New("Give a schedule in Proxmox's calendar form, such as 02:00 or sat 03:30")
	}
	if !storageName.MatchString(j.Storage) || !slices.ContainsFunc(inv.Storage, func(s Storage) bool {
		return s.Name == j.Storage && strings.Contains(s.Content, "backup")
	}) {
		return nil, errors.New("Choose a storage that holds backups")
	}
	j.Mode = firstNonEmpty(j.Mode, "snapshot")
	if !slices.Contains([]string{"snapshot", "suspend", "stop"}, j.Mode) {
		return nil, errors.New("Choose snapshot, suspend or stop mode")
	}
	j.Compress = firstNonEmpty(j.Compress, "zstd")
	if !slices.Contains([]string{"zstd", "lzo", "gzip", "0"}, j.Compress) {
		return nil, errors.New("Choose zstd, lzo, gzip or no compression")
	}
	known := func(ids []int) error {
		for _, id := range ids {
			if !slices.ContainsFunc(inv.Guests, func(g Guest) bool { return g.VMID == id }) {
				return fmt.Errorf("Guest %d is not in the cluster", id)
			}
		}
		return nil
	}
	switch {
	case j.All:
		if err := known(j.Exclude); err != nil {
			return nil, err
		}
		f.Set("all", "1")
		if len(j.Exclude) > 0 {
			f.Set("exclude", joinInts(j.Exclude))
		}
	case j.Pool != "":
		if !poolName.MatchString(j.Pool) {
			return nil, errors.New("Choose a pool")
		}
		f.Set("pool", j.Pool)
	default:
		if len(j.VMIDs) == 0 {
			return nil, errors.New("Choose the guests, a pool or all guests")
		}
		if err := known(j.VMIDs); err != nil {
			return nil, err
		}
		f.Set("vmid", joinInts(j.VMIDs))
	}
	if j.Node != "" {
		if !slices.ContainsFunc(inv.Nodes, func(n Node) bool { return n.Name == j.Node }) {
			return nil, errors.New("Choose a node of the cluster")
		}
		f.Set("node", j.Node)
	}
	if j.Retention != "" {
		for _, part := range strings.Split(j.Retention, ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if n, err := strconv.Atoi(v); !ok || !slices.Contains(retentionKey, k) || err != nil || n < 0 || n > 10000 {
				return nil, errors.New("Give retention as keep-last=3,keep-daily=7 and the like")
			}
		}
		f.Set("prune-backups", j.Retention)
	}
	if strings.ContainsAny(j.NotesTemplate+j.Comment, "\r\n\x00") || len(j.NotesTemplate) > 1024 || len(j.Comment) > 200 {
		return nil, errors.New("Keep the notes template and comment to one line")
	}
	if j.NotesTemplate != "" {
		f.Set("notes-template", j.NotesTemplate)
	}
	if j.Comment != "" {
		f.Set("comment", j.Comment)
	}
	f.Set("schedule", j.Schedule)
	f.Set("storage", j.Storage)
	f.Set("mode", j.Mode)
	f.Set("compress", j.Compress)
	f.Set("enabled", map[bool]string{true: "1", false: "0"}[j.Enabled])
	if create && j.ID != "" {
		if !backupJobID.MatchString(j.ID) {
			return nil, errors.New("Name the job with letters, digits, - and _ (3 to 41)")
		}
		f.Set("id", j.ID)
	}
	return f, nil
}

func (m *Module) saveBackupJob(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in PVEBackupJob
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, id := r.Context(), r.PathValue("id"), r.PathValue("job")
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	create := id == ""
	if !create && !backupJobID.MatchString(id) {
		platform.Error(w, 404, "Backup job not found")
		return
	}
	f, err := backupJobForm(in, inv, create)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	label := "Change backup job " + id
	if create {
		label = "Create a backup job"
	}
	if !m.guarded(w, r, "proxmox.backupjob.save", label, "", "", false) {
		return
	}
	if create {
		err = c.Post(ctx, "/cluster/backup", f, nil)
	} else {
		// Fields left out are removed, so the job is exactly what was sent.
		del := []string{}
		for _, k := range []string{"vmid", "exclude", "pool", "node", "prune-backups", "notes-template", "comment", "all"} {
			if !f.Has(k) {
				del = append(del, k)
			}
		}
		// Options the form does not have stay unless removed by name.
		for _, k := range in.RemoveOptions {
			if !optionKey.MatchString(k) || slices.Contains(formKeys, k) && k != "script" {
				platform.Error(w, 400, k+" is not an option this form can remove")
				return
			}
			del = append(del, k)
		}
		if len(del) > 0 {
			f.Set("delete", strings.Join(del, ","))
		}
		err = c.Put(ctx, "/cluster/backup/"+url.PathEscape(id), f, nil)
	}
	m.answer(w, r, "proxmox.backupjob.save", cluster+"/"+firstNonEmpty(id, in.ID), err, map[string]any{"schedule": f.Get("schedule"), "storage": f.Get("storage"), "create": create, "removed": in.RemoveOptions}, nil)
}

func (m *Module) removeBackupJob(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("job")
	if !backupJobID.MatchString(id) {
		platform.Error(w, 404, "Backup job not found")
		return
	}
	if !m.guarded(w, r, "proxmox.backupjob.remove", "Remove backup job "+id, id, in.Confirm, true) {
		return
	}
	err := c.Delete(r.Context(), "/cluster/backup/"+url.PathEscape(id), nil)
	m.answer(w, r, "proxmox.backupjob.remove", r.PathValue("id")+"/"+id, err, nil, nil)
}

type backupJobRun struct {
	Integration string     `json:"integration"`
	Job         string     `json:"job"`
	Nodes       []vzdumpOn `json:"nodes"`
}

type vzdumpOn struct {
	Node string     `json:"node"`
	Form url.Values `json:"form"`
}

// runBackupJobNow runs a job at once, as Proxmox's Run Now does: vzdump on
// each node with the job's guests there.
func (m *Module) runBackupJobNow(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	ctx, cluster, id := r.Context(), r.PathValue("id"), r.PathValue("job")
	if !backupJobID.MatchString(id) {
		platform.Error(w, 404, "Backup job not found")
		return
	}
	var raw map[string]any
	if err := c.Get(ctx, "/cluster/backup/"+url.PathEscape(id), &raw); err != nil {
		platform.Error(w, 404, "Backup job not found")
		return
	}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	str := func(k string) string { s, _ := raw[k].(string); return s }
	// Run Now runs what the schedule would: every vzdump option of the job,
	// with Proxmox's defaults where it has none.
	base := url.Values{"mode": {"snapshot"}, "compress": {"zstd"}}
	for k, v := range raw {
		if slices.Contains(jobOnlyKeys, k) || !optionKey.MatchString(k) {
			continue
		}
		switch t := v.(type) {
		case string:
			base.Set(k, t)
		case float64:
			base.Set(k, strconv.FormatFloat(t, 'f', -1, 64))
		}
	}
	if !storageName.MatchString(base.Get("storage")) {
		platform.Error(w, 409, "The job's storage is not one WeManageIt can use")
		return
	}
	run := backupJobRun{Integration: cluster, Job: id}
	only := str("node")
	all := fmt.Sprint(raw["all"]) == "1"
	exclude, chosen := intList(fmt.Sprint(raw["exclude"])), intList(fmt.Sprint(raw["vmid"]))
	pool := str("pool")
	members := []int{}
	if pool != "" {
		var pv struct {
			Members []struct {
				VMID number `json:"vmid"`
			} `json:"members"`
		}
		if !poolName.MatchString(pool) || c.Get(ctx, "/pools/"+url.PathEscape(pool), &pv) != nil {
			platform.Error(w, 502, "Could not read the job's pool")
			return
		}
		for _, mb := range pv.Members {
			members = append(members, int(mb.VMID))
		}
	}
	for _, n := range inv.Nodes {
		if n.Status != "online" || only != "" && n.Name != only {
			continue
		}
		ids := []int{}
		for _, g := range inv.Guests {
			if g.Node != n.Name || g.Template {
				continue
			}
			if all && !slices.Contains(exclude, g.VMID) || !all && pool == "" && slices.Contains(chosen, g.VMID) || pool != "" && slices.Contains(members, g.VMID) {
				ids = append(ids, g.VMID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		f := url.Values{}
		for k, v := range base {
			f[k] = v
		}
		f.Set("vmid", joinInts(ids))
		run.Nodes = append(run.Nodes, vzdumpOn{Node: n.Name, Form: f})
	}
	if len(run.Nodes) == 0 {
		platform.Error(w, 409, "The job has no guests on an online node")
		return
	}
	if !m.guarded(w, r, "proxmox.backupjob.run", "Run backup job "+id, "", "", false) {
		return
	}
	j, err := m.Jobs.Enqueue(platform.WithChangeChecked(ctx), platform.CurrentUser(r), "proxmox.backup-job", "proxmox-backupjob:"+cluster+":"+id, "Run backup job "+id, run)
	m.networkAudit(r, "proxmox.backupjob.run", cluster+"/"+id, err, map[string]any{"nodes": len(run.Nodes)})
	jobs.Accepted(w, j, err)
}

func (m *Module) runBackupJob(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var j backupJobRun
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid backup job run")
	}
	note := func(format string, args ...any) { fmt.Fprintln(out, fmt.Sprintf(format, args...)) }
	c, _, err := m.Connect(ctx, j.Integration)
	if err != nil {
		return err
	}
	poll := m.Poll
	if poll == 0 {
		poll = 3 * time.Second
	}
	failed := 0
	for _, n := range j.Nodes {
		if !nodeName.MatchString(n.Node) {
			continue
		}
		var upid string
		if err := c.Post(ctx, "/nodes/"+url.PathEscape(n.Node)+"/vzdump", n.Form, &upid); err != nil {
			note("%s: Proxmox refused the backup: %s", n.Node, err.Error())
			failed++
			continue
		}
		note("%s: backing up %s to %s.", n.Node, n.Form.Get("vmid"), n.Form.Get("storage"))
		if err := m.follow(ctx, c, n.Node, upid, 12*time.Hour, poll, note, out); err != nil {
			note("%s: %s", n.Node, err.Error())
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d nodes did not finish their backups", failed, len(j.Nodes))
	}
	return nil
}
