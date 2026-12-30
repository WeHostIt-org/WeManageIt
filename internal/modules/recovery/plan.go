package recovery

import (
	"errors"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/secretscan"
)

// Definition is a recovery plan: stages run in order; the steps of a stage
// may run side by side (RO3) unless one waits for another. Variables are
// plain values steps use as {{vars.name}}; environments override them.
// Secrets never go in a plan: steps pick a Credential by its ID.
//
// A plan holds references, never rights. Checks when it is built and
// published only decide what goes in it; the run phase (RO3) must check
// every reference again as the person who runs the plan, at run time,
// before each step, and refuse a step they may not use.
type Definition struct {
	Variables    []Variable    `json:"variables" yaml:"variables"`
	Environments []Environment `json:"environments" yaml:"environments"`
	Stages       []Stage       `json:"stages" yaml:"stages"`
	// ParallelRuns lets the plan run more than once at a time; by default
	// a plan has at most one active run.
	ParallelRuns bool `json:"parallelRuns,omitempty" yaml:"parallelRuns,omitempty"`
	// Docs are the plan's documentation: pages of the Docs workspace
	// (#docs/space/path) or https pages, shown with the plan, its runs and
	// the quarterly report.
	Docs []DocLink `json:"docs,omitempty" yaml:"docs,omitempty"`
}

// DocLink is one page of a plan's documentation.
type DocLink struct {
	Title string `json:"title" yaml:"title"`
	Link  string `json:"link" yaml:"link"`
}

// maxDocs bounds a plan's documentation links.
const maxDocs = 10

// docLinkPattern is a Docs workspace page or an https page.
var docLinkPattern = regexp.MustCompile(`^(#docs/[A-Za-z0-9._~-]{1,100}/[^\s<>]{1,400}|https://[^\s<>]{1,490})$`)

// Variable is one plan variable and its default value.
type Variable struct {
	Name        string `json:"name" yaml:"name"`
	Value       string `json:"value" yaml:"value"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// Environment overrides variables, for running the plan in another place
// (a drill target, a second site).
type Environment struct {
	Name   string            `json:"name" yaml:"name"`
	Values map[string]string `json:"values" yaml:"values"`
}

// Stage is a group of steps.
type Stage struct {
	ID    string `json:"id" yaml:"id"`
	Name  string `json:"name" yaml:"name"`
	Steps []Step `json:"steps" yaml:"steps"`
	// Owner is the person (by user name) answerable for the stage; its
	// steps without an owner of their own have this one.
	Owner string `json:"owner,omitempty" yaml:"owner,omitempty"`
	// Rollback marks a stage that runs only when someone chooses to roll
	// back a failed or cancelled run. Rollback stages come last.
	Rollback bool `json:"rollback,omitempty" yaml:"rollback,omitempty"`
}

// Step is one step of a plan. Which fields it uses depends on its type
// (StepTypes); the others stay empty.
type Step struct {
	// ID is stable across versions, so diffs and runs line up.
	ID    string `json:"id" yaml:"id"`
	Type  string `json:"type" yaml:"type"`
	Title string `json:"title" yaml:"title"`
	// Service is the service the step recovers or checks (a Recovery
	// service key).
	Service string `json:"service,omitempty" yaml:"service,omitempty"`
	// Target is the Server the step acts on.
	Target string `json:"target,omitempty" yaml:"target,omitempty"`
	// Item is the Action, Procedure, Flow or Runbook the step runs.
	Item string `json:"item,omitempty" yaml:"item,omitempty"`
	// Backup is the backup policy a restore step restores from.
	Backup string `json:"backup,omitempty" yaml:"backup,omitempty"`
	// Credential is the Credential the step uses, by ID: never its value.
	Credential string `json:"credential,omitempty" yaml:"credential,omitempty"`
	// Arguments are the inputs of the Action, Procedure or Flow; they may
	// use {{vars.name}}.
	Arguments map[string]string `json:"arguments,omitempty" yaml:"arguments,omitempty"`
	// Instructions are for the person working through the step
	// (Markdown); they may use {{vars.name}}.
	Instructions string `json:"instructions,omitempty" yaml:"instructions,omitempty"`
	// Minutes is how long a wait step waits.
	Minutes int `json:"minutes,omitempty" yaml:"minutes,omitempty"`
	// TimeoutMinutes is how long the step may take when the plan runs.
	TimeoutMinutes int `json:"timeoutMinutes,omitempty" yaml:"timeoutMinutes,omitempty"`
	// DependsOn are the steps this one waits for.
	DependsOn []string `json:"dependsOn,omitempty" yaml:"dependsOn,omitempty"`
	Optional  bool     `json:"optional,omitempty" yaml:"optional,omitempty"`
	// Owner is the person (by user name) who does a manual step and is
	// told when a step needs them; empty takes the stage's owner.
	Owner string `json:"owner,omitempty" yaml:"owner,omitempty"`
	// Retries is how many more times a failed step is tried (0 to 5), for
	// step types whose failure is known (StepRetries).
	Retries int `json:"retries,omitempty" yaml:"retries,omitempty"`
	// When decides whether the step runs once what it waits for is done:
	// empty (they all succeeded), always, failed (one of them failed) or a
	// variable test such as vars.site == b.
	When string `json:"when,omitempty" yaml:"when,omitempty"`
	// RestoreMode is how a restore step restores: alongside (the default,
	// next to the original) or replace (over the original, destructive).
	RestoreMode string `json:"restoreMode,omitempty" yaml:"restoreMode,omitempty"`
	// Destructive marks a step that overwrites or removes something; it
	// needs typed confirmation and a recent sign-in to run, and Replaces
	// says what it replaces.
	Destructive bool   `json:"destructive,omitempty" yaml:"destructive,omitempty"`
	Replaces    string `json:"replaces,omitempty" yaml:"replaces,omitempty"`
	// Provider is the DNS or route provider a cutover or maintenance step
	// works through: a plugin connection, <plugin>|<connection>.
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	// Records are the exact records a cutover step changes, with the value
	// each gets, or those a maintenance step puts a maintenance page in
	// front of. Nothing else at the provider is touched.
	Records []RecordChange `json:"records,omitempty" yaml:"records,omitempty"`
	// Maintenance is on (show the maintenance page) or off for a
	// maintenance step.
	Maintenance string `json:"maintenance,omitempty" yaml:"maintenance,omitempty"`
	// Probe is what a verify step verifies: proxmox-backup (restores a
	// Proxmox guest's newest backup to a temporary guest, checks it and
	// removes it) or a database integrity probe (sqlite, postgres-dump,
	// mysql-dump or postgres-data) on the database at Path in a restore
	// test of the step's backup policy.
	Probe string `json:"probe,omitempty" yaml:"probe,omitempty"`
	Path  string `json:"path,omitempty" yaml:"path,omitempty"`
	// Cluster and VMID name the Proxmox cluster and guest whose backup a
	// proxmox-backup verify step restores.
	Cluster string `json:"cluster,omitempty" yaml:"cluster,omitempty"`
	VMID    int    `json:"vmid,omitempty" yaml:"vmid,omitempty"`
	// Monitor is the uptime monitor a check step runs once: the step
	// passes when the monitor's check does, and keeps its picture (a real
	// browser or browser journey) as evidence.
	Monitor string `json:"monitor,omitempty" yaml:"monitor,omitempty"`
}

// ProbeProxmox is a verify step that restores a Proxmox guest backup
// (from a Proxmox Backup Server datastore or any backup storage).
const ProbeProxmox = "proxmox-backup"

// Probes are what a verify step may verify.
var Probes = append([]string{ProbeProxmox}, agentprotocol.ProbeEngines...)

// RestoresBackup reports whether a step restores one of its backup
// policy's snapshots (chosen when the run starts): a restore step, or a
// verify step's database probe, which runs on a restore test.
func (s Step) RestoresBackup() bool {
	return s.Type == StepRestore || s.Type == StepVerify && s.Probe != ProbeProxmox && s.Probe != ""
}

// RecordChange is one record a cutover changes: which (its zone and ID at
// the provider, with its type and name for people) and its new value. The
// value it holds now is read when a run starts, shown, and saved so the
// cutover can be put back.
type RecordChange struct {
	Zone     string `json:"zone" yaml:"zone"`
	ZoneName string `json:"zoneName,omitempty" yaml:"zoneName,omitempty"`
	ID       string `json:"id" yaml:"id"`
	Type     string `json:"type" yaml:"type"`
	Name     string `json:"name" yaml:"name"`
	// To is the new value; it may use {{vars.name}}. Empty in a
	// maintenance step.
	To string `json:"to,omitempty" yaml:"to,omitempty"`
	// TTL is the new TTL in seconds; 0 keeps the record's own.
	TTL int `json:"ttl,omitempty" yaml:"ttl,omitempty"`
}

// Step types.
const (
	StepManual    = "manual"
	StepAction    = "action"
	StepProcedure = "procedure"
	StepFlow      = "flow"
	StepRunbook   = "runbook"
	StepRestore   = "restore"
	StepCheck     = "check"
	StepWait      = "wait"
	// StepApproval waits for an Approval; StepNotify sends a notification.
	StepApproval = "approval"
	StepNotify   = "notify"
	// StepCutover switches DNS records or routes; StepMaintenance shows or
	// takes away a maintenance page (RO5).
	StepCutover     = "cutover"
	StepMaintenance = "maintenance"
	// StepVerify verifies a backup restores: a Proxmox guest backup, or a
	// database in a restore test (RO4).
	StepVerify = "verify"
)

// StepTypes are the step types a plan may use; any other is refused.
var StepTypes = []string{StepManual, StepAction, StepProcedure, StepFlow, StepRunbook, StepRestore, StepCheck, StepWait, StepApproval, StepNotify, StepCutover, StepMaintenance, StepVerify}

// Cutover reports a cutover or maintenance step: it changes where
// production traffic goes.
func (s Step) Cutover() bool { return s.Type == StepCutover || s.Type == StepMaintenance }

// Restore modes.
const (
	RestoreAlongside = "alongside"
	RestoreReplace   = "replace"
)

// retryable are the step types whose failure is known, so trying again
// repeats nothing that succeeded.
var retryable = map[string]bool{StepAction: true, StepProcedure: true, StepFlow: true, StepRestore: true, StepCheck: true, StepNotify: true, StepVerify: true}

// mayBeDestructive are the step types an author may mark destructive;
// a restore that replaces the original always is.
var mayBeDestructive = map[string]bool{StepAction: true, StepProcedure: true, StepFlow: true, StepRunbook: true, StepManual: true}

// IsDestructive reports whether a step overwrites or removes something.
func (s Step) IsDestructive() bool {
	return s.Destructive || s.Type == StepRestore && s.RestoreMode == RestoreReplace || s.Cutover()
}

// fields says which reference fields each step type takes: a field not
// listed must be empty.
var fields = map[string][]string{
	StepManual:    {"service", "target"},
	StepAction:    {"service", "target", "item", "credential", "arguments"},
	StepProcedure: {"service", "target", "item", "credential", "arguments"},
	StepFlow:      {"service", "target", "item", "credential", "arguments"},
	StepRunbook:   {"service", "target", "item"},
	StepRestore:   {"service", "target", "backup", "credential"},
	StepCheck:     {"service", "target", "monitor"},
	StepWait:      {},
	StepApproval:  {"service", "target"},
	StepNotify:    {"service", "target"},
	// Cutover and maintenance steps take a provider and records; Server
	// targets do not apply.
	StepCutover:     {"service", "provider", "records"},
	StepMaintenance: {"service", "provider", "records"},
	// A verify step takes a probe; a database probe also a backup policy,
	// the Server its restore test runs on and the database's path, a
	// Proxmox probe the cluster and guest.
	StepVerify: {"service", "target", "backup", "probe", "path", "cluster", "vmid"},
}

// Limits of one plan.
const (
	maxStages       = 50
	maxSteps        = 300
	maxVariables    = 100
	maxEnvironments = 20
	maxArguments    = 50
	maxDepends      = 50
)

var (
	idPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	varPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,39}$`)
	varUse     = regexp.MustCompile(`\{\{\s*vars\.([A-Za-z0-9_]+)\s*\}\}`)
	uuidLike   = regexp.MustCompile(`^[0-9a-fA-F-]{1,64}$`)
	// ownerPattern is a user name.
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,100}$`)
	// whenTest is a step condition on a variable.
	whenTest = regexp.MustCompile(`^vars\.([A-Za-z_][A-Za-z0-9_]{0,39})\s*(==|!=)\s*(.{0,200})$`)
)

// condition is a parsed When.
type condition struct {
	Kind          string // "", always, failed, test
	Var, Op, Want string
}

func parseWhen(w string) (condition, bool) {
	switch w = strings.TrimSpace(w); w {
	case "":
		return condition{}, true
	case "always", "failed":
		return condition{Kind: w}, true
	}
	m := whenTest.FindStringSubmatch(w)
	if m == nil {
		return condition{}, false
	}
	return condition{Kind: "test", Var: strings.ToLower(m[1]), Op: m[2], Want: strings.TrimSpace(m[3])}, true
}

// holds reports whether a variable test holds for the run's values.
func (c condition) holds(values map[string]string) bool {
	got := strings.TrimSpace(values[c.Var])
	if c.Op == "==" {
		return got == c.Want
	}
	return got != c.Want
}

// Ref is a reference a plan holds to something outside it.
type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (r Ref) key() string { return r.Kind + ":" + r.ID }

// refsOf lists a step's references.
func refsOf(s Step) []Ref {
	out := []Ref{}
	if s.Service != "" {
		out = append(out, Ref{"service", s.Service})
	}
	if s.Target != "" {
		out = append(out, Ref{"server", s.Target})
	}
	if s.Item != "" {
		kind := s.Type
		if kind == StepRunbook {
			kind = "runbook"
		}
		out = append(out, Ref{kind, s.Item})
	}
	if s.Backup != "" {
		out = append(out, Ref{"backup-policy", s.Backup})
	}
	if s.Credential != "" {
		out = append(out, Ref{"credential", s.Credential})
	}
	if s.Provider != "" {
		out = append(out, Ref{"cutover-provider", s.Provider})
	}
	if s.Cluster != "" {
		out = append(out, Ref{"proxmox-cluster", s.Cluster})
	}
	if s.Monitor != "" {
		out = append(out, Ref{"uptime-monitor", s.Monitor})
	}
	return out
}

// refs lists every reference of a definition, each once.
func (d Definition) refs() []Ref {
	seen := map[string]bool{}
	out := []Ref{}
	for _, st := range d.Stages {
		for _, s := range st.Steps {
			for _, r := range refsOf(s) {
				if !seen[r.key()] {
					seen[r.key()] = true
					out = append(out, r)
				}
			}
		}
	}
	return out
}

// steps lists every step with its stage index, in order.
func (d Definition) steps() []placed {
	out := []placed{}
	for i, st := range d.Stages {
		for j, s := range st.Steps {
			out = append(out, placed{Stage: i, Index: j, Step: s})
		}
	}
	return out
}

type placed struct {
	Stage, Index int
	Step         Step
}

// errPlan is a definition that breaks a rule; its text says which.
type errPlan struct{ msg string }

func (e errPlan) Error() string { return e.msg }

func planErr(format string, args ...any) error { return errPlan{fmt.Sprintf(format, args...)} }

// secretLike reports a value that looks like a secret. It finds what the
// secret scan knows: tokens and keys by their shape (cloud, Git, chat,
// payment and API keys, JWTs, private keys), long random-looking strings,
// passwords in URLs and command lines, and values given under a secret's
// name (password=, token:, api_key=). It cannot catch a password that
// looks like an ordinary word and is given under a harmless name.
func secretLike(v string) bool { return v != "" && len(secretscan.Find(v)) > 0 }

// secretNamed also checks a value under its name, so password with the
// value Winter2026 reads as password=Winter2026.
func secretNamed(name, v string) bool {
	return secretLike(v) || v != "" && secretLike(name+"="+v)
}

// fill gives a decoded definition empty lists where it has none.
func (d *Definition) fill() {
	if d.Variables == nil {
		d.Variables = []Variable{}
	}
	if d.Environments == nil {
		d.Environments = []Environment{}
	}
	if d.Stages == nil {
		d.Stages = []Stage{}
	}
	for i := range d.Environments {
		if d.Environments[i].Values == nil {
			d.Environments[i].Values = map[string]string{}
		}
	}
	for i := range d.Stages {
		if d.Stages[i].Steps == nil {
			d.Stages[i].Steps = []Step{}
		}
	}
}

// normalize trims a definition and checks its shape: types, fields, sizes,
// IDs, dependencies and that no value looks like a secret. It never looks
// anything up; references are checked against what exists and what the
// person may use elsewhere.
func normalize(d *Definition) error {
	d.fill()
	if len(d.Stages) > maxStages {
		return planErr("A plan has at most %d stages", maxStages)
	}
	if len(d.Variables) > maxVariables {
		return planErr("A plan has at most %d variables", maxVariables)
	}
	if len(d.Environments) > maxEnvironments {
		return planErr("A plan has at most %d environments", maxEnvironments)
	}
	if len(d.Docs) > maxDocs {
		return planErr("A plan links at most %d documentation pages", maxDocs)
	}
	for i := range d.Docs {
		x := &d.Docs[i]
		x.Title, x.Link = strings.TrimSpace(x.Title), strings.TrimSpace(x.Link)
		switch {
		case x.Title == "" || len(x.Title) > 120:
			return planErr("Each documentation link has a title of up to 120 characters")
		case !docLinkPattern.MatchString(x.Link):
			return planErr("Documentation link %s is a Docs page (#docs/space/page) or an https address", x.Title)
		case secretLike(x.Link) || secretLike(x.Title):
			return planErr("Documentation link %s holds what looks like a secret", x.Title)
		}
	}
	vars := map[string]bool{}
	for i := range d.Variables {
		v := &d.Variables[i]
		v.Name, v.Description = strings.TrimSpace(v.Name), strings.TrimSpace(v.Description)
		switch {
		case !varPattern.MatchString(v.Name):
			return planErr("Variable names start with a letter or _ and use letters, digits and _, up to 40 characters")
		case vars[strings.ToLower(v.Name)]:
			return planErr("Variable %s is listed twice", v.Name)
		case len(v.Value) > 2000 || len(v.Description) > 500:
			return planErr("A variable's value is up to 2000 characters and its description up to 500")
		case secretNamed(v.Name, v.Value):
			return planErr("Variable %s looks like a secret: keep secrets in a Credential and pick it in the step", v.Name)
		case secretLike(v.Description):
			return planErr("The description of variable %s holds what looks like a secret", v.Name)
		}
		vars[strings.ToLower(v.Name)] = true
	}
	envs := map[string]bool{}
	for i := range d.Environments {
		e := &d.Environments[i]
		e.Name = strings.TrimSpace(e.Name)
		if e.Values == nil {
			e.Values = map[string]string{}
		}
		switch {
		case e.Name == "" || len(e.Name) > 60:
			return planErr("An environment needs a name of up to 60 characters")
		case envs[strings.ToLower(e.Name)]:
			return planErr("Environment %s is listed twice", e.Name)
		case secretLike(e.Name):
			return planErr("An environment name holds what looks like a secret")
		case len(e.Values) > maxVariables:
			return planErr("Environment %s overrides too many variables", e.Name)
		}
		envs[strings.ToLower(e.Name)] = true
		keys := map[string]bool{}
		for k, v := range e.Values {
			if !vars[strings.ToLower(k)] {
				return planErr("Environment %s overrides %s, which is not a variable of the plan", e.Name, k)
			}
			if keys[strings.ToLower(k)] {
				return planErr("Environment %s overrides %s twice", e.Name, k)
			}
			keys[strings.ToLower(k)] = true
			if len(v) > 2000 {
				return planErr("A variable's value is up to 2000 characters")
			}
			if secretNamed(k, v) {
				return planErr("Environment %s gives %s a value that looks like a secret: keep secrets in a Credential", e.Name, k)
			}
		}
	}
	ids := map[string]bool{}
	stageOf := map[string]int{}
	total := 0
	for i := range d.Stages {
		st := &d.Stages[i]
		st.ID, st.Name = strings.TrimSpace(st.ID), strings.TrimSpace(st.Name)
		if st.Steps == nil {
			st.Steps = []Step{}
		}
		switch {
		case !idPattern.MatchString(st.ID):
			return planErr("Stage IDs use lower-case letters, digits and -, up to 40 characters")
		case ids[st.ID]:
			return planErr("ID %s is used twice", st.ID)
		case st.Name == "" || len(st.Name) > 120:
			return planErr("Each stage needs a name of up to 120 characters")
		case secretLike(st.Name):
			return planErr("A stage name holds what looks like a secret")
		case st.Owner != "" && !ownerPattern.MatchString(strings.TrimSpace(st.Owner)):
			return planErr("Stage %s: the owner is a user name of up to 100 characters", st.Name)
		case !st.Rollback && i > 0 && d.Stages[i-1].Rollback:
			return planErr("Rollback stages come after every other stage")
		}
		st.Owner = strings.TrimSpace(st.Owner)
		ids[st.ID] = true
		total += len(st.Steps)
		if total > maxSteps {
			return planErr("A plan has at most %d steps", maxSteps)
		}
		for j := range st.Steps {
			s := &st.Steps[j]
			if err := normalizeStep(s); err != nil {
				return err
			}
			if ids[s.ID] {
				return planErr("ID %s is used twice", s.ID)
			}
			if c, _ := parseWhen(s.When); c.Kind == "test" && !vars[c.Var] {
				return planErr("Step %s: its condition tests %s, which is not a variable of the plan", s.Title, c.Var)
			}
			ids[s.ID] = true
			stageOf[s.ID] = i
		}
	}
	// Dependencies: known steps, never later stages, no cycles, and a
	// rollback step waits only for rollback steps.
	for i, st := range d.Stages {
		for _, s := range st.Steps {
			for _, dep := range s.DependsOn {
				at, ok := stageOf[dep]
				switch {
				case dep == s.ID:
					return planErr("Step %s waits for itself", s.Title)
				case !ok:
					return planErr("Step %s waits for a step that is not in the plan", s.Title)
				case at > i:
					return planErr("Step %s waits for a step in a later stage", s.Title)
				case st.Rollback != d.Stages[at].Rollback:
					return planErr("Step %s: rollback steps wait only for rollback steps", s.Title)
				}
			}
		}
	}
	if cycle := cycleOf(*d); cycle != "" {
		return planErr("Steps wait for each other in a circle, starting at %s", cycle)
	}
	// One record is switched by one cutover step only: two would each save
	// the record's value when the run starts, and a revert of the later one
	// would put back a value the earlier one set.
	switched := map[string]string{}
	for _, p := range d.steps() {
		if p.Step.Type != StepCutover {
			continue
		}
		for _, r := range p.Step.Records {
			key := p.Step.Provider + "\x00" + r.Zone + "\x00" + r.ID
			if other, ok := switched[key]; ok {
				return planErr("Steps %s and %s both switch record %s; let one step switch it (Revert puts its saved value back)", other, p.Step.Title, r.Name)
			}
			switched[key] = p.Step.Title
		}
	}
	return nil
}

func normalizeStep(s *Step) error {
	s.ID, s.Title = strings.TrimSpace(s.ID), strings.TrimSpace(s.Title)
	s.Service, s.Target, s.Item = strings.TrimSpace(s.Service), strings.TrimSpace(s.Target), strings.TrimSpace(s.Item)
	s.Backup, s.Credential = strings.TrimSpace(s.Backup), strings.TrimSpace(s.Credential)
	allowed, ok := fields[s.Type]
	switch {
	case !ok:
		return planErr("Unknown step type %q", s.Type)
	case !idPattern.MatchString(s.ID):
		return planErr("Step IDs use lower-case letters, digits and -, up to 40 characters")
	case s.Title == "" || len(s.Title) > 200:
		return planErr("Each step needs a title of up to 200 characters")
	case len(s.Instructions) > 10000:
		return planErr("Step %s: instructions are up to 10000 characters", s.Title)
	case s.TimeoutMinutes < 0 || s.TimeoutMinutes > 10080:
		return planErr("Step %s: the timeout is 0 (none) to 10080 minutes", s.Title)
	case len(s.DependsOn) > maxDepends:
		return planErr("Step %s waits for too many steps", s.Title)
	case len(s.Arguments) > maxArguments:
		return planErr("Step %s has too many arguments", s.Title)
	case secretLike(s.Title):
		return planErr("A step title holds what looks like a secret")
	case secretLike(s.Instructions):
		return planErr("Step %s: the instructions hold what looks like a secret; keep secrets in a Credential", s.Title)
	}
	s.Owner, s.When, s.Replaces = strings.TrimSpace(s.Owner), strings.TrimSpace(s.When), strings.TrimSpace(s.Replaces)
	if _, ok := parseWhen(s.When); !ok {
		return planErr("Step %s: a condition is always, failed or a test such as vars.site == b", s.Title)
	}
	switch {
	case s.Owner != "" && !ownerPattern.MatchString(s.Owner):
		return planErr("Step %s: the owner is a user name of up to 100 characters", s.Title)
	case s.Retries < 0 || s.Retries > 5:
		return planErr("Step %s: a step is tried again 0 to 5 times", s.Title)
	case s.Retries > 0 && !retryable[s.Type]:
		return planErr("Step %s: a %s step is not tried again", s.Title, s.Type)
	case secretLike(s.When):
		return planErr("Step %s: the condition holds what looks like a secret", s.Title)
	case len(s.Replaces) > 500 || secretLike(s.Replaces):
		return planErr("Step %s: what it replaces is up to 500 characters and holds no secret", s.Title)
	case s.RestoreMode != "" && s.Type != StepRestore:
		return planErr("Step %s: only restore steps take a restore mode", s.Title)
	case s.RestoreMode != "" && s.RestoreMode != RestoreAlongside && s.RestoreMode != RestoreReplace:
		return planErr("Step %s: a restore goes alongside the original or replaces it", s.Title)
	case s.Destructive && !mayBeDestructive[s.Type]:
		return planErr("Step %s: a %s step cannot be marked destructive", s.Title, s.Type)
	case s.Replaces != "" && !s.IsDestructive():
		return planErr("Step %s: only destructive steps say what they replace", s.Title)
	}
	if s.RestoreMode == RestoreAlongside {
		s.RestoreMode = ""
	}
	s.Provider, s.Maintenance = strings.TrimSpace(s.Provider), strings.TrimSpace(s.Maintenance)
	s.Probe, s.Path, s.Cluster, s.Monitor = strings.TrimSpace(s.Probe), strings.TrimSpace(s.Path), strings.TrimSpace(s.Cluster), strings.TrimSpace(s.Monitor)
	set := map[string]bool{"service": s.Service != "", "target": s.Target != "", "item": s.Item != "", "backup": s.Backup != "",
		"credential": s.Credential != "", "arguments": len(s.Arguments) > 0, "provider": s.Provider != "", "records": len(s.Records) > 0,
		"probe": s.Probe != "", "path": s.Path != "", "cluster": s.Cluster != "", "vmid": s.VMID != 0, "monitor": s.Monitor != ""}
	if s.Maintenance != "" && s.Type != StepMaintenance {
		return planErr("Step %s: only maintenance steps turn a maintenance page on or off", s.Title)
	}
	for f, used := range set {
		if used && !slices.Contains(allowed, f) {
			return planErr("Step %s: a %s step takes no %s", s.Title, s.Type, f)
		}
	}
	for _, v := range []string{s.Target, s.Item, s.Backup, s.Credential, s.Cluster, s.Monitor} {
		if v != "" && !uuidLike.MatchString(v) {
			return planErr("Step %s refers to something by a malformed ID", s.Title)
		}
	}
	if s.Service != "" && (len(s.Service) > 300 || !strings.Contains(s.Service, ":")) {
		return planErr("Step %s refers to a service by a malformed key", s.Title)
	}
	for k, v := range s.Arguments {
		switch {
		case k == "" || len(k) > 100:
			return planErr("Step %s: argument names are 1 to 100 characters", s.Title)
		case len(v) > 2000:
			return planErr("Step %s: an argument is up to 2000 characters", s.Title)
		case secretNamed(k, v):
			return planErr("Step %s: argument %s looks like a secret; keep secrets in a Credential and pick it in the step", s.Title, k)
		}
	}
	switch s.Type {
	case StepManual:
		if strings.TrimSpace(s.Instructions) == "" {
			return planErr("Step %s: a manual step needs instructions", s.Title)
		}
	case StepAction, StepProcedure, StepFlow, StepRunbook:
		if s.Item == "" {
			return planErr("Step %s: pick what the step runs", s.Title)
		}
	case StepRestore:
		if s.Backup == "" || s.Target == "" {
			return planErr("Step %s: a restore step needs a backup policy and a target Server", s.Title)
		}
	case StepCheck:
		if s.Service == "" && s.Target == "" && s.Monitor == "" {
			return planErr("Step %s: a check step needs a service, a Server or an uptime monitor", s.Title)
		}
	case StepWait:
		if s.Minutes < 1 || s.Minutes > 1440 {
			return planErr("Step %s: a wait step waits 1 to 1440 minutes", s.Title)
		}
	case StepApproval:
		if strings.TrimSpace(s.Instructions) == "" {
			return planErr("Step %s: an approval step says what is approved in its instructions", s.Title)
		}
	case StepNotify:
		if strings.TrimSpace(s.Instructions) == "" || len(s.Instructions) > 2000 {
			return planErr("Step %s: a notify step needs a message of up to 2000 characters", s.Title)
		}
	case StepCutover, StepMaintenance:
		if err := normalizeRecords(s); err != nil {
			return err
		}
	case StepVerify:
		if err := normalizeVerify(s); err != nil {
			return err
		}
	}
	if s.Type != StepWait && s.Minutes != 0 {
		return planErr("Step %s: only wait steps take minutes", s.Title)
	}
	slices.Sort(s.DependsOn)
	s.DependsOn = slices.Compact(s.DependsOn)
	if len(s.DependsOn) == 0 {
		s.DependsOn = nil
	}
	if len(s.Arguments) == 0 {
		s.Arguments = nil
	}
	return nil
}

// normalizeVerify checks a verify step: a Proxmox probe names a cluster
// and guest and nothing else; a database probe a backup policy, the Server
// its restore test runs on and the database's absolute path in the backup.
func normalizeVerify(s *Step) error {
	switch {
	case !slices.Contains(Probes, s.Probe):
		return planErr("Step %s: choose what the step verifies: %s", s.Title, strings.Join(Probes, ", "))
	case s.Probe == ProbeProxmox && (s.Cluster == "" || s.VMID < 100 || s.VMID > 999999999):
		return planErr("Step %s: a Proxmox backup verification needs the cluster and the guest's ID (100 to 999999999)", s.Title)
	case s.Probe == ProbeProxmox && (s.Backup != "" || s.Target != "" || s.Path != ""):
		return planErr("Step %s: a Proxmox backup verification takes no backup policy, Server or path", s.Title)
	case s.Probe != ProbeProxmox && (s.Cluster != "" || s.VMID != 0):
		return planErr("Step %s: a database probe takes no Proxmox cluster or guest", s.Title)
	case s.Probe != ProbeProxmox && (s.Backup == "" || s.Target == ""):
		return planErr("Step %s: a database probe needs a backup policy and the Server its restore test runs on", s.Title)
	case s.Probe != ProbeProxmox && (!strings.HasPrefix(s.Path, "/") || path.Clean(s.Path) != s.Path || s.Path == "/" || len(s.Path) > 1000 || strings.ContainsAny(s.Path, "\x00\r\n") || secretLike(s.Path)):
		return planErr("Step %s: give the database's path in the backup as an absolute path, such as /srv/app/app.db", s.Title)
	}
	return nil
}

// Cutover limits.
const (
	maxRecords = 50
	minTTL     = 30
	maxTTL     = 86400
)

var (
	providerPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}\|[A-Za-z0-9._:-]{0,100}$`)
	recordTypePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_-]{0,19}$`)
)

// normalizeRecords checks a cutover or maintenance step's provider and
// records: each named once, by zone and ID, with a new value for a cutover
// and none for a maintenance page.
func normalizeRecords(s *Step) error {
	switch {
	case !providerPattern.MatchString(s.Provider):
		return planErr("Step %s: choose the DNS or route provider", s.Title)
	case len(s.Records) == 0 || len(s.Records) > maxRecords:
		return planErr("Step %s: choose 1 to %d records", s.Title, maxRecords)
	case s.Type == StepMaintenance && s.Maintenance != "on" && s.Maintenance != "off":
		return planErr("Step %s: a maintenance step turns the page on or off", s.Title)
	}
	seen := map[string]bool{}
	for i := range s.Records {
		r := &s.Records[i]
		r.Zone, r.ZoneName, r.ID = strings.TrimSpace(r.Zone), strings.TrimSpace(r.ZoneName), strings.TrimSpace(r.ID)
		r.Type, r.Name, r.To = strings.ToUpper(strings.TrimSpace(r.Type)), strings.TrimSpace(r.Name), strings.TrimSpace(r.To)
		key := r.Zone + "\x00" + r.ID
		switch {
		case r.Zone == "" || len(r.Zone) > 200 || r.ID == "" || len(r.ID) > 200 || len(r.ZoneName) > 300:
			return planErr("Step %s: each record names its zone and record", s.Title)
		case seen[key]:
			return planErr("Step %s: record %s is named twice", s.Title, r.Name)
		case !recordTypePattern.MatchString(r.Type) || r.Name == "" || len(r.Name) > 300:
			return planErr("Step %s: each record has a type and a name", s.Title)
		case s.Type == StepCutover && (r.To == "" || len(r.To) > 2000):
			return planErr("Step %s: record %s needs its new value, up to 2000 characters", s.Title, r.Name)
		case s.Type == StepMaintenance && (r.To != "" || r.TTL != 0):
			return planErr("Step %s: a maintenance step changes no values", s.Title)
		case r.TTL != 0 && (r.TTL < minTTL || r.TTL > maxTTL):
			return planErr("Step %s: a TTL is %d to %d seconds, or 0 to keep the record's own", s.Title, minTTL, maxTTL)
		case secretLike(r.To):
			return planErr("Step %s: the new value of %s looks like a secret", s.Title, r.Name)
		}
		seen[key] = true
	}
	return nil
}

// cycleOf names a step that is part of a circle of waits, or "".
func cycleOf(d Definition) string {
	deps := map[string][]string{}
	title := map[string]string{}
	order := []string{}
	for _, p := range d.steps() {
		deps[p.Step.ID] = p.Step.DependsOn
		title[p.Step.ID] = p.Step.Title
		order = append(order, p.Step.ID)
	}
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(id string) bool
	visit = func(id string) bool {
		switch state[id] {
		case 1:
			return true
		case 2:
			return false
		}
		state[id] = 1
		for _, d := range deps[id] {
			if visit(d) {
				return true
			}
		}
		state[id] = 2
		return false
	}
	for _, id := range order {
		if visit(id) {
			return title[id]
		}
	}
	return ""
}

// variablesUsed lists the variables a step uses.
func variablesUsed(s Step) []string {
	out := []string{}
	texts := []string{s.Instructions}
	for _, v := range s.Arguments {
		texts = append(texts, v)
	}
	for _, r := range s.Records {
		texts = append(texts, r.To)
	}
	for _, t := range texts {
		for _, m := range varUse.FindAllStringSubmatch(t, -1) {
			out = append(out, m[1])
		}
	}
	if c, _ := parseWhen(s.When); c.Kind == "test" {
		out = append(out, c.Var)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// values are a definition's variables with an environment's overrides.
func (d Definition) values(env string) (map[string]string, error) {
	out := map[string]string{}
	for _, v := range d.Variables {
		out[strings.ToLower(v.Name)] = v.Value
	}
	if env == "" {
		return out, nil
	}
	for _, e := range d.Environments {
		if strings.EqualFold(e.Name, env) {
			for k, v := range e.Values {
				out[strings.ToLower(k)] = v
			}
			return out, nil
		}
	}
	return nil, errors.New("Environment not found")
}

// Change is one difference between two versions of a plan. Diff names what
// changed and which fields; DiffValues adds the values before and after,
// for people who may see the plan (what looks like a secret masked), so an
// approver reviews what will be published. The audit log keeps only the
// fields.
type Change struct {
	// Kind is added, removed, changed or moved.
	Kind string `json:"kind"`
	// Of is stage, step, variable or environment.
	Of     string        `json:"of"`
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Fields []string      `json:"fields,omitempty"`
	Values []ValueChange `json:"values,omitempty"`
}

// ValueChange is one field's value before and after.
type ValueChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// DiffValues is Diff with the values of what changed.
func DiffValues(a, b Definition) []Change {
	out := Diff(a, b)
	av, bv := map[string]Variable{}, map[string]Variable{}
	for _, v := range a.Variables {
		av[v.Name] = v
	}
	for _, v := range b.Variables {
		bv[v.Name] = v
	}
	ae, be := map[string]Environment{}, map[string]Environment{}
	for _, e := range a.Environments {
		ae[e.Name] = e
	}
	for _, e := range b.Environments {
		be[e.Name] = e
	}
	ast, bst := map[string]Stage{}, map[string]Stage{}
	for _, s := range a.Stages {
		ast[s.ID] = s
	}
	for _, s := range b.Stages {
		bst[s.ID] = s
	}
	as, bs := map[string]Step{}, map[string]Step{}
	for _, p := range a.steps() {
		as[p.Step.ID] = p.Step
	}
	for _, p := range b.steps() {
		bs[p.Step.ID] = p.Step
	}
	for i := range out {
		ch := &out[i]
		add := func(field, before, after string) {
			ch.Values = append(ch.Values, ValueChange{Field: field, Before: shownValue(before), After: shownValue(after)})
		}
		switch ch.Of {
		case "plan":
			add("parallelRuns", yes(a.ParallelRuns), yes(b.ParallelRuns))
		case "variable":
			o, n := av[ch.ID], bv[ch.ID]
			add("value", o.Value, n.Value)
			if o.Description != n.Description {
				add("description", o.Description, n.Description)
			}
		case "environment":
			o, n := ae[ch.ID], be[ch.ID]
			keys := ch.Fields
			if ch.Kind != "changed" {
				keys = nil
				for k := range o.Values {
					keys = append(keys, k)
				}
				for k := range n.Values {
					if _, ok := o.Values[k]; !ok {
						keys = append(keys, k)
					}
				}
				sort.Strings(keys)
			}
			for _, k := range keys {
				add(k, o.Values[k], n.Values[k])
			}
		case "stage":
			o, n := ast[ch.ID], bst[ch.ID]
			if o.Name != n.Name {
				add("name", o.Name, n.Name)
			}
			if o.Owner != n.Owner {
				add("owner", o.Owner, n.Owner)
			}
			if o.Rollback != n.Rollback {
				add("rollback", yes(o.Rollback), yes(n.Rollback))
			}
		case "step":
			o, n := as[ch.ID], bs[ch.ID]
			fields := ch.Fields
			if ch.Kind == "added" || ch.Kind == "removed" {
				fields = stepFields(Step{}, o)
				if ch.Kind == "added" {
					fields = stepFields(Step{}, n)
				}
			}
			for _, f := range fields {
				add(f, stepValue(o, f), stepValue(n, f))
			}
		}
	}
	return out
}

// shownValue masks what looks like a secret in a value shown in a diff.
func shownValue(v string) string {
	if v == "" {
		return ""
	}
	return secretscan.Mask(v, true)
}

// stepValue is one field of a step as text.
func stepValue(s Step, field string) string {
	switch field {
	case "type":
		return s.Type
	case "title":
		return s.Title
	case "service":
		return s.Service
	case "target":
		return s.Target
	case "item":
		return s.Item
	case "backup":
		return s.Backup
	case "credential":
		return s.Credential
	case "arguments":
		keys := make([]string, 0, len(s.Arguments))
		for k := range s.Arguments {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			// Each argument is masked under its name, as it was checked.
			v := s.Arguments[k]
			if secretNamed(k, v) {
				v = secretscan.Redaction
			}
			parts = append(parts, k+"="+v)
		}
		return strings.Join(parts, "\n")
	case "instructions":
		return s.Instructions
	case "minutes":
		if s.Minutes == 0 {
			return ""
		}
		return fmt.Sprint(s.Minutes)
	case "timeout":
		if s.TimeoutMinutes == 0 {
			return ""
		}
		return fmt.Sprint(s.TimeoutMinutes)
	case "dependencies":
		return strings.Join(s.DependsOn, ", ")
	case "optional":
		return yes(s.Optional)
	case "owner":
		return s.Owner
	case "retries":
		if s.Retries == 0 {
			return ""
		}
		return fmt.Sprint(s.Retries)
	case "when":
		return s.When
	case "restoreMode":
		return s.RestoreMode
	case "destructive":
		return yes(s.Destructive)
	case "replaces":
		return s.Replaces
	case "provider":
		return s.Provider
	case "records":
		parts := make([]string, 0, len(s.Records))
		for _, r := range s.Records {
			line := r.Type + " " + r.Name + " (" + r.Zone + "/" + r.ID + ")"
			if r.To != "" {
				line += " -> " + r.To
			}
			if r.TTL > 0 {
				line += fmt.Sprintf(" TTL %d", r.TTL)
			}
			parts = append(parts, line)
		}
		return strings.Join(parts, "\n")
	case "maintenance":
		return s.Maintenance
	case "probe":
		return s.Probe
	case "path":
		return s.Path
	case "cluster":
		return s.Cluster
	case "monitor":
		return s.Monitor
	case "vmid":
		if s.VMID == 0 {
			return ""
		}
		return fmt.Sprint(s.VMID)
	}
	return ""
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

// Diff lists what changed from a to b.
func Diff(a, b Definition) []Change {
	out := []Change{}
	if a.ParallelRuns != b.ParallelRuns {
		out = append(out, Change{Kind: "changed", Of: "plan", ID: "parallelRuns", Name: "Parallel runs", Fields: []string{"parallelRuns"}})
	}
	// Variables and environments by name.
	av, bv := map[string]Variable{}, map[string]Variable{}
	for _, v := range a.Variables {
		av[v.Name] = v
	}
	for _, v := range b.Variables {
		bv[v.Name] = v
	}
	for _, v := range a.Variables {
		if _, ok := bv[v.Name]; !ok {
			out = append(out, Change{Kind: "removed", Of: "variable", ID: v.Name, Name: v.Name})
		}
	}
	for _, v := range b.Variables {
		old, ok := av[v.Name]
		switch {
		case !ok:
			out = append(out, Change{Kind: "added", Of: "variable", ID: v.Name, Name: v.Name})
		case old != v:
			f := []string{}
			if old.Value != v.Value {
				f = append(f, "value")
			}
			if old.Description != v.Description {
				f = append(f, "description")
			}
			out = append(out, Change{Kind: "changed", Of: "variable", ID: v.Name, Name: v.Name, Fields: f})
		}
	}
	ae, be := map[string]Environment{}, map[string]Environment{}
	for _, e := range a.Environments {
		ae[e.Name] = e
	}
	for _, e := range b.Environments {
		be[e.Name] = e
	}
	for _, e := range a.Environments {
		if _, ok := be[e.Name]; !ok {
			out = append(out, Change{Kind: "removed", Of: "environment", ID: e.Name, Name: e.Name})
		}
	}
	for _, e := range b.Environments {
		old, ok := ae[e.Name]
		switch {
		case !ok:
			out = append(out, Change{Kind: "added", Of: "environment", ID: e.Name, Name: e.Name})
		case !reflect.DeepEqual(old.Values, e.Values):
			f := []string{}
			for k, v := range e.Values {
				if ov, ok := old.Values[k]; !ok || ov != v {
					f = append(f, k)
				}
			}
			for k := range old.Values {
				if _, ok := e.Values[k]; !ok {
					f = append(f, k)
				}
			}
			sort.Strings(f)
			out = append(out, Change{Kind: "changed", Of: "environment", ID: e.Name, Name: e.Name, Fields: f})
		}
	}
	// Stages and steps by ID.
	as, bs := map[string]int{}, map[string]int{}
	for i, s := range a.Stages {
		as[s.ID] = i
	}
	for i, s := range b.Stages {
		bs[s.ID] = i
	}
	for _, s := range a.Stages {
		if _, ok := bs[s.ID]; !ok {
			out = append(out, Change{Kind: "removed", Of: "stage", ID: s.ID, Name: s.Name})
		}
	}
	for i, s := range b.Stages {
		j, ok := as[s.ID]
		switch {
		case !ok:
			out = append(out, Change{Kind: "added", Of: "stage", ID: s.ID, Name: s.Name})
		case a.Stages[j].Name != s.Name || a.Stages[j].Owner != s.Owner || a.Stages[j].Rollback != s.Rollback:
			f := []string{}
			for _, c := range []struct {
				name    string
				differs bool
			}{{"name", a.Stages[j].Name != s.Name}, {"owner", a.Stages[j].Owner != s.Owner}, {"rollback", a.Stages[j].Rollback != s.Rollback}} {
				if c.differs {
					f = append(f, c.name)
				}
			}
			out = append(out, Change{Kind: "changed", Of: "stage", ID: s.ID, Name: s.Name, Fields: f})
		case j != i:
			out = append(out, Change{Kind: "moved", Of: "stage", ID: s.ID, Name: s.Name})
		}
	}
	type at struct {
		stage string
		index int
		step  Step
	}
	aSteps, bSteps := map[string]at{}, map[string]at{}
	for _, st := range a.Stages {
		for i, s := range st.Steps {
			aSteps[s.ID] = at{st.ID, i, s}
		}
	}
	for _, st := range b.Stages {
		for i, s := range st.Steps {
			bSteps[s.ID] = at{st.ID, i, s}
		}
	}
	for _, p := range a.steps() {
		if _, ok := bSteps[p.Step.ID]; !ok {
			out = append(out, Change{Kind: "removed", Of: "step", ID: p.Step.ID, Name: p.Step.Title})
		}
	}
	for _, p := range b.steps() {
		s := p.Step
		old, ok := aSteps[s.ID]
		if !ok {
			out = append(out, Change{Kind: "added", Of: "step", ID: s.ID, Name: s.Title})
			continue
		}
		if f := stepFields(old.step, s); len(f) > 0 {
			out = append(out, Change{Kind: "changed", Of: "step", ID: s.ID, Name: s.Title, Fields: f})
		} else if old.stage != bSteps[s.ID].stage || old.index != bSteps[s.ID].index {
			out = append(out, Change{Kind: "moved", Of: "step", ID: s.ID, Name: s.Title})
		}
	}
	return out
}

// stepFields names the fields that differ between two versions of a step.
func stepFields(a, b Step) []string {
	f := []string{}
	add := func(name string, differs bool) {
		if differs {
			f = append(f, name)
		}
	}
	add("type", a.Type != b.Type)
	add("title", a.Title != b.Title)
	add("service", a.Service != b.Service)
	add("target", a.Target != b.Target)
	add("item", a.Item != b.Item)
	add("backup", a.Backup != b.Backup)
	add("credential", a.Credential != b.Credential)
	add("arguments", !reflect.DeepEqual(a.Arguments, b.Arguments))
	add("instructions", a.Instructions != b.Instructions)
	add("minutes", a.Minutes != b.Minutes)
	add("timeout", a.TimeoutMinutes != b.TimeoutMinutes)
	add("dependencies", !slices.Equal(a.DependsOn, b.DependsOn))
	add("optional", a.Optional != b.Optional)
	add("owner", a.Owner != b.Owner)
	add("retries", a.Retries != b.Retries)
	add("when", a.When != b.When)
	add("restoreMode", a.RestoreMode != b.RestoreMode)
	add("destructive", a.Destructive != b.Destructive)
	add("replaces", a.Replaces != b.Replaces)
	add("provider", a.Provider != b.Provider)
	add("records", !reflect.DeepEqual(a.Records, b.Records))
	add("maintenance", a.Maintenance != b.Maintenance)
	add("probe", a.Probe != b.Probe)
	add("path", a.Path != b.Path)
	add("cluster", a.Cluster != b.Cluster)
	add("vmid", a.VMID != b.VMID)
	add("monitor", a.Monitor != b.Monitor)
	return f
}

// Suggestion says a step should wait for another, because the service map
// says its service depends on the other's.
type Suggestion struct {
	Step   string `json:"step"`
	After  string `json:"after"`
	Reason string `json:"reason"`
}

// Suggest lists the dependencies the service map implies and the plan
// lacks: a step for a service waits for the steps of the services it
// depends on (its database, its Server, another stack it calls). A
// suggestion that would point at a later stage says to move the step. One
// pass over steps and their dependencies.
func Suggest(d Definition, services map[string]ServiceFacts) []Suggestion {
	out := []Suggestion{}
	first := map[string]placed{}
	for _, p := range d.steps() {
		if p.Step.Service == "" {
			continue
		}
		if _, ok := first[p.Step.Service]; !ok {
			first[p.Step.Service] = p
		}
	}
	waits := waitsFor(d)
	for _, p := range d.steps() {
		s, ok := services[p.Step.Service]
		if !ok {
			continue
		}
		for _, dep := range s.DependsOn {
			q, ok := first[dep]
			if !ok || q.Step.ID == p.Step.ID || waits(p.Step.ID, q.Step.ID) {
				continue
			}
			ds := services[dep]
			reason := fmt.Sprintf("%s depends on %s", nameOr(s), nameOr(ds))
			if q.Stage > p.Stage || (q.Stage == p.Stage && waits(q.Step.ID, p.Step.ID)) {
				reason += ", whose step comes later: move it to an earlier stage first"
			}
			out = append(out, Suggestion{Step: p.Step.ID, After: q.Step.ID, Reason: reason})
		}
	}
	return out
}

func nameOr(s ServiceFacts) string {
	if s.Name != "" {
		return s.Name
	}
	return "another service"
}

// waitsFor reports whether step a already waits for step b, directly or
// through others, or b is in an earlier stage (stages run in order). What
// each step reaches is worked out once per definition, on first use, so
// asking for every pair costs no more than the steps and their waits.
func waitsFor(d Definition) func(a, b string) bool {
	deps := map[string][]string{}
	stage := map[string]int{}
	for _, p := range d.steps() {
		deps[p.Step.ID] = p.Step.DependsOn
		stage[p.Step.ID] = p.Stage
	}
	reach := map[string]map[string]bool{}
	var closure func(id string, visiting map[string]bool) map[string]bool
	closure = func(id string, visiting map[string]bool) map[string]bool {
		if r, ok := reach[id]; ok {
			return r
		}
		r := map[string]bool{}
		if visiting[id] {
			return r // a circle (normalize refuses them): stop here
		}
		visiting[id] = true
		for _, dep := range deps[id] {
			r[dep] = true
			for k := range closure(dep, visiting) {
				r[k] = true
			}
		}
		delete(visiting, id)
		reach[id] = r
		return r
	}
	return func(a, b string) bool {
		if sa, ok := stage[a]; ok {
			if sb, ok := stage[b]; ok && sb < sa {
				return true
			}
		}
		return closure(a, map[string]bool{})[b]
	}
}

// FromServices drafts a plan for services: one stage per level of the
// service map (what others depend on first), one step per service: a
// restore from its backup policy where one protects it and the person may
// use it, else a manual step. Stages run in order, so each step comes
// after the steps of what its service depends on.
func FromServices(list []ServiceFacts, usablePolicy func(id string) bool) Definition {
	byKey := map[string]ServiceFacts{}
	for _, s := range list {
		byKey[s.Key] = s
	}
	level := map[string]int{}
	visiting := map[string]bool{}
	var depth func(k string) int
	depth = func(k string) int {
		if l, ok := level[k]; ok {
			return l
		}
		if visiting[k] {
			return 0 // a circle in the service map: break it here
		}
		visiting[k] = true
		l := 0
		for _, dep := range byKey[k].DependsOn {
			if _, ok := byKey[dep]; ok {
				l = max(l, depth(dep)+1)
			}
		}
		visiting[k] = false
		level[k] = l
		return l
	}
	top := 0
	for _, s := range list {
		top = max(top, depth(s.Key))
	}
	d := Definition{Variables: []Variable{}, Environments: []Environment{}, Stages: []Stage{}}
	stepID := map[string]string{}
	for l := 0; l <= top && l < maxStages; l++ {
		st := Stage{ID: fmt.Sprintf("stage-%d", l+1), Name: fmt.Sprintf("Stage %d", l+1), Steps: []Step{}}
		for _, s := range list {
			if level[s.Key] != l {
				continue
			}
			id := fmt.Sprintf("step-%d", len(stepID)+1)
			stepID[s.Key] = id
			step := Step{ID: id, Service: s.Key, Title: "Restore " + nameOr(s)}
			if s.ServerID != "" {
				step.Target = s.ServerID
			}
			if p := policyOf(s, usablePolicy); p != "" && step.Target != "" {
				step.Type, step.Backup = StepRestore, p
			} else {
				step.Type, step.Instructions = StepManual, "Restore "+nameOr(s)+" and confirm it answers."
			}
			st.Steps = append(st.Steps, step)
		}
		if len(st.Steps) > 0 {
			d.Stages = append(d.Stages, st)
		}
	}
	return d
}

// policyOf is the first backup policy protecting a service that the person
// may use.
func policyOf(s ServiceFacts, usable func(id string) bool) string {
	for _, p := range s.Parts {
		for _, st := range p.Streams {
			if st.PermKind == "backup-policy" && st.PermID != "" && usable(st.PermID) {
				return st.PermID
			}
		}
	}
	return ""
}
