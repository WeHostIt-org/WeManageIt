package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The backup server's operations, by the names the retired plugin's
// handlers had, so its compatibility route, Flow steps and the built-in
// page share them. Each reads or changes Proxmox Backup Server through its
// REST API (https://pbs.proxmox.com/docs/api-viewer/). Writes need the
// server's Allow changes; destructive ones are confirmed by typing what
// they remove, and the riskiest need a recent sign-in.

// pbsArgs are an operation's inputs.
type pbsArgs map[string]any

// s is an input as trimmed text; raw keeps it as typed.
func (a pbsArgs) s(k string) string   { return strings.TrimSpace(str(a[k])) }
func (a pbsArgs) raw(k string) string { return str(a[k]) }
func (a pbsArgs) b(k string) bool     { return truthy(a[k]) }
func (a pbsArgs) has(k string) bool   { _, ok := a[k]; return ok && a[k] != nil }
func (a pbsArgs) n(k string) *float64 {
	if a.s(k) == "" {
		return nil
	}
	return num(a[k])
}

// dry is a dry-run switch that is on unless turned off.
func (a pbsArgs) dry(k string) bool { return !a.has(k) || a.b(k) }

// pbsHandler is one operation.
type pbsHandler struct {
	Label string `json:"label"`
	Write bool   `json:"write"`
	// Confirm names the input a destructive change is confirmed with: the
	// caller sends its value again as confirm. With DryRun, a dry run
	// needs no confirmation.
	Confirm string `json:"confirm,omitempty"`
	DryRun  string `json:"dryRun,omitempty"`
	// Recent needs a sign-in within the last few minutes.
	Recent bool `json:"recent,omitempty"`
	fn     func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error)
}

var pbsName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

func needName(v, what string) (string, error) {
	v = strings.TrimSpace(v)
	if !pbsName.MatchString(v) {
		return "", errors.New(what)
	}
	return v, nil
}

// ds is a datastore's API path, after checking its name.
func ds(store string) (string, error) {
	s, err := needName(store, "Choose a datastore")
	if err != nil {
		return "", err
	}
	return "/admin/datastore/" + url.PathEscape(s), nil
}

// started reports a task PBS started; the Tasks tab follows its UPID.
func started(what string, upid any) map[string]any {
	return map[string]any{"message": what + " started as task " + str(upid) + ". Follow it on the Tasks tab.", "upid": str(upid)}
}

func msg(format string, args ...any) map[string]any {
	return map[string]any{"message": fmt.Sprintf(format, args...)}
}

// snapshotName names a snapshot type/id/time with the time as PBS shows
// it (vm/100/2026-10-11T02:00:00Z).
func snapshotName(typ, id, at any) string {
	t := str(at)
	if n := num(at); n != nil && *n > 0 {
		t = time.Unix(int64(*n), 0).UTC().Format(time.RFC3339)
	}
	return str(typ) + "/" + str(id) + "/" + t
}

func parseSnapshot(name string) (map[string]any, error) {
	first, last := strings.Index(name, "/"), strings.LastIndex(name, "/")
	if first <= 0 || last <= first {
		return nil, errors.New("Choose a snapshot")
	}
	typ, id, at := name[:first], name[first+1:last], name[last+1:]
	var when int64
	if n, err := time.Parse(time.RFC3339, at); err == nil {
		when = n.Unix()
	} else if f := num(at); f != nil {
		when = int64(*f)
	} else {
		return nil, errors.New(name + " is not a snapshot")
	}
	if (typ != "vm" && typ != "ct" && typ != "host") || id == "" {
		return nil, errors.New(name + " is not a snapshot")
	}
	return map[string]any{"backup-type": typ, "backup-id": id, "backup-time": when}, nil
}

func parseGroup(name string) (map[string]any, error) {
	typ, id, ok := strings.Cut(name, "/")
	if !ok || (typ != "vm" && typ != "ct" && typ != "host") || id == "" {
		return nil, errors.New("Choose a backup group")
	}
	return map[string]any{"backup-type": typ, "backup-id": id}, nil
}

// withNS adds the namespace when one is chosen; the root has none.
func withNS(p map[string]any, ns string) map[string]any {
	if ns = strings.TrimSpace(ns); ns != "" {
		p["ns"] = ns
	}
	return p
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// tolerate turns a missing privilege or feature into an empty answer.
func tolerate(rows []row, err error) ([]row, error) {
	if pbsDenied(err) || pbsAbsent(err) {
		return []row{}, nil
	}
	return rows, err
}

const maxPBSRows = 2000

const pbsNode = "/nodes/localhost"

func pct1(used, total *float64) any {
	if used == nil || total == nil || *total == 0 {
		return nil
	}
	return math.Round(*used / *total * 1000) / 10
}

func gibOf(v any) any {
	n := num(v)
	if n == nil {
		return nil
	}
	return math.Round(*n/(1<<30)*100) / 100
}

func mibOf(v any) any {
	n := num(v)
	if n == nil {
		return nil
	}
	return math.Round(*n/(1<<20)*100) / 100
}

func numAny(v any) any {
	if n := num(v); n != nil {
		return *n
	}
	return nil
}

func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// runState turns a job's last-run state into ok, warnings, failed,
// running or never.
func runState(r row) string {
	s := str(r["last-run-state"])
	if str(r["last-run-upid"]) != "" && numOr(r["last-run-endtime"], 0) == 0 && s == "" {
		return "running"
	}
	switch {
	case s == "":
		return "never"
	case s == "ok":
		return "ok"
	case strings.Contains(strings.ToLower(s), "warn"):
		return "warnings"
	}
	return "failed"
}

// taskState is ok, warnings, failed or running.
func taskState(r row) string {
	s := str(r["status"])
	if numOr(r["endtime"], 0) == 0 && s == "" {
		return "running"
	}
	switch {
	case s == "OK":
		return "ok"
	case strings.HasPrefix(s, "WARNINGS"):
		return "warnings"
	case s == "":
		return "running"
	}
	return "failed"
}

// target decodes a task's worker ID.
func target(v any) string {
	return strings.NewReplacer(`\x2d`, "-", `\x2f`, "/").Replace(str(v))
}

// --- datastores ---------------------------------------------------------

func pbsDatastores(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	stores, err := c.list(ctx, "/admin/datastore", nil)
	if err != nil {
		return nil, err
	}
	usage, err := tolerate(c.list(ctx, "/status/datastore-usage", nil))
	if err != nil {
		return nil, err
	}
	config, err := tolerate(c.list(ctx, "/config/datastore", nil))
	if err != nil {
		return nil, err
	}
	gc, err := tolerate(c.list(ctx, "/admin/gc", nil))
	if err != nil {
		return nil, err
	}
	find := func(list []row, key, name string) row {
		for _, x := range list {
			if str(x[key]) == name {
				return x
			}
		}
		return row{}
	}
	out := []map[string]any{}
	for _, s := range stores {
		name := str(s["store"])
		u, cf, g := find(usage, "store", name), find(config, "name", name), find(gc, "store", name)
		used, total := num(u["used"]), num(u["total"])
		maintenance := str(s["maintenance"])
		if maintenance == "" {
			maintenance = str(cf["maintenance-mode"])
		}
		state := "online"
		switch {
		case str(u["error"]) != "":
			state = "error"
		case maintenance != "":
			state = "maintenance"
		case str(u["mount-status"]) == "notmounted":
			state = "not mounted"
		}
		comment := str(s["comment"])
		if comment == "" {
			comment = str(cf["comment"])
		}
		gcSchedule := str(cf["gc-schedule"])
		if gcSchedule == "" {
			gcSchedule = str(g["schedule"])
		}
		gcState := str(g["last-run-state"])
		if gcState == "" && numOr(g["last-run-endtime"], 0) > 0 {
			gcState = "ok"
		}
		mode, _, _ := strings.Cut(strings.TrimPrefix(maintenance, "type="), ",")
		out = append(out, map[string]any{"store": name, "comment": comment, "state": state, "path": str(cf["path"]), "used": numAny(u["used"]),
			"available": numAny(u["avail"]), "total": numAny(u["total"]), "usedPercent": pct1(used, total), "fullBy": iso(u["estimated-full-date"]),
			"maintenance": mode, "gcSchedule": gcSchedule, "gcState": gcState, "gcLast": iso(g["last-run-endtime"]), "gcNext": iso(g["next-run"]),
			"pendingBytes": numAny(g["pending-bytes"]), "removedBytes": numAny(g["removed-bytes"]), "removable": str(cf["backing-device"]) != "", "error": str(u["error"])})
	}
	return out, nil
}

func pbsDatastore(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	status, err := c.object(ctx, p+"/status", map[string]any{"verbose": true})
	if err != nil {
		return nil, err
	}
	gc, err := c.object(ctx, p+"/gc", nil)
	if err != nil && !pbsDenied(err) {
		return nil, err
	}
	config, err := c.object(ctx, "/config/datastore/"+url.PathEscape(a.s("store")), nil)
	if err != nil && !pbsDenied(err) {
		return nil, err
	}
	counts, _ := status["counts"].(map[string]any)
	count := func(k, f string) float64 {
		o, _ := counts[k].(map[string]any)
		return numOr(o[f], 0)
	}
	gcs := gc
	if gcs == nil {
		o, _ := status["gc-status"].(map[string]any)
		gcs = row(o)
	}
	groups := []string{}
	snapshots := 0.0
	for _, k := range []string{"vm", "ct", "host", "other"} {
		groups = append(groups, fmt.Sprintf("%s %g", k, count(k, "groups")))
		snapshots += count(k, "snapshots")
	}
	var dedup any
	if idx, disk := num(gcs["index-data-bytes"]), num(gcs["disk-bytes"]); idx != nil && disk != nil && *disk > 0 && *idx > 0 {
		dedup = fmt.Sprintf("%.2f×", *idx / *disk)
	}
	var verifyNew any
	if config != nil {
		verifyNew = truthy(config["verify-new"])
	}
	notify := str(config["notification-mode"])
	if notify == "" {
		notify = str(config["notify"])
	}
	return map[string]any{"used": numAny(status["used"]), "total": numAny(status["total"]), "available": numAny(status["avail"]),
		"usedPercent": pct1(num(status["used"]), num(status["total"])), "groups": strings.Join(groups, ", "), "snapshots": snapshots,
		"path": orNil(str(config["path"])), "gcSchedule": orNil(str(config["gc-schedule"])), "pruneSchedule": orNil(str(config["prune-schedule"])),
		"verifyNew": verifyNew, "notify": orNil(notify), "tuning": orNil(str(config["tuning"])), "maintenance": orNil(str(config["maintenance-mode"])),
		"gcIndexFiles": numAny(gcs["index-file-count"]), "gcDiskChunks": numAny(gcs["disk-chunks"]), "gcDiskBytes": numAny(gcs["disk-bytes"]),
		"gcPending": numAny(gcs["pending-bytes"]), "gcRemoved": numAny(gcs["removed-bytes"]), "gcDedup": dedup, "gcTask": orNil(str(gcs["upid"]))}, nil
}

func timeframe(a pbsArgs, fallback string) string {
	switch tf := a.s("timeframe"); tf {
	case "hour", "day", "week", "month", "year":
		return tf
	}
	return fallback
}

// rrd reads round-robin statistics, the last 500 points.
func rrd(ctx context.Context, c *pbsClient, p, tf string) ([]row, error) {
	rows, err := c.list(ctx, p, map[string]any{"timeframe": tf, "cf": "AVERAGE"})
	if err != nil {
		return nil, err
	}
	kept := []row{}
	for _, r := range rows {
		if num(r["time"]) != nil {
			kept = append(kept, r)
		}
	}
	if len(kept) > 500 {
		kept = kept[len(kept)-500:]
	}
	return kept, nil
}

func chart(rows []row, fields map[string]func(any) any) []map[string]any {
	out := []map[string]any{}
	for _, r := range rows {
		point := map[string]any{"time": numOr(r["time"], 0) * 1000}
		for k, f := range fields {
			src, conv, _ := strings.Cut(k, ">")
			point[conv] = f(r[src])
		}
		out = append(out, point)
	}
	return out
}

func pbsUsageChart(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	rows, err := rrd(ctx, c, p+"/rrd", timeframe(a, "month"))
	if err != nil {
		return nil, err
	}
	return chart(rows, map[string]func(any) any{"used>used": gibOf, "total>total": gibOf}), nil
}

func pbsIOChart(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	rows, err := rrd(ctx, c, p+"/rrd", timeframe(a, "day"))
	if err != nil {
		return nil, err
	}
	return chart(rows, map[string]func(any) any{"read_bytes>read": mibOf, "write_bytes>write": mibOf}), nil
}

func pbsCapacityChart(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	usage, err := c.list(ctx, "/status/datastore-usage", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, u := range usage {
		out = append(out, map[string]any{"store": str(u["store"]), "used": gibOf(u["used"]), "available": gibOf(u["avail"])})
	}
	return out, nil
}

func pbsStartGC(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	upid, err := c.write(ctx, "POST", p+"/gc", nil)
	if err != nil {
		return nil, err
	}
	return started("Garbage collection on "+a.s("store"), upid), nil
}

func pbsVerifyDatastore(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	params := map[string]any{"ignore-verified": !a.has("ignoreVerified") || a.b("ignoreVerified")}
	if d := a.n("outdatedAfter"); d != nil && *d > 0 {
		params["outdated-after"] = int(*d)
	}
	upid, err := c.write(ctx, "POST", p+"/verify", withNS(params, a.s("ns")))
	if err != nil {
		return nil, err
	}
	return started("Verifying "+a.s("store"), upid), nil
}

var keepFields = []string{"keep-last", "keep-hourly", "keep-daily", "keep-weekly", "keep-monthly", "keep-yearly"}

// keep reads retention settings, by their camel-case or PBS names.
func keep(a pbsArgs) map[string]any {
	out := map[string]any{}
	for _, k := range keepFields {
		camel := "keep" + strings.ToUpper(k[5:6]) + k[6:]
		v := a.n(camel)
		if v == nil {
			v = a.n(k)
		}
		if v != nil && *v > 0 {
			out[k] = int(math.Floor(*v))
		}
	}
	return out
}

func pbsPruneDatastore(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	k := keep(a)
	if len(k) == 0 {
		return nil, errors.New("Keep at least one kind of snapshot, such as Keep last")
	}
	dry := a.dry("dryRun")
	k["dry-run"] = dry
	// A dry run changes nothing: it is a read.
	send := c.write
	if dry {
		send = c.call
	}
	upid, err := send(ctx, "POST", p+"/prune-datastore", withNS(k, a.s("ns")))
	if err != nil {
		return nil, err
	}
	if dry {
		return started("A prune dry run of "+a.s("store"), upid), nil
	}
	return started("Pruning "+a.s("store"), upid), nil
}

func pbsSetMaintenance(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	store, err := needName(a.s("store"), "Choose a datastore")
	if err != nil {
		return nil, err
	}
	mode := a.s("mode")
	p := "/config/datastore/" + url.PathEscape(store)
	if mode == "" || mode == "none" {
		if _, err := c.write(ctx, "PUT", p, map[string]any{"delete": []string{"maintenance-mode"}}); err != nil {
			return nil, err
		}
		return msg("%s is out of maintenance.", store), nil
	}
	if mode != "read-only" && mode != "offline" {
		return nil, errors.New("Choose read-only, offline or none")
	}
	note := strings.TrimSpace(strings.NewReplacer(`"`, " ", ",", " ", "\n", " ").Replace(a.raw("message")))
	value := "type=" + mode
	if note != "" {
		value += `,message="` + note + `"`
	}
	if _, err := c.write(ctx, "PUT", p, map[string]any{"maintenance-mode": value}); err != nil {
		return nil, err
	}
	return msg("%s is in %s maintenance.", store, mode), nil
}

func pbsConfigureDatastore(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	store, err := needName(a.s("store"), "Choose a datastore")
	if err != nil {
		return nil, err
	}
	set, clear := map[string]any{}, []string{}
	for _, f := range [][2]string{{"gcSchedule", "gc-schedule"}, {"comment", "comment"}} {
		if !a.has(f[0]) {
			continue
		}
		if v := a.s(f[0]); v != "" {
			set[f[1]] = v
		} else {
			clear = append(clear, f[1])
		}
	}
	if a.has("verifyNew") {
		set["verify-new"] = a.b("verifyNew")
	}
	if len(clear) > 0 {
		set["delete"] = clear
	}
	if _, err := c.write(ctx, "PUT", "/config/datastore/"+url.PathEscape(store), set); err != nil {
		return nil, err
	}
	return msg("%s saved.", store), nil
}

func pbsMountOp(op, label string) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
		p, err := ds(a.s("store"))
		if err != nil {
			return nil, err
		}
		upid, err := c.write(ctx, "POST", p+"/"+op, nil)
		if err != nil {
			return nil, err
		}
		return started(label+" "+a.s("store"), upid), nil
	}
}

// storesOf is the chosen datastore, or every one.
func storesOf(ctx context.Context, c *pbsClient, a pbsArgs) ([]string, error) {
	if s := a.s("store"); s != "" {
		return []string{s}, nil
	}
	rows, err := c.list(ctx, "/admin/datastore", nil)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, str(r["store"]))
	}
	return out, nil
}

func pbsNamespaces(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	stores, err := storesOf(ctx, c, a)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, store := range stores {
		p, err := ds(store)
		if err != nil {
			continue
		}
		rows, err := c.list(ctx, p+"/namespace", nil)
		if pbsDenied(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, n := range rows {
			name := str(n["ns"])
			label, depth := name, 0
			if name == "" {
				label = "(root)"
			} else {
				depth = len(strings.Split(name, "/"))
			}
			out = append(out, map[string]any{"key": store + ":" + name, "store": store, "ns": name, "name": label, "depth": depth, "comment": str(n["comment"])})
		}
	}
	return out, nil
}

var nsName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,30}$`)

func pbsCreateNamespace(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	name := a.s("name")
	if !nsName.MatchString(name) {
		return nil, errors.New("Use a name of letters, digits, . _ and -")
	}
	params := map[string]any{"name": name}
	if parent := a.s("parent"); parent != "" {
		params["parent"] = parent
	}
	if _, err := c.write(ctx, "POST", p+"/namespace", params); err != nil {
		return nil, err
	}
	full := name
	if parent := a.s("parent"); parent != "" {
		full = parent + "/" + name
	}
	return msg("Namespace %s created in %s.", full, a.s("store")), nil
}

func pbsDeleteNamespace(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	if a.s("ns") == "" {
		return nil, errors.New("The root namespace cannot be deleted")
	}
	if _, err := c.write(ctx, "DELETE", p+"/namespace", map[string]any{"ns": a.s("ns"), "delete-groups": a.b("deleteGroups")}); err != nil {
		return nil, err
	}
	with := ""
	if a.b("deleteGroups") {
		with = " with its backup groups"
	}
	return msg("Namespace %s deleted%s.", a.s("ns"), with), nil
}

// --- snapshots and groups ------------------------------------------------

type nsScope struct{ store, ns string }

// scope is the datastores and namespaces a list covers.
func scope(ctx context.Context, c *pbsClient, a pbsArgs) ([]nsScope, error) {
	stores, err := storesOf(ctx, c, a)
	if err != nil {
		return nil, err
	}
	out := []nsScope{}
	for _, store := range stores {
		if a.s("ns") != "" || a.s("store") != "" {
			out = append(out, nsScope{store, a.s("ns")})
			continue
		}
		p, err := ds(store)
		if err != nil {
			continue
		}
		rows, err := c.list(ctx, p+"/namespace", nil)
		if pbsDenied(err) {
			out = append(out, nsScope{store, ""})
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, n := range rows {
			out = append(out, nsScope{store, str(n["ns"])})
		}
	}
	return out, nil
}

func verification(v any) string {
	o, _ := v.(map[string]any)
	switch s := str(o["state"]); {
	case s == "ok":
		return "ok"
	case s != "":
		return "failed"
	}
	return "never"
}

func pbsGroups(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	scopes, err := scope(ctx, c, a)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, sc := range scopes {
		p, err := ds(sc.store)
		if err != nil {
			continue
		}
		rows, err := c.list(ctx, p+"/groups", withNS(map[string]any{}, sc.ns))
		if pbsDenied(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, g := range rows {
			group := str(g["backup-type"]) + "/" + str(g["backup-id"])
			out = append(out, map[string]any{"key": sc.store + ":" + sc.ns + ":" + group, "store": sc.store, "ns": sc.ns, "group": group,
				"type": str(g["backup-type"]), "id": str(g["backup-id"]), "comment": str(g["comment"]), "count": numAny(g["backup-count"]),
				"last": iso(g["last-backup"]), "owner": str(g["owner"]), "files": strs(g["files"])})
			if len(out) >= maxPBSRows {
				return out, nil
			}
		}
	}
	return out, nil
}

func pbsSnapshots(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	filter := map[string]any{}
	if g := a.s("group"); g != "" {
		f, err := parseGroup(g)
		if err != nil {
			return nil, err
		}
		filter = f
	}
	scopes, err := scope(ctx, c, a)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, sc := range scopes {
		p, err := ds(sc.store)
		if err != nil {
			continue
		}
		rows, err := c.list(ctx, p+"/snapshots", withNS(merge(filter, nil), sc.ns))
		if pbsDenied(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, s := range rows {
			name := snapshotName(s["backup-type"], s["backup-id"], s["backup-time"])
			v := verification(s["verification"])
			if want := a.s("verification"); want != "" && want != v {
				continue
			}
			encrypted := false
			list, _ := s["files"].([]any)
			for _, f := range list {
				if o, ok := f.(map[string]any); ok && str(o["crypt-mode"]) == "encrypt" {
					encrypted = true
				}
			}
			out = append(out, map[string]any{"key": sc.store + ":" + sc.ns + ":" + name, "store": sc.store, "ns": sc.ns, "snapshot": name,
				"group": str(s["backup-type"]) + "/" + str(s["backup-id"]), "time": iso(s["backup-time"]), "size": numAny(s["size"]), "verification": v,
				"protected": truthy(s["protected"]), "encrypted": encrypted, "owner": str(s["owner"]), "comment": str(s["comment"])})
		}
		if len(out) > 4*maxPBSRows {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return str(out[i]["time"]) > str(out[j]["time"]) })
	if len(out) > maxPBSRows {
		out = out[:maxPBSRows]
	}
	return out, nil
}

// at is a snapshot's parameters.
func at(a pbsArgs) (map[string]any, error) {
	p, err := parseSnapshot(a.s("snapshot"))
	if err != nil {
		return nil, err
	}
	return withNS(p, a.s("ns")), nil
}

func pbsSnapshot(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	params, err := at(a)
	if err != nil {
		return nil, err
	}
	list, err := c.list(ctx, p+"/snapshots", withNS(map[string]any{"backup-type": params["backup-type"], "backup-id": params["backup-id"]}, a.s("ns")))
	if err != nil {
		return nil, err
	}
	var s row
	for _, x := range list {
		if int64(numOr(x["backup-time"], -1)) == params["backup-time"].(int64) {
			s = x
		}
	}
	if s == nil {
		return nil, fmt.Errorf("%s is no longer in %s", a.s("snapshot"), a.s("store"))
	}
	notes, _ := c.get(ctx, p+"/notes", params)
	v, _ := s["verification"].(map[string]any)
	files := []string{}
	fl, _ := s["files"].([]any)
	for _, f := range fl {
		if o, ok := f.(map[string]any); ok {
			files = append(files, str(o["filename"]))
		}
	}
	ns := a.s("ns")
	if ns == "" {
		ns = "(root)"
	}
	return map[string]any{"snapshot": a.s("snapshot"), "store": a.s("store"), "ns": ns, "time": iso(s["backup-time"]), "size": numAny(s["size"]),
		"owner": orNil(str(s["owner"])), "verification": verification(s["verification"]), "verifyTask": orNil(str(v["upid"])),
		"protected": truthy(s["protected"]), "fingerprint": orNil(str(s["fingerprint"])), "files": files, "notes": orNil(str(notes))}, nil
}

var archive = regexp.MustCompile(`\.(pxar\.didx|mpxar\.didx)$`)

func pbsFiles(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	params, err := at(a)
	if err != nil {
		return nil, err
	}
	rows, err := c.list(ctx, p+"/files", params)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, f := range rows {
		crypt := str(f["crypt-mode"])
		if crypt == "" {
			crypt = "none"
		}
		out = append(out, map[string]any{"file": str(f["filename"]), "size": numAny(f["size"]), "crypt": crypt, "browsable": archive.MatchString(str(f["filename"]))})
	}
	return out, nil
}

var fileName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
var textFile = regexp.MustCompile(`\.(conf|json|log|txt)$`)

// file hands over bytes as a download.
func file(name, kind string, data []byte) map[string]any {
	return map[string]any{"file": map[string]any{"name": name, "type": kind, "base64": base64.StdEncoding.EncodeToString(data)}}
}

func textDownload(name, text string) map[string]any {
	return map[string]any{"file": map[string]any{"name": name, "type": "text/plain", "text": text}}
}

func pbsDownloadFile(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	name := a.s("file")
	if !fileName.MatchString(name) {
		return nil, errors.New("Choose a file")
	}
	if a.s("crypt") == "encrypt" {
		return nil, errors.New("This archive is encrypted; Proxmox Backup Server cannot decode it without the client's key")
	}
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	params, err := at(a)
	if err != nil {
		return nil, err
	}
	params["file-name"] = name
	data, err := c.bytes(ctx, p+"/download-decoded", params)
	if err != nil {
		return nil, err
	}
	plain := regexp.MustCompile(`\.(blob|didx|fidx)$`).ReplaceAllString(name, "")
	kind := "application/octet-stream"
	if textFile.MatchString(plain) {
		kind = "text/plain"
	}
	return file(plain, kind, data), nil
}

func pbsCatalog(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	params, err := at(a)
	if err != nil {
		return nil, err
	}
	path := a.s("path")
	filepath := "root"
	if path != "" && path != "/" {
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		filepath = base64.StdEncoding.EncodeToString([]byte(path))
	}
	params["filepath"] = filepath
	rows, err := c.list(ctx, p+"/catalog", params)
	if err != nil {
		return nil, err
	}
	kinds := map[string]string{"d": "directory", "f": "file", "l": "link", "h": "hardlink", "v": "archive", "b": "block", "c": "char"}
	out := []map[string]any{}
	for i, r := range rows {
		if i >= maxPBSRows {
			break
		}
		full := str(r["filepath"])
		if raw, err := base64.StdEncoding.DecodeString(full); err == nil {
			full = string(raw)
		}
		if !strings.HasPrefix(full, "/") {
			full = "/" + full
		}
		kind := kinds[str(r["type"])]
		if kind == "" {
			kind = str(r["type"])
		}
		out = append(out, map[string]any{"path": truncate(full, maxText), "name": str(r["text"]), "kind": kind, "size": numAny(r["size"]),
			"modified": iso(r["mtime"]), "filepath": str(r["filepath"])})
	}
	return out, nil
}

func pbsDownloadPath(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	params, err := at(a)
	if err != nil {
		return nil, err
	}
	filepath := a.s("filepath")
	if filepath == "" {
		filepath = base64.StdEncoding.EncodeToString([]byte(a.s("path")))
	}
	path := filepath
	if raw, err := base64.StdEncoding.DecodeString(filepath); err == nil {
		path = string(raw)
	}
	params["filepath"] = filepath
	data, err := c.bytes(ctx, p+"/pxar-file-download", params)
	if err != nil {
		return nil, err
	}
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	base := "snapshot"
	if len(parts) > 0 {
		base = parts[len(parts)-1]
	}
	if k := a.s("kind"); k == "directory" || k == "archive" {
		return file(base+".zip", "application/zip", data), nil
	}
	return file(base, "application/octet-stream", data), nil
}

func snapshotWrite(method, sub string, extra func(a pbsArgs) map[string]any, done func(a pbsArgs, res any) any) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
		p, err := ds(a.s("store"))
		if err != nil {
			return nil, err
		}
		params, err := at(a)
		if err != nil {
			return nil, err
		}
		if extra != nil {
			params = merge(params, extra(a))
		}
		res, err := c.write(ctx, method, p+sub, params)
		if err != nil {
			return nil, err
		}
		return done(a, res), nil
	}
}

func groupWrite(method, sub string, extra func(a pbsArgs) (map[string]any, error), done func(a pbsArgs) any) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
		p, err := ds(a.s("store"))
		if err != nil {
			return nil, err
		}
		g, err := parseGroup(a.s("group"))
		if err != nil {
			return nil, err
		}
		params := withNS(g, a.s("ns"))
		if extra != nil {
			more, err := extra(a)
			if err != nil {
				return nil, err
			}
			params = merge(params, more)
		}
		if _, err := c.write(ctx, method, p+sub, params); err != nil {
			return nil, err
		}
		return done(a), nil
	}
}

var authID = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+(![A-Za-z0-9._-]+)?$`)

func pbsForgetSnapshot(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	if a.b("protected") {
		return nil, fmt.Errorf("%s is protected; remove its protection first", a.s("snapshot"))
	}
	return snapshotWrite("DELETE", "/snapshots", nil, func(a pbsArgs, _ any) any {
		return msg("%s forgotten. Garbage collection frees its space.", a.s("snapshot"))
	})(ctx, c, a)
}

func pbsPruneGroup(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	p, err := ds(a.s("store"))
	if err != nil {
		return nil, err
	}
	g, err := parseGroup(a.s("group"))
	if err != nil {
		return nil, err
	}
	k := keep(a)
	if len(k) == 0 {
		return nil, errors.New("Keep at least one kind of snapshot, such as Keep last")
	}
	dry := a.dry("dryRun")
	params := merge(withNS(g, a.s("ns")), k)
	params["dry-run"] = dry
	var res any
	if dry {
		res, err = c.call(ctx, "POST", p+"/prune", params)
	} else {
		res, err = c.write(ctx, "POST", p+"/prune", params)
	}
	if err != nil {
		return nil, err
	}
	list := rowsOf(res)
	gone := 0
	lines := []string{}
	for _, r := range list {
		verb := "keep   "
		if !truthy(r["keep"]) {
			gone++
			verb = "removed"
			if dry {
				verb = "remove "
			}
		}
		line := verb + " " + snapshotName(r["backup-type"], r["backup-id"], r["backup-time"])
		if truthy(r["protected"]) {
			line += " (protected)"
		}
		lines = append(lines, line)
	}
	head := fmt.Sprintf("%d kept, %d removed.", len(list)-gone, gone)
	if dry {
		head = fmt.Sprintf("Dry run: %d kept, %d would be removed.", len(list)-gone, gone)
	}
	return map[string]any{"text": head + "\n\n" + strings.Join(lines, "\n")}, nil
}

// --- jobs -----------------------------------------------------------------

var jobKinds = []string{"verify", "prune", "sync"}

func jobKind(v string) (string, error) {
	for _, k := range jobKinds {
		if v == k {
			return k, nil
		}
	}
	return "", errors.New("Choose verify, prune or sync")
}

func jobRow(k string, j row) map[string]any {
	retention := ""
	if k == "prune" {
		parts := []string{}
		keys := []string{}
		for key := range j {
			if strings.HasPrefix(key, "keep-") {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts = append(parts, key[5:]+" "+str(j[key]))
		}
		retention = strings.Join(parts, ", ")
	}
	direction := str(j["sync-direction"])
	if direction == "" && k == "sync" {
		direction = "pull"
	}
	return map[string]any{"key": k + ":" + str(j["id"]), "kind": k, "id": str(j["id"]), "store": str(j["store"]), "ns": str(j["ns"]), "schedule": str(j["schedule"]),
		"remote": str(j["remote"]), "remoteStore": str(j["remote-store"]), "direction": direction, "state": runState(j), "lastRun": iso(j["last-run-endtime"]),
		"nextRun": iso(j["next-run"]), "lastTask": str(j["last-run-upid"]), "disabled": truthy(j["disable"]), "comment": str(j["comment"]), "retention": retention}
}

func pbsJobs(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	want := jobKinds
	if k := a.s("kind"); k != "" {
		kk, err := jobKind(k)
		if err != nil {
			return nil, err
		}
		want = []string{kk}
	}
	out := []map[string]any{}
	for _, k := range want {
		rows, err := c.list(ctx, "/admin/"+k, nil)
		if pbsDenied(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, j := range rows {
			out = append(out, jobRow(k, j))
		}
	}
	return out, nil
}

func jobsOf(kind string) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
		return pbsJobs(ctx, c, pbsArgs{"kind": kind})
	}
}

func pbsGCJobs(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/admin/gc", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, g := range rows {
		out = append(out, map[string]any{"key": "gc:" + str(g["store"]), "store": str(g["store"]), "schedule": str(g["schedule"]), "state": runState(g),
			"lastRun": iso(g["last-run-endtime"]), "nextRun": iso(g["next-run"]), "duration": numAny(g["duration"]), "removedBytes": numAny(g["removed-bytes"]),
			"pendingBytes": numAny(g["pending-bytes"]), "lastTask": str(g["last-run-upid"])})
	}
	return out, nil
}

func jobID(a pbsArgs, key string) (string, error) {
	return needName(a.s(key), "Use a job ID of letters, digits, . _ and -")
}

func pbsRunJob(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	k, err := jobKind(a.s("kind"))
	if err != nil {
		return nil, err
	}
	id, err := jobID(a, "id")
	if err != nil {
		return nil, err
	}
	upid, err := c.write(ctx, "POST", "/admin/"+k+"/"+url.PathEscape(id)+"/run", nil)
	if err != nil {
		return nil, err
	}
	return started("The "+k+" job "+id, upid), nil
}

func lines(v string) []string {
	out := []string{}
	for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == ',' }) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// jobParams builds a job's configuration; an empty optional value is
// removed on change.
func jobParams(k string, a pbsArgs, creating bool) map[string]any {
	set, clear := map[string]any{}, []string{}
	opt := func(field, key string) {
		if !a.has(field) {
			return
		}
		if v := a.s(field); v != "" {
			set[key] = v
		} else if !creating {
			clear = append(clear, key)
		}
	}
	opt("schedule", "schedule")
	opt("comment", "comment")
	opt("ns", "ns")
	if d := a.n("maxDepth"); d != nil {
		set["max-depth"] = int(*d)
	}
	switch k {
	case "verify":
		if a.has("ignoreVerified") {
			set["ignore-verified"] = a.b("ignoreVerified")
		}
		if d := a.n("outdatedAfter"); d != nil && *d > 0 {
			set["outdated-after"] = int(*d)
		}
	case "prune":
		for key, v := range keep(a) {
			set[key] = v
		}
	case "sync":
		opt("remote", "remote")
		opt("remoteStore", "remote-store")
		opt("remoteNs", "remote-ns")
		opt("owner", "owner")
		opt("rateIn", "rate-in")
		if a.has("removeVanished") {
			set["remove-vanished"] = a.b("removeVanished")
		}
		if d := a.n("transferLast"); d != nil && *d > 0 {
			set["transfer-last"] = int(*d)
		}
		if d := a.s("direction"); d == "push" || d == "pull" {
			set["sync-direction"] = d
		}
		if f := lines(a.raw("groupFilter")); len(f) > 0 {
			set["group-filter"] = f
		}
	}
	if a.has("disable") {
		set["disable"] = a.b("disable")
	}
	if len(clear) > 0 {
		set["delete"] = clear
	}
	return set
}

func pbsCreateJob(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	k, err := jobKind(a.s("kind"))
	if err != nil {
		return nil, err
	}
	id, err := jobID(a, "id")
	if err != nil {
		return nil, err
	}
	store, err := needName(a.s("store"), "Choose the datastore")
	if err != nil {
		return nil, err
	}
	set := jobParams(k, a, true)
	if k == "sync" && set["remote"] == nil && set["sync-direction"] != "push" && set["remote-store"] == nil {
		return nil, errors.New("Enter the remote datastore to sync from")
	}
	if k == "prune" && len(keep(a)) == 0 {
		return nil, errors.New("Keep at least one kind of snapshot")
	}
	set["id"], set["store"] = id, store
	if _, err := c.write(ctx, "POST", "/config/"+k, set); err != nil {
		return nil, err
	}
	return msg("The %s job %s created.", k, id), nil
}

func pbsUpdateJob(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	k, err := jobKind(a.s("kind"))
	if err != nil {
		return nil, err
	}
	id, err := jobID(a, "id")
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "PUT", "/config/"+k+"/"+url.PathEscape(id), jobParams(k, a, false)); err != nil {
		return nil, err
	}
	return msg("The %s job %s saved.", k, id), nil
}

func pbsToggleJob(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	k, err := jobKind(a.s("kind"))
	if err != nil {
		return nil, err
	}
	id, err := jobID(a, "id")
	if err != nil {
		return nil, err
	}
	off := !a.b("disabled")
	params := map[string]any{"delete": []string{"disable"}}
	if off {
		params = map[string]any{"disable": true}
	}
	if _, err := c.write(ctx, "PUT", "/config/"+k+"/"+url.PathEscape(id), params); err != nil {
		return nil, err
	}
	if off {
		return msg("The %s job %s is paused.", k, id), nil
	}
	return msg("The %s job %s is running on its schedule again.", k, id), nil
}

func pbsDeleteJob(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	k, err := jobKind(a.s("kind"))
	if err != nil {
		return nil, err
	}
	id, err := jobID(a, "id")
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "DELETE", "/config/"+k+"/"+url.PathEscape(id), nil); err != nil {
		return nil, err
	}
	return msg("The %s job %s removed. Its earlier runs stay in the task log.", k, id), nil
}

// --- tasks ----------------------------------------------------------------

var upidPattern = regexp.MustCompile(`^UPID:[A-Za-z0-9._-]+:[0-9A-F]{8}:[0-9A-F]{8,9}:[0-9A-F]{8,16}:[0-9A-F]{8}:[^:\s]+:[^:\s]*:[^:\s]+:$`)

func upid(a pbsArgs) (string, error) {
	u := a.s("upid")
	if !upidPattern.MatchString(u) {
		return "", errors.New("Choose a task")
	}
	return u, nil
}

var taskLabels = map[string]string{"backup": "Backup", "reader": "Restore or read", "garbage_collection": "Garbage collection", "verificationjob": "Verify job",
	"verify": "Verify", "verify_group": "Verify group", "verify_snapshot": "Verify snapshot", "prune": "Prune", "prunejob": "Prune job", "syncjob": "Sync job",
	"tape-backup": "Tape backup", "tape-backup-job": "Tape backup job", "tape-restore": "Tape restore", "aptupdate": "Package update", "acme": "Certificate order",
	"srvrestart": "Service restart", "forget_group": "Forget group", "delete-datastore": "Remove datastore", "mount-device": "Mount", "unmount-device": "Unmount"}

func taskLabel(t string) string {
	if l, ok := taskLabels[t]; ok {
		return l
	}
	return t
}

func pbsTasks(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	limit := 200.0
	if n := a.n("limit"); n != nil {
		limit = math.Min(math.Max(*n, 1), maxPBSRows)
	}
	params := map[string]any{"limit": int(limit), "typefilter": a.s("type"), "store": a.s("store"), "userfilter": a.s("user")}
	if a.b("running") {
		params["running"] = true
	}
	if a.b("errors") {
		params["errors"] = true
	}
	if s := a.s("since"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			params["since"] = t.Unix()
		} else if t, err := time.Parse("2006-01-02", s); err == nil {
			params["since"] = t.Unix()
		}
	}
	rows, err := c.list(ctx, pbsNode+"/tasks", params)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, t := range rows {
		var duration any
		if e, s := num(t["endtime"]), num(t["starttime"]); e != nil && s != nil && *e > 0 && *s > 0 {
			duration = *e - *s
		}
		out = append(out, map[string]any{"upid": str(t["upid"]), "type": taskLabel(str(t["worker_type"])), "workerType": str(t["worker_type"]),
			"target": target(t["worker_id"]), "user": str(t["user"]), "started": iso(t["starttime"]), "ended": iso(t["endtime"]), "duration": duration,
			"state": taskState(t), "status": str(t["status"])})
	}
	return out, nil
}

func pbsTask(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := upid(a)
	if err != nil {
		return nil, err
	}
	s, err := c.object(ctx, pbsNode+"/tasks/"+url.PathEscape(id)+"/status", nil)
	if err != nil {
		return nil, err
	}
	state := "running"
	if str(s["status"]) != "running" {
		state = taskState(row{"endtime": 1, "status": s["exitstatus"]})
	}
	return map[string]any{"type": taskLabel(str(s["type"])), "target": orNil(str(s["id"])), "user": orNil(str(s["user"])), "started": iso(s["starttime"]),
		"state": state, "exit": orNil(str(s["exitstatus"])), "upid": id}, nil
}

func pbsTaskLog(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := upid(a)
	if err != nil {
		return nil, err
	}
	rows, err := c.list(ctx, pbsNode+"/tasks/"+url.PathEscape(id)+"/log", map[string]any{"start": 0, "limit": maxPBSRows})
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range rows {
		out = append(out, map[string]any{"n": numAny(r["n"]), "line": str(r["t"])})
	}
	return out, nil
}

func pbsTaskLogFile(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := upid(a)
	if err != nil {
		return nil, err
	}
	rows, err := c.list(ctx, pbsNode+"/tasks/"+url.PathEscape(id)+"/log", map[string]any{"start": 0, "limit": 100000})
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(str(r["t"]))
		b.WriteByte('\n')
		if b.Len() > maxPBSFile {
			break
		}
	}
	parts := strings.Split(id, ":")
	name := "task"
	if len(parts) > 7 {
		name = regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(parts[6]+"-"+parts[7], "_")
	}
	return textDownload(name+".log", b.String()), nil
}

func pbsStopTask(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := upid(a)
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "DELETE", pbsNode+"/tasks/"+url.PathEscape(id), nil); err != nil {
		return nil, err
	}
	return msg("Proxmox Backup Server was asked to stop the task."), nil
}

// --- remotes and traffic control ------------------------------------------

func pbsRemotes(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/config/remote", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range rows {
		out = append(out, map[string]any{"name": str(r["name"]), "host": str(r["host"]), "port": numAny(r["port"]), "authId": str(r["auth-id"]),
			"fingerprint": str(r["fingerprint"]), "comment": str(r["comment"])})
	}
	return out, nil
}

func remoteName(a pbsArgs) (string, error) {
	return needName(a.s("name"), "Use a name of letters, digits, . _ and -")
}

func remoteParams(a pbsArgs, creating bool) map[string]any {
	set, clear := map[string]any{}, []string{}
	for _, f := range [][2]string{{"host", "host"}, {"authId", "auth-id"}, {"fingerprint", "fingerprint"}, {"comment", "comment"}} {
		if !a.has(f[0]) {
			continue
		}
		v := a.s(f[0])
		switch {
		case v != "" && f[1] == "fingerprint":
			hexOnly := regexp.MustCompile(`[^0-9A-F]`).ReplaceAllString(strings.ToUpper(v), "")
			pairs := []string{}
			for i := 0; i+2 <= len(hexOnly); i += 2 {
				pairs = append(pairs, hexOnly[i:i+2])
			}
			set[f[1]] = strings.Join(pairs, ":")
		case v != "":
			set[f[1]] = v
		case !creating && f[1] != "host" && f[1] != "auth-id":
			clear = append(clear, f[1])
		}
	}
	if p := a.n("port"); p != nil && *p > 0 {
		set["port"] = int(*p)
	}
	if pw := a.raw("password"); pw != "" {
		set["password"] = pw
	}
	if len(clear) > 0 {
		set["delete"] = clear
	}
	return set
}

func pbsCreateRemote(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	name, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	set := remoteParams(a, true)
	if set["host"] == nil || set["auth-id"] == nil || set["password"] == nil {
		return nil, errors.New("Enter the host, the auth ID and its password or secret")
	}
	set["name"] = name
	if _, err := c.write(ctx, "POST", "/config/remote", set); err != nil {
		return nil, err
	}
	return msg("Remote %s added.", name), nil
}

func pbsUpdateRemote(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	name, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "PUT", "/config/remote/"+url.PathEscape(name), remoteParams(a, false)); err != nil {
		return nil, err
	}
	return msg("Remote %s saved.", name), nil
}

func pbsDeleteNamed(base, what string) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
		name, err := remoteName(a)
		if err != nil {
			return nil, err
		}
		if _, err := c.write(ctx, "DELETE", base+"/"+url.PathEscape(name), nil); err != nil {
			return nil, err
		}
		return msg("%s %s removed.", what, name), nil
	}
}

func pbsScanRemote(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	name, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	store := a.s("remoteStore")
	if store == "" {
		stores, err := c.list(ctx, "/config/remote/"+url.PathEscape(name)+"/scan", nil)
		if err != nil {
			return nil, err
		}
		if len(stores) == 0 {
			return map[string]any{"text": name + " offers no datastores to this auth ID."}, nil
		}
		text := name + " offers:\n"
		for _, s := range stores {
			text += "  " + str(s["store"])
			if cm := str(s["comment"]); cm != "" {
				text += ": " + cm
			}
			text += "\n"
		}
		return map[string]any{"text": text}, nil
	}
	base := "/config/remote/" + url.PathEscape(name) + "/scan/" + url.PathEscape(store)
	spaces, err := c.list(ctx, base+"/namespaces", nil)
	if err != nil {
		return nil, err
	}
	groups, err := c.list(ctx, base+"/groups", nil)
	if err != nil {
		return nil, err
	}
	out := []string{store + " on " + name, "", "Namespaces:"}
	for _, n := range spaces {
		ns := str(n["ns"])
		if ns == "" {
			ns = "(root)"
		}
		out = append(out, "  "+ns)
	}
	out = append(out, "", "Groups in the root namespace:")
	for _, g := range groups {
		out = append(out, "  "+str(g["backup-type"])+"/"+str(g["backup-id"])+": "+str(g["backup-count"])+" snapshots")
	}
	return map[string]any{"text": strings.Join(out, "\n")}, nil
}

func pbsTrafficRules(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rules, err := c.list(ctx, "/config/traffic-control", nil)
	if err != nil {
		return nil, err
	}
	current, _ := c.list(ctx, "/admin/traffic-control", nil)
	out := []map[string]any{}
	for _, r := range rules {
		cur := row{}
		for _, x := range current {
			if str(x["name"]) == str(r["name"]) {
				cur = x
			}
		}
		out = append(out, map[string]any{"name": str(r["name"]), "rateIn": str(r["rate-in"]), "rateOut": str(r["rate-out"]), "burstIn": str(r["burst-in"]),
			"burstOut": str(r["burst-out"]), "networks": strs(r["network"]), "timeframes": strs(r["timeframe"]), "currentIn": numAny(cur["cur-rate-in"]),
			"currentOut": numAny(cur["cur-rate-out"]), "comment": str(r["comment"])})
	}
	return out, nil
}

func ruleParams(a pbsArgs, creating bool) map[string]any {
	set, clear := map[string]any{}, []string{}
	for _, f := range [][2]string{{"rateIn", "rate-in"}, {"rateOut", "rate-out"}, {"burstIn", "burst-in"}, {"burstOut", "burst-out"}, {"comment", "comment"}} {
		if !a.has(f[0]) {
			continue
		}
		if v := a.s(f[0]); v != "" {
			set[f[1]] = v
		} else if !creating {
			clear = append(clear, f[1])
		}
	}
	if a.has("networks") {
		set["network"] = lines(a.raw("networks"))
	}
	if a.has("timeframes") {
		if t := lines(a.raw("timeframes")); len(t) > 0 {
			set["timeframe"] = t
		} else if !creating {
			clear = append(clear, "timeframe")
		}
	}
	if len(clear) > 0 {
		set["delete"] = clear
	}
	return set
}

func pbsCreateRule(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	name, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	set := ruleParams(a, true)
	if n, _ := set["network"].([]string); len(n) == 0 {
		return nil, errors.New("Enter at least one network, such as 0.0.0.0/0")
	}
	set["name"] = name
	if _, err := c.write(ctx, "POST", "/config/traffic-control", set); err != nil {
		return nil, err
	}
	return msg("Traffic rule %s added.", name), nil
}

func pbsUpdateRule(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	name, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "PUT", "/config/traffic-control/"+url.PathEscape(name), ruleParams(a, false)); err != nil {
		return nil, err
	}
	return msg("Traffic rule %s saved.", name), nil
}

// --- tape -----------------------------------------------------------------

func tapeList(p string, mapRow func(row) map[string]any) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
		rows, err := c.list(ctx, p, nil)
		if pbsAbsent(err) {
			rows, err = []row{}, nil
		}
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, r := range rows {
			out = append(out, mapRow(r))
		}
		return out, nil
	}
}

func joinNonEmpty(parts ...string) string {
	out := []string{}
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

func tapeTask(method, sub, label string) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
		key := "name"
		if strings.HasPrefix(sub, "/tape/backup") {
			key = "id"
		}
		name, err := needName(a.s(key), "Choose a drive or job")
		if err != nil {
			return nil, err
		}
		p := strings.ReplaceAll(sub, "{}", url.PathEscape(name))
		upid, err := c.write(ctx, method, p, nil)
		if err != nil {
			return nil, err
		}
		return started(label+" "+name, upid), nil
	}
}

// --- access ---------------------------------------------------------------

var pbsUser = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+$`)

func needUser(v string) (string, error) {
	v = strings.TrimSpace(v)
	if !pbsUser.MatchString(v) {
		return "", errors.New("Enter the user as name@realm, such as backup@pbs")
	}
	return v, nil
}

func enabled(v any) bool { return v == nil || truthy(v) }

func pbsUsers(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/access/users", map[string]any{"include_tokens": true})
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, u := range rows {
		_, realm, _ := strings.Cut(str(u["userid"]), "@")
		tokens, _ := u["tokens"].([]any)
		var expires any
		if numOr(u["expire"], 0) > 0 {
			expires = iso(u["expire"])
		}
		out = append(out, map[string]any{"userid": str(u["userid"]), "name": joinNonEmpty(str(u["firstname"]), str(u["lastname"])), "email": str(u["email"]),
			"enabled": enabled(u["enable"]), "expires": expires, "tokens": len(tokens), "realm": realm, "comment": str(u["comment"])})
	}
	return out, nil
}

func userParams(a pbsArgs) (map[string]any, error) {
	set := map[string]any{}
	for _, f := range []string{"email", "firstname", "lastname", "comment"} {
		if v := a.s(f); v != "" {
			set[f] = v
		}
	}
	if e := a.s("expire"); e != "" {
		t, err := time.Parse("2006-01-02", e)
		if err != nil {
			if t, err = time.Parse(time.RFC3339, e); err != nil {
				return nil, errors.New("Enter the expiry as a date, such as 2027-01-31")
			}
		}
		set["expire"] = t.Unix()
	}
	return set, nil
}

func pbsCreateUser(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := needUser(a.s("userid"))
	if err != nil {
		return nil, err
	}
	password := a.raw("password")
	if strings.HasSuffix(id, "@pbs") && len(password) < 8 {
		return nil, errors.New("A user of the pbs realm needs a password of at least 8 characters")
	}
	set, err := userParams(a)
	if err != nil {
		return nil, err
	}
	set["userid"], set["password"] = id, password
	if _, err := c.write(ctx, "POST", "/access/users", set); err != nil {
		return nil, err
	}
	return msg("%s added. Give it permissions on the Access tab.", id), nil
}

func pbsUpdateUser(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := needUser(a.s("userid"))
	if err != nil {
		return nil, err
	}
	set, err := userParams(a)
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "PUT", "/access/users/"+url.PathEscape(id), set); err != nil {
		return nil, err
	}
	return msg("%s saved.", id), nil
}

func pbsToggleUser(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := needUser(a.s("userid"))
	if err != nil {
		return nil, err
	}
	enable := !a.b("enabled")
	if !enable && id == strings.Split(c.tokenID, "!")[0] {
		return nil, errors.New("This is the user WeManageIt's own token belongs to; disabling it would cut WeManageIt off")
	}
	if _, err := c.write(ctx, "PUT", "/access/users/"+url.PathEscape(id), map[string]any{"enable": enable}); err != nil {
		return nil, err
	}
	if enable {
		return msg("%s enabled.", id), nil
	}
	return msg("%s disabled.", id), nil
}

func pbsSetPassword(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := needUser(a.s("userid"))
	if err != nil {
		return nil, err
	}
	if len(a.raw("password")) < 8 {
		return nil, errors.New("Use at least 8 characters")
	}
	if _, err := c.write(ctx, "PUT", "/access/password", map[string]any{"userid": id, "password": a.raw("password")}); err != nil {
		return nil, err
	}
	return msg("%s's password changed.", id), nil
}

func pbsDeleteUser(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := needUser(a.s("userid"))
	if err != nil {
		return nil, err
	}
	if id == "root@pam" {
		return nil, errors.New("root@pam cannot be removed")
	}
	if id == strings.Split(c.tokenID, "!")[0] {
		return nil, errors.New("This is the user WeManageIt's own token belongs to; removing it would cut WeManageIt off")
	}
	if _, err := c.write(ctx, "DELETE", "/access/users/"+url.PathEscape(id), nil); err != nil {
		return nil, err
	}
	return msg("%s removed, with its tokens.", id), nil
}

func tokenRow(userid string, t row) map[string]any {
	tokenid := str(t["tokenid"])
	full := tokenid
	if !strings.Contains(tokenid, "!") {
		full = userid + "!" + tokenid
	}
	name := tokenid
	if i := strings.LastIndex(tokenid, "!"); i >= 0 {
		name = tokenid[i+1:]
	}
	var expires any
	if numOr(t["expire"], 0) > 0 {
		expires = iso(t["expire"])
	}
	return map[string]any{"tokenid": full, "userid": userid, "name": name, "enabled": enabled(t["enable"]), "expires": expires, "comment": str(t["comment"])}
}

func pbsTokens(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	out := []map[string]any{}
	if u := a.s("userid"); u != "" {
		id, err := needUser(u)
		if err != nil {
			return nil, err
		}
		rows, err := c.list(ctx, "/access/users/"+url.PathEscape(id)+"/token", nil)
		if err != nil {
			return nil, err
		}
		for _, t := range rows {
			out = append(out, tokenRow(id, t))
		}
		return out, nil
	}
	users, err := c.list(ctx, "/access/users", map[string]any{"include_tokens": true})
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		for _, t := range rowsOf(u["tokens"]) {
			out = append(out, tokenRow(str(u["userid"]), t))
		}
	}
	return out, nil
}

// pbsCreateToken makes a token; its secret is shown once and never kept.
func pbsCreateToken(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, err := needUser(a.s("userid"))
	if err != nil {
		return nil, err
	}
	name := a.s("name")
	if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`).MatchString(name) {
		return nil, errors.New("Use a token name of letters, digits, . _ and -")
	}
	params := map[string]any{"comment": a.s("comment")}
	if e := a.s("expire"); e != "" {
		if t, err := time.Parse("2006-01-02", e); err == nil {
			params["expire"] = t.Unix()
		}
	}
	res, err := c.write(ctx, "POST", "/access/users/"+url.PathEscape(id)+"/token/"+url.PathEscape(name), params)
	if err != nil {
		return nil, err
	}
	o, _ := res.(map[string]any)
	return map[string]any{"secret": map[string]any{"label": "Token secret", "value": str(o["value"])}, "tokenId": str(o["tokenid"]),
		"message": "Token " + str(o["tokenid"]) + " created. Proxmox Backup Server shows its secret only now; copy it. The token has no permissions of its own until you give it some."}, nil
}

func pbsToggleToken(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, name, _ := strings.Cut(a.s("tokenid"), "!")
	if _, err := needUser(id); err != nil || name == "" {
		return nil, errors.New("Choose a token")
	}
	if a.s("tokenid") == c.tokenID {
		return nil, errors.New("This is WeManageIt's own token")
	}
	enable := !a.b("enabled")
	if _, err := c.write(ctx, "PUT", "/access/users/"+url.PathEscape(id)+"/token/"+url.PathEscape(name), map[string]any{"enable": enable}); err != nil {
		return nil, err
	}
	if enable {
		return msg("%s enabled.", a.s("tokenid")), nil
	}
	return msg("%s disabled.", a.s("tokenid")), nil
}

func pbsDeleteToken(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	id, name, _ := strings.Cut(a.s("tokenid"), "!")
	if _, err := needUser(id); err != nil || name == "" {
		return nil, errors.New("Choose a token")
	}
	if a.s("tokenid") == c.tokenID {
		return nil, errors.New("This is the token WeManageIt uses; removing it would cut WeManageIt off")
	}
	if _, err := c.write(ctx, "DELETE", "/access/users/"+url.PathEscape(id)+"/token/"+url.PathEscape(name), nil); err != nil {
		return nil, err
	}
	return msg("%s removed.", a.s("tokenid")), nil
}

func pbsACL(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/access/acl", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, e := range rows {
		out = append(out, map[string]any{"key": str(e["path"]) + "|" + str(e["ugid"]) + "|" + str(e["roleid"]), "path": str(e["path"]), "who": str(e["ugid"]),
			"kind": str(e["ugid_type"]), "role": str(e["roleid"]), "propagate": truthy(e["propagate"])})
	}
	return out, nil
}

var aclPath = regexp.MustCompile(`^/[A-Za-z0-9/._-]*$`)
var roleName = regexp.MustCompile(`^[A-Za-z]+$`)

func aclTarget(a pbsArgs, c *pbsClient) (map[string]any, error) {
	path, who, role := a.s("path"), a.s("who"), a.s("role")
	if !aclPath.MatchString(path) {
		return nil, errors.New("Enter a path such as /, /datastore/store1 or /remote")
	}
	if !roleName.MatchString(role) {
		return nil, errors.New("Enter a role, such as DatastoreBackup")
	}
	if a.s("kind") == "group" {
		return map[string]any{"path": path, "role": role, "group": who}, nil
	}
	if !authID.MatchString(who) {
		return nil, errors.New("Enter the user or token as user@realm or user@realm!token")
	}
	return map[string]any{"path": path, "role": role, "auth-id": who}, nil
}

func pbsAddACL(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	t, err := aclTarget(a, c)
	if err != nil {
		return nil, err
	}
	t["propagate"] = !a.has("propagate") || a.b("propagate")
	if _, err := c.write(ctx, "PUT", "/access/acl", t); err != nil {
		return nil, err
	}
	return msg("%s given on %s.", t["role"], t["path"]), nil
}

func pbsRemoveACL(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	t, err := aclTarget(a, c)
	if err != nil {
		return nil, err
	}
	if t["auth-id"] == c.tokenID || t["auth-id"] == strings.Split(c.tokenID, "!")[0] {
		return nil, errors.New("This would take a role from WeManageIt's own token; change it in Proxmox Backup Server if you mean to")
	}
	t["delete"] = true
	if _, err := c.write(ctx, "PUT", "/access/acl", t); err != nil {
		return nil, err
	}
	return msg("%s removed from %s.", t["role"], t["path"]), nil
}

func pbsRoles(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/access/roles", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range rows {
		privs := strs(r["privs"])
		if len(privs) == 0 && str(r["privs"]) != "" {
			privs = lines(str(r["privs"]))
		}
		out = append(out, map[string]any{"role": str(r["roleid"]), "privileges": privs, "comment": str(r["comment"])})
	}
	return out, nil
}

func pbsRealms(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/access/domains", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range rows {
		out = append(out, map[string]any{"realm": str(r["realm"]), "type": str(r["type"]), "default": truthy(r["default"]), "comment": str(r["comment"])})
	}
	return out, nil
}

func pbsTFA(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, "/access/tfa", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, u := range rows {
		for _, e := range rowsOf(u["entries"]) {
			out = append(out, map[string]any{"key": str(u["userid"]) + ":" + str(e["id"]), "userid": str(u["userid"]), "type": str(e["type"]),
				"description": str(e["description"]), "created": iso(e["created"]), "enabled": enabled(e["enable"])})
		}
	}
	return out, nil
}

func pbsPermissions(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	who := a.s("authId")
	if who != "" && !authID.MatchString(who) {
		return nil, errors.New("Enter the user or token as user@realm or user@realm!token")
	}
	res, err := c.object(ctx, "/access/permissions", map[string]any{"auth-id": who, "path": a.s("path")})
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(res))
	for p := range res {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := []string{}
	for _, p := range paths {
		privs, _ := res[p].(map[string]any)
		names := []string{}
		for k, v := range privs {
			if truthy(v) || numOr(v, 0) != 0 {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		list := strings.Join(names, ", ")
		if list == "" {
			list = "nothing"
		}
		out = append(out, truncate(p, 200)+"\n  "+list)
	}
	if who == "" {
		who = "WeManageIt's token"
	}
	return map[string]any{"text": who + " may:\n\n" + strings.Join(out, "\n")}, nil
}

// --- notifications --------------------------------------------------------

const notifyBase = "/config/notifications"

var notifyEndpoints = []string{"sendmail", "smtp", "gotify", "webhook"}

func older(err error) error {
	if pbsAbsent(err) {
		return errors.New("This Proxmox Backup Server has no notification system; it came in Proxmox Backup Server 3.2")
	}
	return err
}

func endpointType(v string) (string, error) {
	for _, e := range notifyEndpoints {
		if v == e {
			return v, nil
		}
	}
	return "", errors.New("Choose a target")
}

func pbsTargets(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, notifyBase+"/targets", nil)
	if err != nil {
		return nil, older(err)
	}
	out := []map[string]any{}
	for _, t := range rows {
		out = append(out, map[string]any{"name": str(t["name"]), "type": str(t["type"]), "enabled": !truthy(t["disable"]), "origin": str(t["origin"]), "comment": str(t["comment"])})
	}
	return out, nil
}

func pbsTestTarget(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	if _, err := c.write(ctx, "POST", notifyBase+"/targets/"+url.PathEscape(n)+"/test", nil); err != nil {
		return nil, err
	}
	return msg("Proxmox Backup Server sent a test notification to %s.", n), nil
}

func pbsToggleTarget(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	typ, err := endpointType(a.s("type"))
	if err != nil {
		return nil, err
	}
	off := a.b("enabled")
	params := map[string]any{"delete": []string{"disable"}}
	if off {
		params = map[string]any{"disable": true}
	}
	if _, err := c.write(ctx, "PUT", notifyBase+"/endpoints/"+typ+"/"+url.PathEscape(n), params); err != nil {
		return nil, err
	}
	if off {
		return msg("%s disabled.", n), nil
	}
	return msg("%s enabled.", n), nil
}

func pbsDeleteTarget(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	typ, err := endpointType(a.s("type"))
	if err != nil {
		return nil, err
	}
	if a.s("origin") == "builtin" {
		return nil, errors.New("Proxmox Backup Server's built-in targets cannot be removed; disable them instead")
	}
	if _, err := c.write(ctx, "DELETE", notifyBase+"/endpoints/"+typ+"/"+url.PathEscape(n), nil); err != nil {
		return nil, err
	}
	return msg("%s removed.", n), nil
}

var httpURL = regexp.MustCompile(`^https?://`)

func pbsCreateTarget(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"name": n, "comment": a.s("comment"), "author": a.s("author")}
	typ := a.s("type")
	switch typ {
	case "sendmail":
		params["mailto"], params["mailto-user"], params["from-address"] = lines(a.raw("mailto")), lines(a.raw("mailtoUser")), a.s("from")
		if len(lines(a.raw("mailto"))) == 0 && len(lines(a.raw("mailtoUser"))) == 0 {
			return nil, errors.New("Enter at least one recipient address or user")
		}
	case "smtp":
		if a.s("server") == "" || a.s("from") == "" {
			return nil, errors.New("Enter the SMTP server and the from address")
		}
		mode := a.s("mode")
		if mode == "" {
			mode = "starttls"
		}
		params["server"], params["mode"], params["username"], params["password"] = a.s("server"), mode, a.s("username"), a.raw("password")
		params["mailto"], params["mailto-user"], params["from-address"] = lines(a.raw("mailto")), lines(a.raw("mailtoUser")), a.s("from")
		if p := a.n("port"); p != nil && *p > 0 {
			params["port"] = int(*p)
		}
	case "gotify":
		if a.s("server") == "" || a.raw("token") == "" {
			return nil, errors.New("Enter Gotify's address and an application token")
		}
		params["server"], params["token"] = a.s("server"), a.raw("token")
	case "webhook":
		if !httpURL.MatchString(a.s("url")) {
			return nil, errors.New("Enter the webhook's address")
		}
		method := a.s("method")
		if method == "" {
			method = "post"
		}
		params["url"], params["method"] = a.s("url"), method
		if b := a.raw("body"); b != "" {
			params["body"] = base64.StdEncoding.EncodeToString([]byte(b))
		}
		headers := []string{}
		for _, h := range lines(strings.ReplaceAll(a.raw("headers"), ",", "\n")) {
			k, v, _ := strings.Cut(h, ":")
			headers = append(headers, "name="+strings.TrimSpace(k)+",value="+base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(v))))
		}
		params["header"] = headers
	default:
		return nil, errors.New("Choose sendmail, SMTP, Gotify or webhook")
	}
	if _, err := c.write(ctx, "POST", notifyBase+"/endpoints/"+typ, params); err != nil {
		return nil, older(err)
	}
	return msg("%s added. Route events to it with a matcher, then test it.", n), nil
}

func pbsMatchers(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, notifyBase+"/matchers", nil)
	if err != nil {
		return nil, older(err)
	}
	out := []map[string]any{}
	for _, m := range rows {
		mode := str(m["mode"])
		if mode == "" {
			mode = "all"
		}
		out = append(out, map[string]any{"name": str(m["name"]), "targets": strs(m["target"]), "severities": strs(m["match-severity"]), "fields": strs(m["match-field"]),
			"calendar": strs(m["match-calendar"]), "mode": mode, "invert": truthy(m["invert-match"]), "enabled": !truthy(m["disable"]), "origin": str(m["origin"]),
			"comment": str(m["comment"])})
	}
	return out, nil
}

func pbsCreateMatcher(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	targets := lines(a.raw("targets"))
	if len(targets) == 0 {
		return nil, errors.New("Enter at least one target")
	}
	mode := a.s("mode")
	if mode == "" {
		mode = "all"
	}
	params := map[string]any{"name": n, "target": targets, "match-severity": lines(a.raw("severities")), "match-field": lines(a.raw("fields")),
		"match-calendar": lines(a.raw("calendar")), "mode": mode, "comment": a.s("comment")}
	if a.b("invert") {
		params["invert-match"] = true
	}
	if _, err := c.write(ctx, "POST", notifyBase+"/matchers", params); err != nil {
		return nil, older(err)
	}
	return msg("Matcher %s added.", n), nil
}

func pbsToggleMatcher(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	off := a.b("enabled")
	params := map[string]any{"delete": []string{"disable"}}
	if off {
		params = map[string]any{"disable": true}
	}
	if _, err := c.write(ctx, "PUT", notifyBase+"/matchers/"+url.PathEscape(n), params); err != nil {
		return nil, err
	}
	if off {
		return msg("Matcher %s disabled.", n), nil
	}
	return msg("Matcher %s enabled.", n), nil
}

func pbsDeleteMatcher(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	n, err := remoteName(a)
	if err != nil {
		return nil, err
	}
	if a.s("origin") == "builtin" {
		return nil, errors.New("Proxmox Backup Server's built-in matchers cannot be removed; disable them instead")
	}
	if _, err := c.write(ctx, "DELETE", notifyBase+"/matchers/"+url.PathEscape(n), nil); err != nil {
		return nil, err
	}
	return msg("Matcher %s removed.", n), nil
}

// --- certificates and subscription ---------------------------------------

func pbsCertificates(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, pbsNode+"/certificates/info", nil)
	if err != nil {
		return nil, err
	}
	now := float64(time.Now().Unix())
	out := []map[string]any{}
	for _, cert := range rows {
		state := "unknown"
		if after := num(cert["notafter"]); after != nil {
			left := (*after - now) / 86400
			switch {
			case left < 0:
				state = "expired"
			case left < 21:
				state = "expiring"
			default:
				state = "valid"
			}
		}
		out = append(out, map[string]any{"file": str(cert["filename"]), "subject": str(cert["subject"]), "issuer": str(cert["issuer"]), "names": strs(cert["san"]),
			"validFrom": iso(cert["notbefore"]), "expires": iso(cert["notafter"]), "state": state,
			"key": joinNonEmpty(str(cert["public-key-type"]), str(cert["public-key-bits"])), "fingerprint": str(cert["fingerprint"])})
	}
	return out, nil
}

func pbsACME(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	accounts, err := c.list(ctx, "/config/acme/account", nil)
	if pbsAbsent(err) {
		accounts, err = []row{}, nil
	}
	if err != nil {
		return nil, err
	}
	plugins, err := c.list(ctx, "/config/acme/plugins", nil)
	if pbsAbsent(err) {
		plugins, err = []row{}, nil
	}
	if err != nil {
		return nil, err
	}
	node, _ := c.object(ctx, pbsNode+"/config", nil)
	out := []map[string]any{}
	for _, a := range accounts {
		out = append(out, map[string]any{"kind": "Account", "name": str(a["name"]), "detail": ""})
	}
	for _, p := range plugins {
		detail := str(p["api"])
		if detail == "" {
			detail = str(p["type"])
		}
		out = append(out, map[string]any{"kind": "Challenge plugin", "name": str(p["plugin"]), "detail": detail})
	}
	keys := []string{}
	for k := range node {
		if regexp.MustCompile(`^acmedomain\d+$`).MatchString(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		first, _, _ := strings.Cut(str(node[k]), ",")
		out = append(out, map[string]any{"kind": "Domain", "name": strings.TrimPrefix(first, "domain="), "detail": str(node["acme"])})
	}
	return out, nil
}

func pbsOrderCertificate(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	renew := a.s("mode") == "renew"
	method, params, label := "POST", map[string]any{}, "Ordering a certificate"
	if renew {
		method, params["force"], label = "PUT", true, "Renewing the certificate"
	}
	upid, err := c.write(ctx, method, pbsNode+"/certificates/acme/certificate", params)
	if err != nil {
		return nil, err
	}
	return started(label, upid), nil
}

func pbsSubscription(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	s, err := c.object(ctx, pbsNode+"/subscription", nil)
	if err != nil {
		return nil, err
	}
	status := str(s["status"])
	if status == "" {
		status = "notfound"
	}
	return map[string]any{"status": status, "product": orNil(str(s["productname"])), "serverId": orNil(str(s["serverid"])), "key": orNil(maskKey(str(s["key"]))),
		"nextDue": orNil(str(s["nextduedate"])), "registered": orNil(str(s["regdate"])), "checked": iso(s["checktime"]), "message": orNil(str(s["message"]))}, nil
}

// maskKey shows a subscription key's start only.
func maskKey(k string) string {
	if len(k) <= 6 {
		return k
	}
	return k[:6] + strings.Repeat("•", 6)
}

func pbsCheckSubscription(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	if _, err := c.write(ctx, "POST", pbsNode+"/subscription", map[string]any{"force": true}); err != nil {
		return nil, err
	}
	return msg("Proxmox Backup Server checked its subscription."), nil
}

var subscriptionKey = regexp.MustCompile(`(?i)^pbs[a-z]-[0-9a-f]{10}$`)

func pbsSetSubscription(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	key := a.s("key")
	if !subscriptionKey.MatchString(key) {
		return nil, errors.New("Enter the subscription key, such as pbsc-1234567890")
	}
	if _, err := c.write(ctx, "PUT", pbsNode+"/subscription", map[string]any{"key": key}); err != nil {
		return nil, err
	}
	return msg("Subscription key saved; Proxmox Backup Server checks it now."), nil
}

// --- the server itself ----------------------------------------------------

func pbsNodeStatus(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	s, err := c.object(ctx, pbsNode+"/status", nil)
	if err != nil {
		return nil, err
	}
	v, _ := c.object(ctx, "/version", nil)
	sub := func(k string) row { o, _ := s[k].(map[string]any); return row(o) }
	mem, root, swap, cpu, info, boot := sub("memory"), sub("root"), sub("swap"), sub("cpuinfo"), sub("info"), sub("boot-info")
	pct := func(a, b any) any {
		x, y := num(a), num(b)
		if x == nil || y == nil || *y == 0 {
			return nil
		}
		return fmt.Sprintf("%d%%", int(math.Round(*x / *y * 100)))
	}
	percent := func(v any) any {
		if n := num(v); n != nil {
			return fmt.Sprintf("%.1f%%", *n*100)
		}
		return nil
	}
	var version, uptime, cpuModel, bootMode any
	if v != nil {
		version = str(v["version"]) + "-" + str(v["release"])
	}
	if n := num(s["uptime"]); n != nil {
		uptime = fmt.Sprintf("%d days", int(*n/86400))
	}
	if str(cpu["model"]) != "" {
		cpuModel = fmt.Sprintf("%s (%s CPUs, %s sockets)", str(cpu["model"]), str(cpu["cpus"]), str(cpu["sockets"]))
	}
	if str(boot["mode"]) != "" {
		bootMode = str(boot["mode"])
		if truthy(boot["secureboot"]) {
			bootMode = str(boot["mode"]) + ", Secure Boot"
		}
	}
	load := strs(s["loadavg"])
	var loadText any
	if len(load) > 0 {
		loadText = strings.Join(load, ", ")
	}
	return map[string]any{"version": version, "kernel": orNil(str(s["kversion"])), "uptime": uptime, "cpu": percent(s["cpu"]), "iowait": percent(s["wait"]),
		"load": loadText, "cpuModel": cpuModel, "memoryUsed": numAny(mem["used"]), "memoryTotal": numAny(mem["total"]), "memory": pct(mem["used"], mem["total"]),
		"swapUsed": numAny(swap["used"]), "rootUsed": numAny(root["used"]), "rootTotal": numAny(root["total"]), "rootDisk": pct(root["used"], root["total"]),
		"boot": bootMode, "fingerprint": orNil(str(info["fingerprint"]))}, nil
}

func nodeChart(fields map[string]func(any) any) func(context.Context, *pbsClient, pbsArgs) (any, error) {
	return func(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
		rows, err := rrd(ctx, c, pbsNode+"/rrd", timeframe(a, "day"))
		if err != nil {
			return nil, err
		}
		return chart(rows, fields), nil
	}
}

func times100(v any) any {
	if n := num(v); n != nil {
		return math.Round(*n*10000) / 100
	}
	return nil
}

func pbsServices(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, pbsNode+"/services", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, s := range rows {
		out = append(out, map[string]any{"service": str(s["service"]), "name": str(s["name"]), "description": str(s["desc"]), "state": str(s["state"]), "unitState": str(s["unit-state"])})
	}
	return out, nil
}

var serviceName = regexp.MustCompile(`^[a-z0-9-]+$`)

func pbsServiceCommand(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	cmd := a.s("command")
	switch cmd {
	case "start", "stop", "restart", "reload":
	default:
		return nil, errors.New("Choose start, stop, restart or reload")
	}
	service := a.s("service")
	if !serviceName.MatchString(service) {
		return nil, errors.New("Choose a service")
	}
	upid, err := c.write(ctx, "POST", pbsNode+"/services/"+service+"/"+cmd, nil)
	if err != nil {
		return nil, err
	}
	return started(strings.ToUpper(cmd[:1])+cmd[1:]+" "+service, upid), nil
}

func pbsUpdates(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, pbsNode+"/apt/update", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, p := range rows {
		out = append(out, map[string]any{"package": str(p["Package"]), "title": str(p["Title"]), "current": str(p["OldVersion"]), "available": str(p["Version"]),
			"origin": str(p["Origin"]), "priority": str(p["Priority"])})
	}
	return out, nil
}

func pbsRefreshUpdates(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	upid, err := c.write(ctx, "POST", pbsNode+"/apt/update", nil)
	if err != nil {
		return nil, err
	}
	return started("Refreshing the package lists", upid), nil
}

func pbsRepositories(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	v, err := c.object(ctx, pbsNode+"/apt/repositories", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, f := range rowsOf(v["files"]) {
		for _, r := range rowsOf(f["repositories"]) {
			out = append(out, map[string]any{"file": str(f["path"]), "types": strings.Join(strs(r["Types"]), " "), "uris": strings.Join(strs(r["URIs"]), " "),
				"suites": strings.Join(strs(r["Suites"]), " "), "components": strings.Join(strs(r["Components"]), " "), "enabled": truthy(r["Enabled"])})
		}
	}
	return out, nil
}

func pbsDisks(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, pbsNode+"/disks/list", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, d := range rows {
		health := str(d["status"])
		if health == "" {
			health = "unknown"
		}
		out = append(out, map[string]any{"name": str(d["name"]), "model": joinNonEmpty(str(d["vendor"]), str(d["model"])), "serial": str(d["serial"]),
			"type": str(d["disk-type"]), "size": numAny(d["size"]), "used": str(d["used"]), "health": health, "wearout": numAny(d["wearout"])})
	}
	return out, nil
}

var diskName = regexp.MustCompile(`^[a-z0-9]+$`)

func pbsSmart(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	disk := a.s("name")
	if !diskName.MatchString(disk) {
		return nil, errors.New("Choose a disk")
	}
	v, err := c.object(ctx, pbsNode+"/disks/smart", map[string]any{"disk": disk})
	if err != nil {
		return nil, err
	}
	out := []string{"SMART health of " + disk + ": " + str(v["status"])}
	for _, x := range rowsOf(v["attributes"]) {
		out = append(out, fmt.Sprintf("%s %s: %s (worst %s, threshold %s, raw %s)", str(x["id"]), str(x["name"]), str(x["value"]), str(x["worst"]), str(x["threshold"]), str(x["raw"])))
	}
	return map[string]any{"text": strings.Join(out, "\n")}, nil
}

func pbsNetwork(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	rows, err := c.list(ctx, pbsNode+"/network", nil)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, n := range rows {
		address := str(n["cidr"])
		if address == "" {
			address = str(n["address"])
		}
		out = append(out, map[string]any{"name": str(n["name"]), "type": str(n["type"]), "active": truthy(n["active"]), "autostart": truthy(n["autostart"]),
			"address": address, "gateway": str(n["gateway"]), "address6": str(n["cidr6"]), "ports": strs(n["bridge_ports"]), "comment": str(n["comments"])})
	}
	return out, nil
}

func pbsDNSTime(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	dns, err := c.object(ctx, pbsNode+"/dns", nil)
	if err != nil {
		return nil, err
	}
	t, err := c.object(ctx, pbsNode+"/time", nil)
	if err != nil {
		return nil, err
	}
	servers := []string{}
	for _, k := range []string{"dns1", "dns2", "dns3"} {
		if s := str(dns[k]); s != "" {
			servers = append(servers, s)
		}
	}
	return map[string]any{"search": orNil(str(dns["search"])), "dns": servers, "timezone": orNil(str(t["timezone"])), "time": iso(t["time"])}, nil
}

func pbsSyslog(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	limit := 500.0
	if n := a.n("limit"); n != nil {
		limit = math.Min(math.Max(*n, 1), maxPBSRows)
	}
	rows, err := c.list(ctx, pbsNode+"/syslog", map[string]any{"limit": int(limit), "service": a.s("service"), "since": a.s("since")})
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range rows {
		out = append(out, map[string]any{"n": numAny(r["n"]), "line": str(r["t"])})
	}
	return out, nil
}

func pbsReport(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	v, err := c.get(ctx, pbsNode+"/report", nil)
	if err != nil {
		return nil, err
	}
	text, _ := v.(string)
	if len(text) > maxPBSFile {
		text = text[:maxPBSFile]
	}
	return textDownload("pbs-system-report.txt", text), nil
}

func pbsPower(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	command := a.s("command")
	if command != "reboot" && command != "shutdown" {
		return nil, errors.New("Choose reboot or shutdown")
	}
	if _, err := c.write(ctx, "POST", pbsNode+"/status", map[string]any{"command": command}); err != nil {
		return nil, err
	}
	if command == "reboot" {
		return msg("The backup server is rebooting."), nil
	}
	return msg("The backup server is shutting down."), nil
}

// --- the API console -------------------------------------------------------

var consolePath = regexp.MustCompile(`^/[A-Za-z0-9/._@!:%=-]*$`)

func pbsAPIConsole(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	method := strings.ToUpper(a.s("method"))
	if method == "" {
		method = "GET"
	}
	switch method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return nil, errors.New("Choose GET, POST, PUT or DELETE")
	}
	path := strings.TrimPrefix(strings.TrimPrefix(a.s("path"), "/api2/json"), "api2/json")
	if !consolePath.MatchString(path) || strings.Contains(path, "..") {
		return nil, errors.New("Enter a path such as /admin/datastore or /nodes/localhost/status")
	}
	params := map[string]any{}
	if p := a.s("params"); p != "" {
		if json.Unmarshal([]byte(p), &params) != nil {
			return nil, errors.New("Parameters must be a JSON object")
		}
	}
	var data any
	var err error
	if method == "GET" {
		data, err = c.call(ctx, method, path, params)
	} else {
		data, err = c.write(ctx, method, path, params)
	}
	if err != nil {
		return nil, err
	}
	out, _ := json.MarshalIndent(data, "", "  ")
	return map[string]any{"text": truncate(string(out), 1<<20)}, nil
}

// --- the Overview -----------------------------------------------------------

const spaceWarn = 85

func pbsOverview(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) {
	version, err := c.object(ctx, "/version", nil)
	if err != nil {
		return nil, err
	}
	usage, err := tolerate(c.list(ctx, "/status/datastore-usage", nil))
	if err != nil {
		return nil, err
	}
	jobs := []map[string]any{}
	failing := 0
	for _, k := range []string{"verify", "prune", "sync", "gc"} {
		rows, err := tolerate(c.list(ctx, "/admin/"+k, nil))
		if err != nil {
			return nil, err
		}
		for _, j := range rows {
			name, label := str(j["id"]), strings.ToUpper(k[:1])+k[1:]
			if k == "gc" {
				name, label = str(j["store"]), "Garbage collection"
			}
			state := runState(j)
			if state == "failed" {
				failing++
			}
			jobs = append(jobs, map[string]any{"key": label + ":" + name, "kind": label, "name": name, "store": str(j["store"]), "state": state,
				"lastRun": iso(j["last-run-endtime"]), "nextRun": iso(j["next-run"])})
		}
	}
	day := time.Now().Add(-24 * time.Hour).Unix()
	failedRows, err := tolerate(c.list(ctx, pbsNode+"/tasks", map[string]any{"errors": true, "since": day, "limit": 50}))
	if err != nil {
		return nil, err
	}
	failed := []map[string]any{}
	for _, t := range failedRows {
		if taskState(t) == "failed" {
			failed = append(failed, map[string]any{"upid": str(t["upid"]), "type": taskLabel(str(t["worker_type"])), "target": target(t["worker_id"]),
				"started": iso(t["starttime"]), "status": str(t["status"])})
		}
	}
	sub, err := c.object(ctx, pbsNode+"/subscription", nil)
	if err != nil && !pbsDenied(err) && !pbsAbsent(err) {
		return nil, err
	}
	stores := []map[string]any{}
	full, down := 0, 0
	for _, u := range usage {
		used, total := num(u["used"]), num(u["total"])
		p := pct1(used, total)
		if f, ok := p.(float64); ok && f >= spaceWarn {
			full++
		}
		if str(u["error"]) != "" || str(u["mount-status"]) == "notmounted" {
			down++
		}
		stores = append(stores, map[string]any{"store": str(u["store"]), "used": numAny(u["used"]), "total": numAny(u["total"]), "available": numAny(u["avail"]),
			"usedPercent": p, "fullBy": iso(u["estimated-full-date"]), "error": str(u["error"])})
	}
	health := "good"
	switch {
	case down > 0 || failing > 0:
		health = "bad"
	case full > 0 || len(failed) > 0:
		health = "warn"
	}
	return map[string]any{"version": str(version["version"]) + "-" + str(version["release"]), "health": health, "datastores": stores, "jobs": jobs,
		"failingJobs": failing, "failedTasks": failed, "subscription": orNil(str(sub["status"])), "subscriptionProduct": orNil(str(sub["productname"])),
		"allowChanges": c.allowChanges}, nil
}

// --- Flow steps --------------------------------------------------------------

// followFor is how long a Flow step waits for its task, and how often it
// looks.
var followFor, followEvery = 100 * time.Second, 3 * time.Second

func follow(ctx context.Context, c *pbsClient, id string, wait bool) (any, error) {
	if !wait {
		return map[string]any{"upid": id, "status": "running", "finished": false}, nil
	}
	deadline := time.Now().Add(followFor)
	for time.Now().Before(deadline) {
		s, err := c.object(ctx, pbsNode+"/tasks/"+url.PathEscape(id)+"/status", nil)
		if err != nil {
			return nil, err
		}
		if str(s["status"]) == "stopped" {
			exit := str(s["exitstatus"])
			if exit != "OK" && !strings.HasPrefix(exit, "WARNINGS") {
				return nil, errors.New("The Proxmox Backup Server task failed: " + exit)
			}
			status := "warnings"
			if exit == "OK" {
				status = "ok"
			}
			return map[string]any{"upid": id, "status": status, "finished": true}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(followEvery):
		}
	}
	return map[string]any{"upid": id, "status": "running", "finished": false}, nil
}

func pbsFlowRunJob(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	k, err := jobKind(a.s("kind"))
	if err != nil {
		return nil, errors.New("kind must be verify, prune or sync")
	}
	id, err := needName(a.s("job"), "Enter the job's ID")
	if err != nil {
		return nil, err
	}
	upid, err := c.write(ctx, "POST", "/admin/"+k+"/"+url.PathEscape(id)+"/run", nil)
	if err != nil {
		return nil, err
	}
	return follow(ctx, c, str(upid), a.b("wait"))
}

func pbsFlowGC(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	store, err := needName(a.s("store"), "Enter the datastore")
	if err != nil {
		return nil, err
	}
	upid, err := c.write(ctx, "POST", "/admin/datastore/"+url.PathEscape(store)+"/gc", nil)
	if err != nil {
		return nil, err
	}
	return follow(ctx, c, str(upid), a.b("wait"))
}

func pbsFlowVerify(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	store, err := needName(a.s("store"), "Enter the datastore")
	if err != nil {
		return nil, err
	}
	upid, err := c.write(ctx, "POST", "/admin/datastore/"+url.PathEscape(store)+"/verify", withNS(map[string]any{"ignore-verified": true}, a.s("ns")))
	if err != nil {
		return nil, err
	}
	return follow(ctx, c, str(upid), a.b("wait"))
}

func pbsFlowUsage(ctx context.Context, c *pbsClient, a pbsArgs) (any, error) {
	store := a.s("store")
	rows, err := c.list(ctx, "/status/datastore-usage", nil)
	if err != nil {
		return nil, err
	}
	for _, u := range rows {
		if str(u["store"]) == store {
			used, total := numOr(u["used"], 0), numOr(u["total"], 0)
			pct := 0.0
			if total > 0 {
				pct = math.Round(used/total*1000) / 10
			}
			return map[string]any{"used": used, "total": total, "available": numOr(u["avail"], 0), "usedPercent": pct}, nil
		}
	}
	return nil, fmt.Errorf("There is no datastore %s, or the token may not see it", store)
}

// pbsHandlers are every operation, by name.
var pbsHandlers = map[string]pbsHandler{
	"test":     {Label: "Test the connection", fn: func(ctx context.Context, c *pbsClient, _ pbsArgs) (any, error) { return pbsTest(ctx, c) }},
	"overview": {Label: "Overview", fn: pbsOverview},
	// Datastores.
	"datastores":         {Label: "Datastores", fn: pbsDatastores},
	"datastore":          {Label: "A datastore", fn: pbsDatastore},
	"usageChart":         {Label: "A datastore's space over time", fn: pbsUsageChart},
	"ioChart":            {Label: "A datastore's throughput", fn: pbsIOChart},
	"capacityChart":      {Label: "Every datastore's space", fn: pbsCapacityChart},
	"startGc":            {Label: "Start garbage collection", Write: true, fn: pbsStartGC},
	"verifyDatastore":    {Label: "Verify a datastore", Write: true, fn: pbsVerifyDatastore},
	"pruneDatastore":     {Label: "Prune a datastore", Write: true, Confirm: "store", DryRun: "dryRun", fn: pbsPruneDatastore},
	"setMaintenance":     {Label: "Set a datastore's maintenance mode", Write: true, fn: pbsSetMaintenance},
	"configureDatastore": {Label: "Change a datastore's settings", Write: true, fn: pbsConfigureDatastore},
	"mount":              {Label: "Mount a removable datastore", Write: true, fn: pbsMountOp("mount", "Mounting")},
	"unmount":            {Label: "Unmount a removable datastore", Write: true, fn: pbsMountOp("unmount", "Unmounting")},
	"namespaces":         {Label: "Namespaces", fn: pbsNamespaces},
	"createNamespace":    {Label: "Create a namespace", Write: true, fn: pbsCreateNamespace},
	"deleteNamespace":    {Label: "Delete a namespace", Write: true, Confirm: "ns", fn: pbsDeleteNamespace},
	// Snapshots and groups.
	"groups":       {Label: "Backup groups", fn: pbsGroups},
	"snapshots":    {Label: "Snapshots", fn: pbsSnapshots},
	"snapshot":     {Label: "A snapshot", fn: pbsSnapshot},
	"files":        {Label: "A snapshot's archives", fn: pbsFiles},
	"downloadFile": {Label: "Download a snapshot's archive", fn: pbsDownloadFile},
	"catalog":      {Label: "Browse a snapshot's files", fn: pbsCatalog},
	"downloadPath": {Label: "Download a file from a snapshot", fn: pbsDownloadPath},
	"protect": {Label: "Protect or unprotect a snapshot", Write: true, fn: snapshotWrite("PUT", "/protected", func(a pbsArgs) map[string]any {
		return map[string]any{"protected": a.b("protected")}
	}, func(a pbsArgs, _ any) any {
		if a.b("protected") {
			return msg("%s is protected from pruning.", a.s("snapshot"))
		}
		return msg("%s is no longer protected.", a.s("snapshot"))
	})},
	"setNotes": {Label: "Change a snapshot's notes", Write: true, fn: snapshotWrite("PUT", "/notes", func(a pbsArgs) map[string]any {
		return map[string]any{"notes": truncate(a.raw("notes"), 64<<10)}
	}, func(pbsArgs, any) any { return msg("Notes saved.") })},
	"verifySnapshot": {Label: "Verify a snapshot", Write: true, fn: snapshotWrite("POST", "/verify", nil, func(a pbsArgs, res any) any {
		return started("Verifying "+a.s("snapshot"), res)
	})},
	"forgetSnapshot": {Label: "Forget a snapshot", Write: true, Confirm: "snapshot", fn: pbsForgetSnapshot},
	"groupNotes": {Label: "Change a group's notes", Write: true, fn: groupWrite("PUT", "/group-notes", func(a pbsArgs) (map[string]any, error) {
		return map[string]any{"notes": truncate(a.raw("notes"), 64<<10)}, nil
	}, func(pbsArgs) any { return msg("Group notes saved.") })},
	"changeOwner": {Label: "Change a group's owner", Write: true, fn: groupWrite("POST", "/change-owner", func(a pbsArgs) (map[string]any, error) {
		if !authID.MatchString(a.s("newOwner")) {
			return nil, errors.New("Enter the new owner as user@realm or user@realm!token")
		}
		return map[string]any{"new-owner": a.s("newOwner")}, nil
	}, func(a pbsArgs) any { return msg("%s now belongs to %s.", a.s("group"), a.s("newOwner")) })},
	"pruneGroup": {Label: "Prune a backup group", Write: true, Confirm: "group", DryRun: "dryRun", fn: pbsPruneGroup},
	"forgetGroup": {Label: "Forget a backup group", Write: true, Confirm: "group", fn: groupWrite("DELETE", "/groups", nil, func(a pbsArgs) any {
		return msg("%s and its snapshots forgotten. Garbage collection frees their space.", a.s("group"))
	})},
	// Jobs.
	"jobs":       {Label: "Jobs", fn: pbsJobs},
	"verifyJobs": {Label: "Verify jobs", fn: jobsOf("verify")},
	"pruneJobs":  {Label: "Prune jobs", fn: jobsOf("prune")},
	"syncJobs":   {Label: "Sync jobs", fn: jobsOf("sync")},
	"gcJobs":     {Label: "Garbage collection schedules", fn: pbsGCJobs},
	"runJob":     {Label: "Run a job now", Write: true, fn: pbsRunJob},
	"createJob":  {Label: "Create a job", Write: true, fn: pbsCreateJob},
	"updateJob":  {Label: "Change a job", Write: true, fn: pbsUpdateJob},
	"toggleJob":  {Label: "Pause or resume a job", Write: true, fn: pbsToggleJob},
	"deleteJob":  {Label: "Remove a job", Write: true, Confirm: "id", fn: pbsDeleteJob},
	// Tasks.
	"tasks":       {Label: "Tasks", fn: pbsTasks},
	"task":        {Label: "A task", fn: pbsTask},
	"taskLog":     {Label: "A task's log", fn: pbsTaskLog},
	"taskLogFile": {Label: "Download a task's log", fn: pbsTaskLogFile},
	"stopTask":    {Label: "Stop a task", Write: true, fn: pbsStopTask},
	// Remotes and traffic control.
	"remotes":      {Label: "Remotes", fn: pbsRemotes},
	"createRemote": {Label: "Add a remote", Write: true, Recent: true, fn: pbsCreateRemote},
	"updateRemote": {Label: "Change a remote", Write: true, Recent: true, fn: pbsUpdateRemote},
	"deleteRemote": {Label: "Remove a remote", Write: true, Confirm: "name", fn: pbsDeleteNamed("/config/remote", "Remote")},
	"scanRemote":   {Label: "What a remote offers", fn: pbsScanRemote},
	"trafficRules": {Label: "Traffic rules", fn: pbsTrafficRules},
	"createRule":   {Label: "Add a traffic rule", Write: true, fn: pbsCreateRule},
	"updateRule":   {Label: "Change a traffic rule", Write: true, fn: pbsUpdateRule},
	"deleteRule":   {Label: "Remove a traffic rule", Write: true, Confirm: "name", fn: pbsDeleteNamed("/config/traffic-control", "Traffic rule")},
	// Tape.
	"drives": {Label: "Tape drives", fn: tapeList("/tape/drive", func(d row) map[string]any {
		state := str(d["state"])
		if state == "" {
			state = "idle"
		}
		return map[string]any{"name": str(d["name"]), "model": joinNonEmpty(str(d["vendor"]), str(d["model"])), "serial": str(d["serial"]), "path": str(d["path"]),
			"changer": str(d["changer"]), "slot": numAny(d["changer-drivenum"]), "state": state}
	})},
	"changers": {Label: "Tape changers", fn: tapeList("/tape/changer", func(c row) map[string]any {
		return map[string]any{"name": str(c["name"]), "model": joinNonEmpty(str(c["vendor"]), str(c["model"])), "serial": str(c["serial"]), "path": str(c["path"])}
	})},
	"media": {Label: "Tape media", fn: tapeList("/tape/media/list", func(m row) map[string]any {
		return map[string]any{"label": str(m["label-text"]), "uuid": str(m["uuid"]), "pool": str(m["pool"]), "mediaSet": str(m["media-set-name"]),
			"location": str(m["location"]), "status": str(m["status"]), "expired": truthy(m["expired"]), "used": numAny(m["bytes-used"]), "written": iso(m["ctime"])}
	})},
	"pools": {Label: "Media pools", fn: tapeList("/config/media-pool", func(p row) map[string]any {
		return map[string]any{"name": str(p["name"]), "allocation": str(p["allocation"]), "retention": str(p["retention"]), "template": str(p["template"]),
			"encrypt": str(p["encrypt"]), "comment": str(p["comment"])}
	})},
	"tapeJobs": {Label: "Tape backup jobs", fn: tapeList("/tape/backup", func(j row) map[string]any {
		return map[string]any{"id": str(j["id"]), "store": str(j["store"]), "pool": str(j["pool"]), "drive": str(j["drive"]), "schedule": str(j["schedule"]),
			"state": runState(j), "lastRun": iso(j["last-run-endtime"]), "nextRun": iso(j["next-run"]), "comment": str(j["comment"])}
	})},
	"runTapeJob": {Label: "Run a tape backup job", Write: true, fn: tapeTask("POST", "/tape/backup/{}", "Tape backup job")},
	"ejectMedia": {Label: "Eject a tape", Write: true, fn: tapeTask("POST", "/tape/drive/{}/eject-media", "Ejecting the tape in")},
	"inventory":  {Label: "Inventory a tape drive", Write: true, fn: tapeTask("PUT", "/tape/drive/{}/inventory", "Inventory of")},
	// Access.
	"users":       {Label: "Users", fn: pbsUsers},
	"createUser":  {Label: "Add a user", Write: true, Recent: true, fn: pbsCreateUser},
	"updateUser":  {Label: "Change a user", Write: true, fn: pbsUpdateUser},
	"toggleUser":  {Label: "Enable or disable a user", Write: true, Recent: true, fn: pbsToggleUser},
	"setPassword": {Label: "Change a user's password", Write: true, Recent: true, fn: pbsSetPassword},
	"deleteUser":  {Label: "Remove a user", Write: true, Recent: true, Confirm: "userid", fn: pbsDeleteUser},
	"tokens":      {Label: "API tokens", fn: pbsTokens},
	"createToken": {Label: "Create an API token", Write: true, Recent: true, fn: pbsCreateToken},
	"toggleToken": {Label: "Enable or disable an API token", Write: true, Recent: true, fn: pbsToggleToken},
	"deleteToken": {Label: "Remove an API token", Write: true, Recent: true, Confirm: "tokenid", fn: pbsDeleteToken},
	"acl":         {Label: "Permissions", fn: pbsACL},
	"addAcl":      {Label: "Give a role", Write: true, Recent: true, fn: pbsAddACL},
	"removeAcl":   {Label: "Remove a role", Write: true, Recent: true, Confirm: "role", fn: pbsRemoveACL},
	"roles":       {Label: "Roles", fn: pbsRoles},
	"realms":      {Label: "Realms", fn: pbsRealms},
	"tfa":         {Label: "Two-factor entries", fn: pbsTFA},
	"permissions": {Label: "What a user or token may do", fn: pbsPermissions},
	// Notifications.
	"targets":       {Label: "Notification targets", fn: pbsTargets},
	"testTarget":    {Label: "Send a test notification", Write: true, fn: pbsTestTarget},
	"toggleTarget":  {Label: "Enable or disable a notification target", Write: true, fn: pbsToggleTarget},
	"deleteTarget":  {Label: "Remove a notification target", Write: true, Confirm: "name", fn: pbsDeleteTarget},
	"createTarget":  {Label: "Add a notification target", Write: true, Recent: true, fn: pbsCreateTarget},
	"matchers":      {Label: "Notification matchers", fn: pbsMatchers},
	"createMatcher": {Label: "Add a notification matcher", Write: true, fn: pbsCreateMatcher},
	"toggleMatcher": {Label: "Enable or disable a matcher", Write: true, fn: pbsToggleMatcher},
	"deleteMatcher": {Label: "Remove a matcher", Write: true, Confirm: "name", fn: pbsDeleteMatcher},
	// Certificates and the subscription.
	"certificates":      {Label: "Certificates", fn: pbsCertificates},
	"acme":              {Label: "ACME", fn: pbsACME},
	"orderCertificate":  {Label: "Order or renew the ACME certificate", Write: true, fn: pbsOrderCertificate},
	"subscription":      {Label: "Subscription", fn: pbsSubscription},
	"checkSubscription": {Label: "Check the subscription", Write: true, fn: pbsCheckSubscription},
	"setSubscription":   {Label: "Set the subscription key", Write: true, Recent: true, fn: pbsSetSubscription},
	// The server itself.
	"nodeStatus":     {Label: "Server status", fn: pbsNodeStatus},
	"cpuChart":       {Label: "CPU", fn: nodeChart(map[string]func(any) any{"cpu>cpu": times100, "iowait>iowait": times100})},
	"memoryChart":    {Label: "Memory", fn: nodeChart(map[string]func(any) any{"memused>used": gibOf, "memtotal>total": gibOf})},
	"networkChart":   {Label: "Network", fn: nodeChart(map[string]func(any) any{"netin>netin": mibOf, "netout>netout": mibOf})},
	"loadChart":      {Label: "Load", fn: nodeChart(map[string]func(any) any{"loadavg>load": numAny})},
	"services":       {Label: "Services", fn: pbsServices},
	"serviceCommand": {Label: "Start, stop or restart a service", Write: true, fn: pbsServiceCommand},
	"updates":        {Label: "Updates", fn: pbsUpdates},
	"refreshUpdates": {Label: "Refresh the package lists", Write: true, fn: pbsRefreshUpdates},
	"repositories":   {Label: "Package repositories", fn: pbsRepositories},
	"disks":          {Label: "Disks", fn: pbsDisks},
	"smart":          {Label: "A disk's SMART report", fn: pbsSmart},
	"network":        {Label: "Network interfaces", fn: pbsNetwork},
	"dnsTime":        {Label: "DNS and time", fn: pbsDNSTime},
	"syslog":         {Label: "System log", fn: pbsSyslog},
	"report":         {Label: "Download the system report", fn: pbsReport},
	"power":          {Label: "Reboot or shut down the server", Write: true, Recent: true, Confirm: "command", fn: pbsPower},
	// The API console.
	"apiConsole": {Label: "Call the Proxmox Backup Server API", Write: true, Recent: true, fn: pbsAPIConsole},
	// Flow steps.
	"flowRunJob": {Label: "Run a PBS job from a Flow", Write: true, fn: pbsFlowRunJob},
	"flowGc":     {Label: "Collect garbage from a Flow", Write: true, fn: pbsFlowGC},
	"flowVerify": {Label: "Verify a datastore from a Flow", Write: true, fn: pbsFlowVerify},
	"flowUsage":  {Label: "Read a datastore's space", fn: pbsFlowUsage},
}

// pbsReads are the handlers the API console runs as reads: a GET never
// changes anything, so it needs no Allow changes.
func pbsWrites(name string, a pbsArgs) bool {
	h := pbsHandlers[name]
	if name == "apiConsole" {
		method, _ := consoleTarget(a)
		return method != "GET"
	}
	// A prune's dry run changes nothing, so it is a read: no Allow
	// changes, no Change Calendar.
	if h.DryRun != "" && a.dry(h.DryRun) {
		return false
	}
	return h.Write
}

// digest is a short, stable digest for event IDs.
func digest(parts ...any) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}
