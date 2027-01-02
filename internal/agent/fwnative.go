package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/fwrules"
	"wemanageit/internal/platform"
)

// Rule sets written for an engine other than WeManageIt's own nftables
// table (fwrules/native.go). fwManager puts them through the same steps: the
// lock-out check, saving what is replaced, reading back, and the rollback
// unless Core confirms. What is read back is compared, line by line, with
// what the rule set renders to, so anything changed by hand shows.

// nativeEngine writes rule sets to one engine.
type nativeEngine interface {
	// Load replaces WeManageIt's rules in the engine; nil removes them. On
	// an error the engine is left, as far as it allows, as it was.
	Load(ctx context.Context, rs *fwrules.Ruleset) error
	// Live says how the engine stands to rs, the rule set last loaded:
	// fwrules.DigestAbsent, rs's own digest, or fwrules.DigestForeign.
	Live(ctx context.Context, rs *fwrules.Ruleset) (string, error)
}

// fwEngineFile notes which engine WeManageIt's rules are in, and which.
const fwEngineFile = "engine.json"

type fwEngineState struct {
	Engine  string           `json:"engine"`
	Ruleset *fwrules.Ruleset `json:"ruleset"`
}

// engineNow is where WeManageIt's rules are: its own table unless a rule
// set was loaded elsewhere.
func (m *fwManager) engineNow() fwEngineState {
	var s fwEngineState
	if m.readJSON(fwEngineFile, &s) != nil || s.Ruleset == nil || !slices.Contains(fwrules.NativeEngines, s.Engine) {
		return fwEngineState{}
	}
	n, err := fwrules.Normalize(*s.Ruleset)
	if err != nil || n.Engine != s.Engine {
		return fwEngineState{}
	}
	return fwEngineState{Engine: s.Engine, Ruleset: &n}
}

// load puts a rule set (nil: none) in an engine.
func (m *fwManager) load(ctx context.Context, engine string, rs *fwrules.Ruleset) error {
	if engine == "" {
		return m.eng.Load(ctx, fwrules.RenderTarget(rs))
	}
	if m.native == nil || m.native(engine) == nil {
		return fmt.Errorf("%s cannot be changed on this Server", fwrules.EngineName(engine))
	}
	before := m.engineNow()
	// Noted before it is loaded, so an agent that stops in between knows
	// where to look.
	if rs != nil {
		if err := m.writeJSON(fwEngineFile, fwEngineState{engine, rs}); err != nil {
			return err
		}
	}
	if err := m.native(engine).Load(ctx, rs); err != nil {
		if before.Engine != "" {
			_ = m.writeJSON(fwEngineFile, before)
		} else {
			_ = m.removeFile(fwEngineFile)
		}
		return err
	}
	if rs == nil {
		return m.removeFile(fwEngineFile)
	}
	return nil
}

// check is a dry run, for the engines that have one.
func (m *fwManager) check(ctx context.Context, engine string, rs *fwrules.Ruleset) error {
	if engine == "" {
		return m.eng.Check(ctx, fwrules.RenderTarget(rs))
	}
	if m.native == nil {
		return fmt.Errorf("%s cannot be changed on this Server", fwrules.EngineName(engine))
	}
	if t, ok := m.native(engine).(interface {
		Check(ctx context.Context, rs *fwrules.Ruleset) error
	}); ok && rs != nil {
		return t.Check(ctx, rs)
	}
	return nil
}

// firewallEngines are the engines this agent can write rule sets to; the
// empty one is WeManageIt's own nftables table.
func (c *Client) firewallEngines() []string {
	root, out := c.config.HostRoot, []string{}
	if c.windows() {
		if root != "" && c.windowsFirewallWhy() == "" {
			out = append(out, fwrules.Windows)
		}
		return out
	}
	if root == "" {
		return out
	}
	exists := func(p string) bool { _, err := os.Stat(root + p); return err == nil }
	if hostBinary(root, "nft") {
		out = append(out, "")
	}
	chains := hostBinary(root, "iptables-restore") && hostBinary(root, "ip6tables-restore") && hostBinary(root, "iptables-save") && hostBinary(root, "ip6tables-save")
	if conf, ok := c.hostFile("etc/ufw/ufw.conf", 64<<10); ok && chains && hostBinary(root, "ufw") && ufwEnabled(conf) {
		out = append(out, fwrules.UFW)
	}
	if hostBinary(root, "firewall-cmd") && exists("/run/firewalld.pid") && (exists("/etc/firewalld/policies") || exists("/usr/lib/firewalld/policies")) {
		out = append(out, fwrules.Firewalld)
	}
	if chains {
		out = append(out, fwrules.IPTables)
		if exists("/etc/csf/csf.conf") && !exists("/etc/csf/csf.disable") {
			out = append(out, fwrules.CSF)
		}
		if exists("/etc/apf/conf.apf") {
			out = append(out, fwrules.APF)
		}
	}
	return out
}

func ufwEnabled(conf string) bool {
	for l := range strings.SplitSeq(conf, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == "ENABLED" {
			return strings.EqualFold(strings.Trim(strings.TrimSpace(v), `"'`), "yes")
		}
	}
	return false
}

// firewallNative is the writer for an engine.
func (c *Client) firewallNative(engine string) nativeEngine {
	h := hostFirewall{root: c.config.HostRoot, start: c.osCommand}
	switch engine {
	case fwrules.UFW:
		return ufwEngine{h}
	case fwrules.Firewalld:
		return firewalldEngine{h}
	case fwrules.Windows:
		return windowsEngine{}
	case fwrules.IPTables, fwrules.CSF, fwrules.APF:
		return chainEngine{h, engine}
	}
	return nil
}

// hostFirewall runs fixed commands and edits known files on the host.
type hostFirewall struct {
	root  string
	start func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// fwNativeCommands are the only programs these engines run, with the
// arguments given to them made only of the constants below.
var fwNativeCommands = []string{"iptables", "ip6tables", "iptables-save", "ip6tables-save", "iptables-restore", "ip6tables-restore", "ufw", "firewall-cmd"}

func (h hostFirewall) run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if !slices.Contains(fwNativeCommands, name) {
		return "", fmt.Errorf("no firewall command %q", name)
	}
	argv := append([]string{name}, args...)
	if h.root != "/" && h.root != "" {
		argv = append([]string{"chroot", h.root}, argv...)
	}
	start := h.start
	if start == nil {
		start = exec.CommandContext
	}
	// UFW and firewalld load everything again, which takes a while.
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := start(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, errOut := &capped{max: firewallMaxOutput}, &capped{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return out.buf.String(), fmt.Errorf("%s: %s", name, printableAgent(strings.TrimSpace(errOut.buf.String())+" "+err.Error(), 300))
	}
	if out.cut {
		return "", errors.New(name + ": output too large")
	}
	return out.buf.String(), nil
}

// restore runs iptables-restore, again when another program holds the lock.
func (h hostFirewall) restore(ctx context.Context, v6 bool, script string, args ...string) error {
	name := "iptables-restore"
	if v6 {
		name = "ip6tables-restore"
	}
	var err error
	for range 5 {
		if _, err = h.run(ctx, script, name, append([]string{"--noflush"}, args...)...); err == nil || !strings.Contains(err.Error(), "xtables lock") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return err
}

const maxFirewallFile = 4 << 20

// read reads a file on the host, without leaving the host's root through a
// link; missing is "" and false.
func (h hostFirewall) read(name string) (string, bool, error) {
	root, err := os.OpenRoot(h.root)
	if err != nil {
		return "", false, err
	}
	defer root.Close()
	f, err := root.Open(strings.TrimPrefix(name, "/"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFirewallFile+1))
	if err == nil && len(b) > maxFirewallFile {
		err = errors.New(name + " is too large")
	}
	return string(b), err == nil, err
}

// write replaces a file on the host at once (a new file renamed over it),
// keeping its owner and mode; a new one gets mode.
func (h hostFirewall) write(name, text string, mode fs.FileMode) error {
	root, err := os.OpenRoot(h.root)
	if err != nil {
		return err
	}
	defer root.Close()
	rel := strings.TrimPrefix(name, "/")
	if err := root.MkdirAll(path.Dir(rel), 0o755); err != nil {
		return err
	}
	st, err := root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		st = nil
	case err != nil:
		return err
	case !st.Mode().IsRegular():
		return errors.New(name + " is not a plain file")
	default:
		mode = st.Mode().Perm() | mode&0o100
	}
	tmp := path.Join(path.Dir(rel), ".wmi-"+path.Base(rel)+".new")
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			_ = root.Remove(tmp)
		}
	}()
	if _, err = f.WriteString(text); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if st != nil {
		if err = keepOwner(f, st); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = root.Rename(tmp, rel); err != nil {
		return err
	}
	done = true
	return nil
}

func (h hostFirewall) remove(name string) error {
	root, err := os.OpenRoot(h.root)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Remove(strings.TrimPrefix(name, "/")); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// put writes files, "" removing one, and puts back the ones already
// written when one fails. It returns how to undo it all.
func (h hostFirewall) put(files []hostFileText) (undo func() error, err error) {
	var old []hostFileText
	undo = func() error {
		var first error
		for _, f := range slices.Backward(old) {
			var err error
			if f.missing {
				err = h.remove(f.name)
			} else {
				err = h.write(f.name, f.text, f.mode)
			}
			if first == nil {
				first = err
			}
		}
		return first
	}
	for _, f := range files {
		text, ok, err := h.read(f.name)
		if err != nil {
			_ = undo()
			return undo, err
		}
		old = append(old, hostFileText{name: f.name, text: text, missing: !ok, mode: f.mode})
		if f.missing {
			err = h.remove(f.name)
		} else if !ok || text != f.text || f.mode&0o100 != 0 {
			err = h.write(f.name, f.text, f.mode)
		}
		if err != nil {
			_ = undo()
			return undo, err
		}
	}
	return undo, nil
}

type hostFileText struct {
	name, text string
	mode       fs.FileMode
	missing    bool
}

// chainEngine keeps the rules in WeManageIt's iptables chains, and for CSF
// and APF in a hook of theirs too, since they clear every chain when they
// load their rules again.
type chainEngine struct {
	h      hostFirewall
	engine string
}

func iptables(v6 bool) string {
	if v6 {
		return "ip6tables"
	}
	return "iptables"
}

func (e chainEngine) Check(ctx context.Context, rs *fwrules.Ruleset) error {
	for _, v6 := range []bool{false, true} {
		if err := e.h.restore(ctx, v6, fwrules.ChainScript(*rs, v6), "--test"); err != nil {
			return err
		}
	}
	return nil
}

// allJumps are the jumps WeManageIt may ever have written.
var allJumps = [][2]string{{"INPUT", fwrules.ChainIn}, {"OUTPUT", fwrules.ChainOut}, {fwrules.DockerUser, fwrules.ChainDocker}}

func (e chainEngine) Load(ctx context.Context, rs *fwrules.Ruleset) error {
	files, err := e.files(rs)
	if err != nil {
		return err
	}
	undo, err := e.h.put(files)
	if err != nil {
		return err
	}
	for _, v6 := range []bool{false, true} {
		if err := e.loadFamily(ctx, rs, v6); err != nil {
			_ = undo()
			return err
		}
	}
	return nil
}

func (e chainEngine) loadFamily(ctx context.Context, rs *fwrules.Ruleset, v6 bool) error {
	saved, err := e.h.run(ctx, "", iptables(v6)+"-save", "-t", "filter")
	if err != nil {
		return err
	}
	has := func(line string) bool {
		return slices.Contains(strings.Split(saved, "\n"), line)
	}
	chain := func(name string) bool { return strings.Contains(saved, "\n:"+name+" ") }
	var want [][2]string
	if rs != nil {
		want = fwrules.Jumps(*rs)
		if slices.Contains(want, allJumps[2]) && !chain(fwrules.DockerUser) {
			if !v6 {
				return errors.New("Docker has no " + fwrules.DockerUser + " chain on this Server, so the ports it publishes cannot be filtered with iptables")
			}
			// Docker without IPv6: there is nothing to filter.
			want = want[:2]
		}
		if err := e.h.restore(ctx, v6, fwrules.ChainScript(*rs, v6)); err != nil {
			return err
		}
	}
	for _, j := range allJumps {
		line := "-A " + j[0] + " -j " + j[1]
		switch wanted := slices.Contains(want, j); {
		case wanted && !has(line):
			if _, err := e.h.run(ctx, "", iptables(v6), "-I", j[0], "1", "-j", j[1]); err != nil {
				return err
			}
		case !wanted && has(line):
			if _, err := e.h.run(ctx, "", iptables(v6), "-D", j[0], "-j", j[1]); err != nil {
				return err
			}
		}
		if !wantedChain(rs, j[1]) && chain(j[1]) {
			for _, op := range []string{"-F", "-X"} {
				if _, err := e.h.run(ctx, "", iptables(v6), op, j[1]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func wantedChain(rs *fwrules.Ruleset, chain string) bool {
	return rs != nil && slices.ContainsFunc(fwrules.Jumps(*rs), func(j [2]string) bool { return j[1] == chain })
}

func (e chainEngine) Live(ctx context.Context, rs *fwrules.Ruleset) (string, error) {
	found, same := false, true
	for _, v6 := range []bool{false, true} {
		saved, err := e.h.run(ctx, "", iptables(v6)+"-save", "-t", "filter")
		if err != nil {
			return "", err
		}
		var live, jumps []string
		docker := false
		for l := range strings.SplitSeq(saved, "\n") {
			switch {
			case strings.HasPrefix(l, ":"+fwrules.DockerUser+" "):
				docker = true
			case strings.HasPrefix(l, "-A WMI-"):
				live = append(live, bare(l))
			case strings.HasPrefix(l, "-A ") && strings.Contains(l, " -j WMI-"):
				jumps = append(jumps, l)
			}
			found = found || strings.HasPrefix(l, ":WMI-") || strings.HasPrefix(l, "-A WMI-")
		}
		if rs == nil {
			continue
		}
		var want []string
		for _, l := range fwrules.ChainLines(*rs, v6) {
			want = append(want, bare(l))
		}
		// Chains are listed in an order of the kernel's: compare each on its
		// own by a stable sort on its name.
		byChain := func(a, b string) int { return strings.Compare(strings.Fields(a)[1], strings.Fields(b)[1]) }
		slices.SortStableFunc(live, byChain)
		slices.SortStableFunc(want, byChain)
		same = same && slices.Equal(live, want)
		for _, j := range fwrules.Jumps(*rs) {
			if j[0] == fwrules.DockerUser && !docker {
				continue
			}
			same = same && slices.Contains(jumps, "-A "+j[0]+" -j "+j[1])
		}
	}
	switch {
	case !found:
		if e.engine != fwrules.IPTables {
			// The engine was started again without loading its hook.
			if _, ok, err := e.h.read(fwrules.ChainRules4); err != nil || ok {
				return fwrules.DigestForeign, err
			}
		}
		return fwrules.DigestAbsent, nil
	case rs == nil || !same:
		return fwrules.DigestForeign, nil
	}
	files, err := e.files(rs)
	if err != nil {
		return fwrules.DigestForeign, nil
	}
	for _, f := range files {
		if text, ok, err := e.h.read(f.name); err != nil || !ok || text != f.text {
			return fwrules.DigestForeign, err
		}
	}
	return fwrules.Digest(rs), nil
}

// bare leaves out the quotes, which some versions print and others do not.
func bare(line string) string { return strings.ReplaceAll(line, `"`, "") }

// files are what CSF or APF need to load the chains again by themselves.
func (e chainEngine) files(rs *fwrules.Ruleset) ([]hostFileText, error) {
	if e.engine == fwrules.IPTables {
		return nil, nil
	}
	hook, err := e.hook()
	if err != nil {
		return nil, err
	}
	text, ok, err := e.h.read(hook)
	if err != nil {
		return nil, err
	}
	if !ok {
		text = "#!/bin/sh\n"
	}
	block := ""
	if rs != nil {
		block = hookBlock(*rs)
	}
	next, err := fwrules.ReplaceBlock(text, block, func(t string) (int, error) { return len(t), nil })
	if err != nil {
		return nil, errors.New(hook + ": " + err.Error())
	}
	out := []hostFileText{{name: hook, text: next, mode: 0o700, missing: !ok && rs == nil}}
	for _, f := range []struct {
		name string
		v6   bool
	}{{fwrules.ChainRules4, false}, {fwrules.ChainRules6, true}} {
		t := hostFileText{name: f.name, mode: 0o600, missing: rs == nil}
		if rs != nil {
			t.text = fwrules.ChainScript(*rs, f.v6)
		}
		out = append(out, t)
	}
	return out, nil
}

// hook is the script CSF or APF runs after it has loaded its own rules.
func (e chainEngine) hook() (string, error) {
	if e.engine == fwrules.CSF {
		// CSF runs only the first of the two when both are there.
		const first = "/usr/local/csf/bin/csfpost.sh"
		if _, ok, err := e.h.read(first); err != nil || ok {
			return first, err
		}
		return "/etc/csf/csfpost.sh", nil
	}
	const post = "/etc/apf/hook_post.sh"
	text, ok, err := e.h.read(post)
	if err != nil {
		return "", err
	}
	if !ok {
		return "/etc/apf/postroute.rules", nil // before APF 2
	}
	// APF runs the hook only when it is executable, and ships it switched
	// off: switching it on must not switch on somebody else's lines.
	if st, err := os.Stat(e.h.root + post); err == nil && st.Mode()&0o100 == 0 {
		rest, err := fwrules.ReplaceBlock(text, "", nil)
		if err != nil {
			return "", err
		}
		for l := range strings.SplitSeq(rest, "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
				return "", errors.New(post + " has commands but is switched off (not executable); switch it on or empty it first")
			}
		}
	}
	return post, nil
}

// hookBlock loads the chains and their jumps, in a subshell so nothing it
// sets reaches the script around it.
func hookBlock(rs fwrules.Ruleset) string {
	var b strings.Builder
	b.WriteString(fwrules.BlockBegin + "\n(\nPATH=/usr/sbin:/sbin:/usr/bin:/bin:/usr/local/sbin\n")
	for _, f := range [][2]string{{"iptables", fwrules.ChainRules4}, {"ip6tables", fwrules.ChainRules6}} {
		b.WriteString(f[0] + "-restore --noflush < " + f[1] + "\n")
		for _, j := range fwrules.Jumps(rs) {
			b.WriteString(f[0] + " -C " + j[0] + " -j " + j[1] + " 2>/dev/null || " + f[0] + " -I " + j[0] + " 1 -j " + j[1] + " 2>/dev/null\n")
		}
	}
	b.WriteString(")\n" + fwrules.BlockEnd + "\n")
	return b.String()
}

// ufwEngine keeps the rules in marked lines of before.rules and
// before6.rules.
type ufwEngine struct{ h hostFirewall }

func (e ufwEngine) files(rs *fwrules.Ruleset) ([]hostFileText, error) {
	var out []hostFileText
	for _, f := range []struct {
		name string
		v6   bool
	}{{fwrules.UFWBefore, false}, {fwrules.UFWBefore6, true}} {
		text, ok, err := e.h.read(f.name)
		if err != nil || !ok {
			return nil, errors.New("could not read " + f.name)
		}
		block := ""
		if rs != nil {
			block = fwrules.UFWBlock(*rs, f.v6)
		}
		next, err := fwrules.ReplaceBlock(text, block, fwrules.UFWInsertAt)
		if err != nil {
			return nil, errors.New(f.name + ": " + err.Error())
		}
		out = append(out, hostFileText{name: f.name, text: next, mode: 0o640})
	}
	return out, nil
}

func (e ufwEngine) Load(ctx context.Context, rs *fwrules.Ruleset) error {
	files, err := e.files(rs)
	if err != nil {
		return err
	}
	undo, err := e.h.put(files)
	if err != nil {
		return err
	}
	_, err = e.h.run(ctx, "", "ufw", "reload")
	if err == nil && rs != nil {
		var got string
		if got, err = e.Live(ctx, rs); err == nil && got != fwrules.Digest(rs) {
			err = errors.New("UFW did not load the rules")
		}
	}
	if err != nil {
		if uerr := undo(); uerr == nil {
			_, _ = e.h.run(context.WithoutCancel(ctx), "", "ufw", "reload")
		}
	}
	return err
}

func (e ufwEngine) Live(ctx context.Context, rs *fwrules.Ruleset) (string, error) {
	absent := 0
	for _, f := range []struct {
		name string
		v6   bool
	}{{fwrules.UFWBefore, false}, {fwrules.UFWBefore6, true}} {
		text, _, err := e.h.read(f.name)
		if err != nil {
			return "", err
		}
		block := fwrules.Block(text)
		if block == "" {
			absent++
			continue
		}
		if rs == nil || block != fwrules.UFWBlock(*rs, f.v6) {
			return fwrules.DigestForeign, nil
		}
		saved, err := e.h.run(ctx, "", iptables(f.v6)+"-save", "-t", "filter")
		if err != nil {
			return "", err
		}
		live := strings.Split(bare(saved), "\n")
		for l := range strings.SplitSeq(bare(block), "\n") {
			if strings.HasPrefix(l, "-A ") && !slices.Contains(live, l) {
				return fwrules.DigestForeign, nil
			}
		}
	}
	switch {
	case absent == 2:
		return fwrules.DigestAbsent, nil
	case absent == 1:
		return fwrules.DigestForeign, nil
	}
	return fwrules.Digest(rs), nil
}

// firewalldEngine keeps the rules in two policies of WeManageIt's own.
type firewalldEngine struct{ h hostFirewall }

func (e firewalldEngine) Load(ctx context.Context, rs *fwrules.Ruleset) error {
	files := []hostFileText{{name: fwrules.FirewalldIn, mode: 0o644, missing: rs == nil}, {name: fwrules.FirewalldOut, mode: 0o644, missing: rs == nil}}
	if rs != nil {
		files[0].text, files[1].text = fwrules.FirewalldPolicy(*rs, fwrules.In), fwrules.FirewalldPolicy(*rs, fwrules.Out)
	}
	undo, err := e.h.put(files)
	if err != nil {
		return err
	}
	if _, err = e.h.run(ctx, "", "firewall-cmd", "--check-config"); err == nil {
		_, err = e.h.run(ctx, "", "firewall-cmd", "--reload")
	}
	if err == nil && rs != nil {
		var got string
		if got, err = e.Live(ctx, rs); err == nil && got != fwrules.Digest(rs) {
			err = errors.New("firewalld did not load the policies")
		}
	}
	if err != nil {
		if uerr := undo(); uerr == nil {
			_, _ = e.h.run(context.WithoutCancel(ctx), "", "firewall-cmd", "--reload")
		}
	}
	return err
}

func (e firewalldEngine) Live(ctx context.Context, rs *fwrules.Ruleset) (string, error) {
	present := 0
	for _, f := range [][2]string{{fwrules.FirewalldIn, fwrules.In}, {fwrules.FirewalldOut, fwrules.Out}} {
		text, ok, err := e.h.read(f[0])
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		present++
		if rs == nil || text != fwrules.FirewalldPolicy(*rs, f[1]) {
			return fwrules.DigestForeign, nil
		}
	}
	switch present {
	case 0:
		return fwrules.DigestAbsent, nil
	case 1:
		return fwrules.DigestForeign, nil
	}
	active, err := e.h.run(ctx, "", "firewall-cmd", "--get-policies")
	if err != nil {
		return "", err
	}
	for _, name := range []string{"wmi-managed-in", "wmi-managed-out"} {
		if !slices.Contains(strings.Fields(active), name) {
			return fwrules.DigestForeign, nil
		}
	}
	return fwrules.Digest(rs), nil
}
