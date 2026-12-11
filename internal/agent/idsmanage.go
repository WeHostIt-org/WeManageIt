package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/idsrules"
)

// Intrusion detection rule changes (Firewall Management FW7), on the same
// guarded path as host firewall changes (fwmanage.go). The agent changes
// three files only, in WeManageIt's own directory (idsrules.HostDir), which
// the Suricata add-on mounts; it renders them itself from the typed rule
// set and refuses when they differ from what Core previewed. Then, inside
// the add-on's container and with fixed argument lists (no shell), it runs
// suricata-update, which merges ET Open and the custom rules, and has
// Suricata reload its rules. Before that it:
//
//   - needs -ids-manage (Core cannot turn it on), -host-root and Docker;
//   - checks that Suricata runs as a passive IDS (no NFQUEUE, no inline
//     copy mode): only then can no rule drop a packet, so no change can cut
//     off SSH, the agent's connection to Core or anything else;
//   - saves the files and the merged rule file it replaces.
//
// It restores both by itself unless Core confirms within the window, after
// it opens a new connection to Core; the window survives a restart.

// idsEngine reads and writes WeManageIt's Suricata files and runs the add-on's
// own tools; tests replace it.
type idsEngine interface {
	// ReadFiles returns WeManageIt's rule files, nil when there are none.
	ReadFiles() (map[string]string, error)
	// WriteFiles replaces them; nil removes them.
	WriteFiles(files map[string]string) error
	// ReadRules and WriteRules are the merged rule file suricata-update
	// writes.
	ReadRules() ([]byte, bool, error)
	WriteRules(b []byte) error
	// Update runs suricata-update in the container (downloading ET Open
	// again when sources is set), Reload has Suricata reload its rules.
	Update(ctx context.Context, sources bool) error
	Reload(ctx context.Context) error
	// Health is Suricata's container state, mode and rule counts.
	Health(ctx context.Context) (agentprotocol.IDSEngine, error)
}

// idsCommands are the only commands a change runs, inside the Suricata
// add-on's container, without a shell.
var idsCommands = map[string][]string{
	"update":  {"suricata-update", "--no-reload", "--disable-conf", idsrules.ContainerDir + "/" + idsrules.FileDisable, "--local", idsrules.ContainerDir + "/" + idsrules.FileCustom},
	"offline": {"suricata-update", "--no-reload", "--offline", "--disable-conf", idsrules.ContainerDir + "/" + idsrules.FileDisable, "--local", idsrules.ContainerDir + "/" + idsrules.FileCustom},
	"reload":  {"suricatasc", "-c", "reload-rules"},
	"stats":   {"suricatasc", "-c", "ruleset-stats"},
}

// hostIDS is the real engine: files through the host root, commands
// through Docker in Suricata's container.
type hostIDS struct {
	root string
	c    *Client
}

// The files are reached only through idsDir (idsfs.go): every directory
// below the host root opened without following a symlink, files opened
// with O_NOFOLLOW and kept only when regular with one link, writes through
// an exclusively created file renamed over the name. The merged rule file's
// directory is written by suricata-update inside the container, so a link,
// FIFO or hard link put there is refused, never followed.

// openHostDir opens WeManageIt's rule directory; ok is false when it does
// not exist.
func (e hostIDS) openHostDir() (*idsDir, bool, error) {
	d, err := openIDSDir(e.root, idsrules.HostDir)
	if idsMissing(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("/" + idsrules.HostDir + " is not a directory WeManageIt can use: " + err.Error())
	}
	return d, true, nil
}

func (e hostIDS) ReadFiles() (map[string]string, error) {
	d, ok, err := e.openHostDir()
	if err != nil || !ok {
		return nil, err
	}
	defer d.close()
	out := map[string]string{}
	for _, name := range idsrules.Files {
		b, err := d.readFile(name, 4<<20)
		if idsMissing(err) {
			continue
		}
		if err != nil {
			return nil, errors.New(name + " is not a regular file WeManageIt can read")
		}
		out[name] = string(b)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (e hostIDS) WriteFiles(files map[string]string) error {
	d, ok, err := e.openHostDir()
	if err != nil {
		return err
	}
	if !ok {
		if files == nil {
			return nil
		}
		// Below etc, which only root writes.
		if err = os.MkdirAll(filepath.Join(e.root, filepath.FromSlash(idsrules.HostDir)), 0o755); err != nil {
			return err
		}
		if d, ok, err = e.openHostDir(); err != nil || !ok {
			return errors.New("could not create /" + idsrules.HostDir)
		}
	}
	defer d.close()
	for _, name := range idsrules.Files {
		body, keep := files[name]
		if !keep {
			if err := d.removeAny(name); err != nil {
				return err
			}
			continue
		}
		if err := d.writeFile(name, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// rulesDir opens the directory of the merged rule file.
func (e hostIDS) rulesDir() (*idsDir, error) {
	return openIDSDir(e.root, path.Dir(idsrules.RulesFile))
}

func (e hostIDS) ReadRules() ([]byte, bool, error) {
	d, err := e.rulesDir()
	if idsMissing(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("the add-on's rule directory is not a directory WeManageIt can use")
	}
	defer d.close()
	b, err := d.readFile(path.Base(idsrules.RulesFile), 256<<20)
	if idsMissing(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("the merged rule file is not a regular file WeManageIt can read")
	}
	return b, true, nil
}

func (e hostIDS) WriteRules(b []byte) error {
	d, err := e.rulesDir()
	if err != nil {
		return errors.New("the add-on's rule directory is missing")
	}
	defer d.close()
	return d.writeFile(path.Base(idsrules.RulesFile), b, 0o644)
}

// container finds the running Suricata add-on container, with the mode
// of every Suricata container on the host (suricataModeOf).
func (e hostIDS) container(ctx context.Context) (idsContainer, error) {
	ct, _, err := e.containerMode(ctx)
	return ct, err
}

func (e hostIDS) containerMode(ctx context.Context) (idsContainer, string, error) {
	if e.c.docker == nil {
		return idsContainer{}, "", errors.New("Docker is not available to the agent")
	}
	var list []struct {
		ID      string `json:"Id"`
		Names   []string
		Image   string
		State   string
		Command string
	}
	if err := e.c.dockerJSON(ctx, "GET", "/containers/json?all=1", nil, &list); err != nil {
		return idsContainer{}, "", err
	}
	var all []idsContainer
	for _, ct := range list {
		name := ""
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		all = append(all, idsContainer{ID: ct.ID, Name: name, Image: ct.Image, State: ct.State, Command: ct.Command})
	}
	ct, ok := engineOf(all, agentprotocol.IDSSuricata)
	if !ok {
		return ct, "", errors.New("No Suricata add-on runs on this Server")
	}
	return ct, suricataModeOf(all), nil
}

func (e hostIDS) exec(ctx context.Context, name string) (string, error) {
	ct, err := e.container(ctx)
	if err != nil {
		return "", err
	}
	if ct.State != "running" {
		return "", errors.New("Suricata is not running")
	}
	argv := idsCommands[name]
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out := &capped{max: 1 << 20}
	code, err := e.c.dockerExec(ctx, ct.ID, argv, []string{"LANG=C", "LC_ALL=C"}, out)
	text := out.buf.String()
	if err != nil {
		return text, err
	}
	if code != 0 {
		return text, fmt.Errorf("%s exited with %d: %s", argv[0], code, idsLastLine(text))
	}
	return text, nil
}

func idsLastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return printableAgent(lines[len(lines)-1], 300)
}

func (e hostIDS) Update(ctx context.Context, sources bool) error {
	name := "offline"
	if sources {
		name = "update"
	}
	_, err := e.exec(ctx, name)
	return err
}

func (e hostIDS) Reload(ctx context.Context) error {
	out, err := e.exec(ctx, "reload")
	if err == nil && !strings.Contains(out, `"OK"`) {
		err = errors.New("Suricata did not reload its rules: " + idsLastLine(out))
	}
	return err
}

func (e hostIDS) Health(ctx context.Context) (agentprotocol.IDSEngine, error) {
	h := agentprotocol.IDSEngine{Engine: agentprotocol.IDSSuricata, State: agentprotocol.IDSAbsent}
	ct, mode, err := e.containerMode(ctx)
	if err != nil {
		return h, err
	}
	h.Container, h.Image, h.Mode, h.Interface = printableAgent(ct.Name, 120), printableAgent(ct.Image, 200), mode, suricataInterface(ct.Command)
	h.State = agentprotocol.IDSStopped
	if ct.State != "running" {
		return h, nil
	}
	h.State = agentprotocol.IDSRunning
	out, err := e.exec(ctx, "stats")
	if err != nil {
		return h, nil
	}
	h.RulesLoaded, h.RulesFailed = rulesetStats(out)
	return h, nil
}

// rulesetStats reads suricatasc's ruleset-stats answer.
func rulesetStats(out string) (loaded, failed int) {
	var doc struct {
		Message []struct {
			Loaded int `json:"rules_loaded"`
			Failed int `json:"rules_failed"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &doc) == nil {
		for _, m := range doc.Message {
			loaded, failed = loaded+max(m.Loaded, 0), failed+max(m.Failed, 0)
		}
	}
	return
}

// idsManager keeps the change waiting for confirmation and its timer. Its
// files are fwManager's: a 0700 directory, 0600 files.
type idsManager struct {
	mu       sync.Mutex
	files    *fwManager
	eng      idsEngine
	now      func() time.Time
	after    func(d time.Duration, f func()) (stop func() bool)
	stop     func() bool
	writable func() (bool, string)
	reach    func(ctx context.Context) error
}

// idsPending is a change waiting for confirmation, as saved on disk.
type idsPending struct {
	ChangeID         string            `json:"changeId"`
	Previous         map[string]string `json:"previous"`
	PreviousDigest   string            `json:"previousDigest"`
	PreviousRuleset  *idsrules.Ruleset `json:"previousRuleset,omitempty"`
	HadRules         bool              `json:"hadRules"`
	RulesSum         string            `json:"rulesSum,omitempty"`
	Applied          idsrules.Ruleset  `json:"applied"`
	Digest           string            `json:"digest"`
	Window           int               `json:"window"`
	Until            time.Time         `json:"until"`
	Created          time.Time         `json:"created"`
	Sum              string            `json:"sum"`
	SourcesRequested bool              `json:"sourcesRequested,omitempty"`
}

// idsConfirmed is the last confirmed state.
type idsConfirmed struct {
	ChangeID string            `json:"changeId"`
	Digest   string            `json:"digest"`
	Ruleset  *idsrules.Ruleset `json:"ruleset,omitempty"`
	At       time.Time         `json:"at"`
}

const idsRulesBackup = "suricata.rules.bak"

func (p idsPending) sum() string {
	p.Sum = ""
	b, _ := json.Marshal(p)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (c *Client) idsDir() string { return filepath.Join(filepath.Dir(c.config.StateFile), "ids") }

// idsManager returns the agent's manager, creating it once.
func (c *Client) idsManager() *idsManager {
	c.idsOnce.Do(func() {
		c.ids = &idsManager{
			files: &fwManager{dir: c.idsDir()},
			eng:   hostIDS{root: c.config.HostRoot, c: c},
			now:   time.Now,
			after: func(d time.Duration, f func()) func() bool {
				return time.AfterFunc(d, f).Stop
			},
			writable: c.idsWritable,
			reach:    c.firewallReachCore,
		}
	})
	return c.ids
}

// idsWritable says whether this agent may change Suricata's rules.
func (c *Client) idsWritable() (bool, string) {
	switch {
	case !c.config.IDSManage:
		return false, "Restart the agent with -ids-manage to let WeManageIt change this Server's intrusion detection rules"
	case c.config.HostRoot == "":
		return false, "Start the agent with -host-root to change intrusion detection rules"
	case c.docker == nil:
		return false, "The agent needs Docker to reach the Suricata add-on"
	}
	return true, ""
}

// recoverIDS runs at start: a change saved as waiting is rolled back on
// time even when the agent restarted without -ids-manage.
func (c *Client) recoverIDS() {
	if c.config.StateFile == "" {
		return
	}
	if _, err := os.Lstat(filepath.Join(c.idsDir(), fwPendingFile)); err != nil && !c.config.IDSManage {
		return
	}
	if c.config.HostRoot == "" {
		slog.Error("Intrusion detection: a rule change waits for confirmation or rollback, but the agent has no -host-root to restore the previous rules; start it with -host-root")
		return
	}
	c.idsManager().recover(context.Background())
}

// idsApply answers an IDSApplyTask.
func (c *Client) idsApply(ctx context.Context, task agentprotocol.Task) agentprotocol.IDSApplyResult {
	var in agentprotocol.IDSApplyRequest
	if len(task.Body) > 4<<20 || json.Unmarshal(task.Body, &in) != nil {
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyRefused, Message: "Invalid request"}
	}
	return c.idsManager().apply(ctx, in)
}

// idsChange answers a confirm or rollback task.
func (c *Client) idsChange(ctx context.Context, task agentprotocol.Task) agentprotocol.FirewallChangeResult {
	var in agentprotocol.FirewallChangeRequest
	if len(task.Body) > 4096 || json.Unmarshal(task.Body, &in) != nil || in.ChangeID == "" || len(in.ChangeID) > 64 {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Invalid request"}
	}
	m := c.idsManager()
	if task.Kind == agentprotocol.IDSConfirmTask {
		return m.confirm(ctx, in.ChangeID)
	}
	return m.rollbackNow(ctx, in.ChangeID)
}

func idsRefused(msg string) agentprotocol.IDSApplyResult {
	return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyRefused, Message: msg}
}

func (m *idsManager) apply(ctx context.Context, in agentprotocol.IDSApplyRequest) agentprotocol.IDSApplyResult {
	if ok, why := m.writable(); !ok {
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyUnavailable, Message: why}
	}
	if in.ChangeID == "" || len(in.ChangeID) > 64 || strings.ContainsAny(in.ChangeID, "/\\") {
		return idsRefused("Invalid change")
	}
	if in.WindowSeconds < agentprotocol.MinConfirmSeconds || in.WindowSeconds > agentprotocol.MaxConfirmSeconds {
		return idsRefused(fmt.Sprintf("The confirmation window is %d to %d seconds", agentprotocol.MinConfirmSeconds, agentprotocol.MaxConfirmSeconds))
	}
	rs, err := idsrules.Normalize(in.Ruleset)
	if err != nil {
		return idsRefused("The rule set is not valid: " + err.Error())
	}
	files := idsrules.Render(rs)
	digest := idsrules.FilesDigest(files)
	if digest != in.FilesDigest {
		return idsRefused("The files differ from the ones previewed (Core and the agent render differently); upgrade the agent or preview again")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, _ := m.loadPending(); p != nil {
		if p.ChangeID == in.ChangeID {
			until := p.Until
			return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyApplied, Until: &until, PreviousDigest: p.PreviousDigest, Digest: p.Digest}
		}
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyBusy, Message: "Another intrusion detection change is waiting for confirmation on this Server"}
	}
	if s := m.settled(in.ChangeID); s.State != agentprotocol.ChangeUnknown {
		return idsRefused("This change already ran on this Server (" + s.State + "); preview it again")
	}
	// The lock-out check: only a passive Suricata is changed, so no rule can
	// drop a packet.
	h, err := m.eng.Health(ctx)
	switch {
	case err != nil:
		return idsRefused(printableAgent(err.Error(), 300))
	case h.State != agentprotocol.IDSRunning:
		return idsRefused("Suricata is not running on this Server; start the add-on first")
	case h.Mode != agentprotocol.IDSModeIDS:
		return idsRefused("Suricata runs inline on this Server, where a rule could drop traffic and cut off SSH or the agent; WeManageIt changes rules only in IDS mode")
	}
	prev, err := m.eng.ReadFiles()
	if err != nil {
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyFailed, Message: "Could not read the current rule files: " + printableAgent(err.Error(), 200)}
	}
	prevDigest := idsrules.FilesDigest(prev)
	reported := m.observedDigest(prev)
	if in.PreviousDigest != "" && in.PreviousDigest != reported {
		return idsRefused("WeManageIt's rule files on this Server changed since the preview; preview again")
	}
	if prevDigest == digest && !in.UpdateSources {
		r := rs
		_ = m.files.writeJSON(fwConfirmedFile, idsConfirmed{ChangeID: in.ChangeID, Digest: digest, Ruleset: &r, At: m.now().UTC()})
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyUnchanged, PreviousDigest: reported, Digest: digest, RulesLoaded: h.RulesLoaded, RulesFailed: h.RulesFailed}
	}
	rules, had, err := m.eng.ReadRules()
	if err != nil {
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyFailed, Message: printableAgent(err.Error(), 200)}
	}
	now := m.now().UTC()
	p := &idsPending{ChangeID: in.ChangeID, Previous: prev, PreviousDigest: prevDigest, HadRules: had, Applied: rs, Digest: digest, Window: in.WindowSeconds,
		Until: now.Add(time.Duration(in.WindowSeconds) * time.Second), Created: now, SourcesRequested: in.UpdateSources}
	var conf idsConfirmed
	if m.files.readJSON(fwConfirmedFile, &conf) == nil && conf.Digest == prevDigest && conf.Ruleset != nil {
		p.PreviousRuleset = conf.Ruleset
	}
	if had {
		sum := sha256.Sum256(rules)
		p.RulesSum = hex.EncodeToString(sum[:])
		if err := m.saveBackup(rules); err != nil {
			return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyFailed, Message: "Could not save the current rules before the change: " + printableAgent(err.Error(), 200)}
		}
	}
	// Saved before writing: an agent that stops between the two restores
	// what was there when it starts.
	p.Sum = p.sum()
	if err := m.files.writeJSON(fwPendingFile, p); err != nil {
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyFailed, Message: "Could not save the current rules before the change: " + printableAgent(err.Error(), 200)}
	}
	fail := func(msg string) agentprotocol.IDSApplyResult {
		m.restoreLocked(ctx, p, msg)
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyFailed, Message: printableAgent(msg+"; the previous rules were restored", 500)}
	}
	if err := m.eng.WriteFiles(files); err != nil {
		return fail("Could not write the rule files: " + err.Error())
	}
	if err := m.eng.Update(ctx, in.UpdateSources); err != nil {
		return fail("suricata-update refused the rules: " + err.Error())
	}
	if err := m.eng.Reload(ctx); err != nil {
		return fail("Suricata did not reload its rules: " + err.Error())
	}
	after, err := m.eng.Health(ctx)
	switch {
	case err != nil || after.State != agentprotocol.IDSRunning:
		return fail("Suricata stopped after the change")
	case after.Mode != agentprotocol.IDSModeIDS:
		return fail("Suricata no longer runs in IDS mode")
	case after.RulesLoaded == 0:
		return fail("Suricata loaded no rules after the change")
	}
	m.armLocked(p.ChangeID, p.Until.Sub(m.now()))
	until := p.Until
	slog.Info("Intrusion detection: applied a rule change; it is rolled back unless Core confirms it", "change", p.ChangeID, "until", until)
	return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyApplied, Until: &until, PreviousDigest: reported, Digest: digest, RulesLoaded: after.RulesLoaded, RulesFailed: after.RulesFailed}
}

func (m *idsManager) saveBackup(b []byte) error {
	if err := os.MkdirAll(m.files.dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(m.files.dir, 0o700)
	f, err := os.CreateTemp(m.files.dir, "."+idsRulesBackup+"-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err = f.Chmod(0o600); err == nil {
		if _, err = f.Write(b); err == nil {
			err = f.Sync()
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, m.files.path(idsRulesBackup))
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// readBackup reads the saved merged rules, only when private to the agent
// and matching the sum saved with the change.
func (m *idsManager) readBackup(sum string) ([]byte, error) {
	fi, err := os.Lstat(m.files.path(idsRulesBackup))
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || !privateFile(fi) {
		return nil, errors.New("the saved rules are not a private file of the agent")
	}
	b, err := os.ReadFile(m.files.path(idsRulesBackup))
	if err != nil {
		return nil, err
	}
	s := sha256.Sum256(b)
	if hex.EncodeToString(s[:]) != sum {
		return nil, errors.New("the saved rules are damaged")
	}
	return b, nil
}

func (m *idsManager) armLocked(id string, d time.Duration) {
	if m.stop != nil {
		m.stop()
	}
	if d < 0 {
		d = 0
	}
	m.stop = m.after(d, func() { m.timeout(id) })
}

func (m *idsManager) timeout(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadPending()
	if p == nil || p.ChangeID != id {
		if err != nil {
			m.restoreLocked(context.Background(), nil, "The saved change could not be trusted: "+err.Error())
		}
		return
	}
	m.restoreLocked(context.Background(), p, "Core did not confirm within "+strconv.Itoa(p.Window)+" seconds")
}

func (m *idsManager) loadPending() (*idsPending, error) {
	if _, err := os.Lstat(m.files.path(fwPendingFile)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p idsPending
	if err := m.files.readJSON(fwPendingFile, &p); err != nil {
		return nil, err
	}
	if p.Sum == "" || p.Sum != p.sum() || p.ChangeID == "" {
		return nil, errors.New("the saved change is damaged")
	}
	return &p, nil
}

func (m *idsManager) settled(id string) agentprotocol.FirewallChangeResult {
	var rb agentprotocol.ManagedRollback
	if m.files.readJSON(fwRollbackFile, &rb) == nil && rb.ChangeID == id {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: rb.Reason}
	}
	var c idsConfirmed
	if m.files.readJSON(fwConfirmedFile, &c) == nil && c.ChangeID == id {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}
	}
	return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeUnknown, Message: "No such change is waiting on this Server"}
}

// confirm keeps the change: within the window, with the files as applied,
// Suricata running in IDS mode, and a new connection to Core getting through.
func (m *idsManager) confirm(ctx context.Context, id string) agentprotocol.FirewallChangeResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _ := m.loadPending()
	if p == nil || p.ChangeID != id {
		return m.settled(id)
	}
	if !m.now().Before(p.Until) {
		m.restoreLocked(ctx, p, "Confirmed after the window ended")
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "The window had ended; the previous rules were restored"}
	}
	if files, err := m.eng.ReadFiles(); err != nil || idsrules.FilesDigest(files) != p.Digest {
		m.restoreLocked(ctx, p, "The rule files changed during the window")
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "The rule files changed during the window; the previous rules were restored"}
	}
	if h, err := m.eng.Health(ctx); err != nil || h.State != agentprotocol.IDSRunning || h.Mode != agentprotocol.IDSModeIDS {
		m.restoreLocked(ctx, p, "Suricata stopped or changed mode during the window")
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "Suricata stopped or changed mode during the window; the previous rules were restored"}
	}
	if m.reach != nil {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := m.reach(rctx)
		cancel()
		if err != nil {
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: printableAgent("The agent could not open a new connection to Core ("+err.Error()+"); the change is not kept and is rolled back when the window ends unless a later confirmation gets through", 300)}
		}
		if !m.now().Before(p.Until) {
			m.restoreLocked(ctx, p, "Confirmed after the window ended")
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack, Message: "The window had ended; the previous rules were restored"}
		}
	}
	applied := p.Applied
	if err := m.files.writeJSON(fwConfirmedFile, idsConfirmed{ChangeID: id, Digest: p.Digest, Ruleset: &applied, At: m.now().UTC()}); err != nil {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Could not note the confirmation; the change is still waiting: " + printableAgent(err.Error(), 200)}
	}
	if err := m.files.removeFile(fwPendingFile); err != nil {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Could not keep the change: " + printableAgent(err.Error(), 200)}
	}
	_ = m.files.removeFile(idsRulesBackup)
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	slog.Info("Intrusion detection: Core confirmed a rule change", "change", id)
	return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}
}

func (m *idsManager) rollbackNow(ctx context.Context, id string) agentprotocol.FirewallChangeResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, _ := m.loadPending()
	if p == nil || p.ChangeID != id {
		return m.settled(id)
	}
	if m.restoreLocked(ctx, p, "Rolled back on request") {
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack}
	}
	return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeFailed, Message: "Restoring failed; the agent tries again in 10 seconds"}
}

// restoreLocked puts back the files and merged rules a change replaced and
// has Suricata reload them. When nothing trustworthy was saved (p nil), it
// removes WeManageIt's files, which turns nothing off and suppresses
// nothing. It tries again later when writing fails.
func (m *idsManager) restoreLocked(ctx context.Context, p *idsPending, reason string) bool {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	id := ""
	var prev map[string]string
	ok := true
	if p != nil {
		id, prev = p.ChangeID, p.Previous
	} else {
		ok = false
	}
	err := m.eng.WriteFiles(prev)
	if err == nil && p != nil && p.HadRules {
		var rules []byte
		if rules, err = m.readBackup(p.RulesSum); err == nil {
			err = m.eng.WriteRules(rules)
		}
	}
	if err != nil {
		slog.Error("Intrusion detection: rolling back failed; trying again", "change", id, "error", err)
		m.stop = m.after(fwRetry, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			q, _ := m.loadPending()
			m.restoreLocked(context.Background(), q, reason)
		})
		return false
	}
	if rerr := m.eng.Reload(ctx); rerr != nil {
		// The files are back; Suricata reads them when it next starts.
		reason += "; Suricata could not reload them now (" + printableAgent(rerr.Error(), 120) + ")"
	}
	_ = m.files.writeJSON(fwRollbackFile, agentprotocol.ManagedRollback{ChangeID: id, At: m.now().UTC(), Reason: printableAgent(reason, 300), OK: ok})
	_ = m.files.removeFile(fwPendingFile)
	_ = m.files.removeFile(idsRulesBackup)
	if p != nil && p.PreviousRuleset != nil {
		_ = m.files.writeJSON(fwConfirmedFile, idsConfirmed{Digest: p.PreviousDigest, Ruleset: p.PreviousRuleset, At: m.now().UTC()})
	} else {
		_ = m.files.removeFile(fwConfirmedFile)
	}
	slog.Warn("Intrusion detection: rolled back a rule change", "change", id, "reason", reason)
	return true
}

// recover restores a change saved as waiting at once when its window
// passed (or the file cannot be trusted), and otherwise when it ends.
func (m *idsManager) recover(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadPending()
	if err != nil {
		m.restoreLocked(ctx, nil, "At start, the saved change could not be trusted: "+err.Error())
		return
	}
	if p == nil {
		return
	}
	left := p.Until.Sub(m.now())
	if left <= 0 || left > agentprotocol.MaxConfirmSeconds*time.Second {
		m.restoreLocked(ctx, p, "The agent restarted and the window had ended unconfirmed")
		return
	}
	m.armLocked(p.ChangeID, left)
}

// state is WeManageIt's rule files as they stand, for Core.
func (m *idsManager) state(ctx context.Context) *agentprotocol.IDSManaged {
	st := &agentprotocol.IDSManaged{}
	st.Writable, st.Message = m.writable()
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadPending()
	if p != nil {
		st.Pending = &agentprotocol.ManagedPending{ChangeID: p.ChangeID, Until: p.Until}
	} else if err != nil {
		st.Message = strings.TrimSpace(st.Message + " The saved change could not be trusted; it was or will be rolled back.")
	}
	var c idsConfirmed
	hasConf := m.files.readJSON(fwConfirmedFile, &c) == nil
	if hasConf {
		st.Confirmed = c.ChangeID
	}
	var rb agentprotocol.ManagedRollback
	if m.files.readJSON(fwRollbackFile, &rb) == nil && rb.ChangeID != "" {
		st.LastRollback = &rb
	}
	files, err := m.eng.ReadFiles()
	if err != nil {
		if st.Message == "" {
			st.Message = "Could not read WeManageIt's rule files: " + printableAgent(err.Error(), 200)
		}
		return st
	}
	st.Digest = idsrules.FilesDigest(files)
	switch {
	case p != nil && p.Digest == st.Digest:
		r := p.Applied
		st.Ruleset = &r
	case hasConf && c.Digest == st.Digest && c.Ruleset != nil:
		st.Ruleset = c.Ruleset
	default:
		st.Digest = m.observedDigest(files)
	}
	return st
}

// observedDigest is the digest Core sees for files on disk: absent, the
// files' digest when the agent applied them and they are unchanged since,
// and otherwise foreign (written or edited outside WeManageIt, or a rule
// set the agent no longer knows).
func (m *idsManager) observedDigest(files map[string]string) string {
	d := idsrules.FilesDigest(files)
	if files == nil {
		return d
	}
	var c idsConfirmed
	if m.files.readJSON(fwConfirmedFile, &c) == nil && c.Digest == d && c.Ruleset != nil && bytes.HasPrefix([]byte(files[idsrules.FileDisable]), []byte(idsrules.Header)) {
		return d
	}
	return idsrules.DigestForeign
}
