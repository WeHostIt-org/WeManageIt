package iac

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/modules/git"
)

// RunnerImage is a tool image runs start from, pinned by digest.
type RunnerImage struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Tool    string `json:"tool"`
	Version string `json:"version"`
	Image   string `json:"image"`
	// Licence is the tool's licence: MPL-2.0 for OpenTofu; Terraform's
	// BUSL-1.1 image is one you supply, never bundled.
	Licence  string    `json:"licence"`
	Projects int       `json:"projects"`
	Updated  time.Time `json:"updatedAt"`
	// Approved says an administrator approved the image at this digest:
	// runs that get Credentials or secrets need it.
	Approved   bool   `json:"approved"`
	ApprovedBy string `json:"approvedBy,omitempty"`
}

// RunnerImageInput creates or changes a runner image.
type RunnerImageInput struct {
	Name    string `json:"name"`
	Tool    string `json:"tool"`
	Version string `json:"version"`
	Image   string `json:"image"`
}

// Project is a Git repository, a path in it and the tool image its plans
// run with.
type Project struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	RepositoryID string   `json:"repositoryId"`
	Repository   string   `json:"repository"`
	Branch       string   `json:"branch"`
	Path         string   `json:"path"`
	ImageID      string   `json:"imageId"`
	Image        string   `json:"image"`
	Tool         string   `json:"tool"`
	WorkspaceID  string   `json:"workspaceId"`
	Access       []string `json:"access"`
	// Webhook says a webhook secret is set (never shown again).
	Webhook           bool   `json:"webhook"`
	WebhookOwner      string `json:"webhookOwner,omitempty"`
	PushPlans         bool   `json:"pushPlans"`
	MergeRequestPlans bool   `json:"mergeRequestPlans"`
	ForkPlans         bool   `json:"forkPlans"`
	// RequestComments posts each merge request plan's summary as a comment.
	RequestComments bool `json:"requestComments"`
	// Playbook is the Ansible playbook a project with an Ansible image
	// runs, a file in its folder.
	Playbook     string        `json:"playbook"`
	Version      int           `json:"version"`
	CreatedAt    time.Time     `json:"createdAt"`
	UpdatedAt    time.Time     `json:"updatedAt"`
	Environments []Environment `json:"environments"`
	Variables    []Variable    `json:"variables"`
	// LastRun is the newest run, in lists.
	LastRun *Run `json:"lastRun,omitempty"`
}

// ProjectInput creates or changes a project.
type ProjectInput struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	RepositoryID      string   `json:"repositoryId"`
	Branch            string   `json:"branch"`
	Path              string   `json:"path"`
	ImageID           string   `json:"imageId"`
	WorkspaceID       string   `json:"workspaceId"`
	Access            []string `json:"access"`
	PushPlans         bool     `json:"pushPlans"`
	MergeRequestPlans bool     `json:"mergeRequestPlans"`
	ForkPlans         bool     `json:"forkPlans"`
	RequestComments   bool     `json:"requestComments"`
	Playbook          string   `json:"playbook"`
	Version           int      `json:"version"`
}

// Environment is where and how a project's plans run.
type Environment struct {
	ID         string `json:"id"`
	ProjectID  string `json:"projectId"`
	Name       string `json:"name"`
	RunnerKind string `json:"runnerKind"`
	RunnerID   string `json:"runnerId"`
	RunnerName string `json:"runnerName"`
	// Network is none, or the name of a Docker network on the runner that
	// limits outside access.
	Network        string  `json:"network"`
	ProxyURL       string  `json:"proxyUrl"`
	CPUs           float64 `json:"cpus"`
	MemoryMB       int     `json:"memoryMb"`
	DiskMB         int     `json:"diskMb"`
	Pids           int     `json:"pids"`
	TimeoutMinutes int     `json:"timeoutMinutes"`
	DiskQuota      bool    `json:"diskQuota"`
	Backend        string  `json:"backend"`
	WorkspaceName  string  `json:"workspaceName"`
	CredentialID   string  `json:"credentialId"`
	// Approvals is how many people approve an apply (1 or 2), from
	// ApproverGroups when set; Safe lets the person who asked for an apply
	// approve it themselves when one approval is needed. ApplyOnMerge asks
	// for an apply (never runs one) when a plan of the branch has changes.
	Approvals      int      `json:"approvals"`
	ApproverGroups []string `json:"approverGroups"`
	Safe           bool     `json:"safe"`
	ApplyOnMerge   bool     `json:"applyOnMerge"`
	// ServerTags and Servers choose the Servers an Ansible environment's
	// inventory holds; SSHLogin is the login its runs use on them.
	ServerTags []string `json:"serverTags"`
	Servers    []string `json:"servers"`
	SSHLogin   string   `json:"sshLogin"`
	// CheckLogin is the login checks connect as, meant to be an unprivileged
	// one; without it a check connects to no host unless a person asks for
	// a Check On Hosts, approved as a run is. AutoHostChecks (set by an
	// administrator) lets webhooks, schedules and Flows check on the hosts
	// as CheckLogin. ShowDiff runs Ansible with --diff, which can print file
	// contents into the run's output.
	CheckLogin     string `json:"checkLogin"`
	AutoHostChecks bool   `json:"autoHostChecks"`
	ShowDiff       bool   `json:"showDiff"`
	// CostEstimate runs an Infracost-compatible estimate after each plan,
	// when the runner image has infracost (its pricing settings come from
	// the environment's variables).
	CostEstimate bool `json:"costEstimate"`
	// ScanImages are the scan images (tflint, Checkov, Trivy) each plan
	// runs, one per scanner; ScanFailAt is the lowest severity whose
	// findings fail the plan (low, medium, high or critical), or empty
	// for findings that only warn.
	ScanImages []string `json:"scanImages"`
	ScanFailAt string   `json:"scanFailAt"`
	// ScheduleHours plans (or checks) the environment every so many hours,
	// as ScheduleOwner, who set it; never an apply. ScheduleNote says why a
	// schedule is paused.
	ScheduleHours int        `json:"scheduleHours"`
	ScheduleOwner string     `json:"scheduleOwner"`
	ScheduleNext  *time.Time `json:"scheduleNext,omitempty"`
	ScheduleNote  string     `json:"scheduleNote"`
	Version       int        `json:"version"`

	scheduleOwnerID string
}

// EnvironmentInput creates or changes an environment.
type EnvironmentInput struct {
	Name           string   `json:"name"`
	RunnerKind     string   `json:"runnerKind"`
	RunnerID       string   `json:"runnerId"`
	Network        string   `json:"network"`
	ProxyURL       string   `json:"proxyUrl"`
	CPUs           float64  `json:"cpus"`
	MemoryMB       int      `json:"memoryMb"`
	DiskMB         int      `json:"diskMb"`
	Pids           int      `json:"pids"`
	TimeoutMinutes int      `json:"timeoutMinutes"`
	DiskQuota      bool     `json:"diskQuota"`
	Backend        string   `json:"backend"`
	WorkspaceName  string   `json:"workspaceName"`
	CredentialID   string   `json:"credentialId"`
	Approvals      int      `json:"approvals"`
	ApproverGroups []string `json:"approverGroups"`
	Safe           bool     `json:"safe"`
	ApplyOnMerge   bool     `json:"applyOnMerge"`
	ServerTags     []string `json:"serverTags"`
	Servers        []string `json:"servers"`
	SSHLogin       string   `json:"sshLogin"`
	CheckLogin     string   `json:"checkLogin"`
	AutoHostChecks bool     `json:"autoHostChecks"`
	ShowDiff       bool     `json:"showDiff"`
	CostEstimate   bool     `json:"costEstimate"`
	ScanImages     []string `json:"scanImages"`
	ScanFailAt     string   `json:"scanFailAt"`
	ScheduleHours  int      `json:"scheduleHours"`
	Version        int      `json:"version"`
}

// Variable is a Terraform input variable (TF_VAR_<name>), an environment
// variable for providers, an Ansible extra variable or an Ansible Vault
// password (kind vault, named by its vault ID), for every environment of
// the project or one.
type Variable struct {
	ID            string `json:"id"`
	ProjectID     string `json:"projectId"`
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Source        string `json:"source"`
	Sensitive     bool   `json:"sensitive"`
	// Value is shown only when not sensitive; HasValue says one is saved.
	Value     string `json:"value"`
	HasValue  bool   `json:"hasValue"`
	Reference string `json:"reference"`
}

// VariableInput creates or changes a variable. An empty value on a
// sensitive variable keeps the saved one.
type VariableInput struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Source        string `json:"source"`
	Sensitive     bool   `json:"sensitive"`
	Value         string `json:"value"`
	Reference     string `json:"reference"`
}

// Settings are the area's limits.
type Settings struct {
	PlanFileHours int `json:"planFileHours"`
	MaxSourceMB   int `json:"maxSourceMb"`
	MaxFileMB     int `json:"maxFileMb"`
	MaxFiles      int `json:"maxFiles"`
	// FetchMinutes bounds fetching a commit from Git.
	FetchMinutes int `json:"fetchMinutes"`
}

// DefaultSettings are the settings before anyone saves them.
var DefaultSettings = Settings{PlanFileHours: 24, MaxSourceMB: 64, MaxFileMB: 16, MaxFiles: 20000, FetchMinutes: 5}

func (s Settings) check() error {
	switch {
	case s.PlanFileHours < 1 || s.PlanFileHours > 168:
		return errors.New("Keep plan files 1 to 168 hours")
	case s.MaxSourceMB < 1 || s.MaxSourceMB > 512:
		return errors.New("Source size: 1 to 512 MB")
	case s.MaxFileMB < 1 || s.MaxFileMB > 256:
		return errors.New("File size: 1 to 256 MB")
	case s.MaxFiles < 10 || s.MaxFiles > 200000:
		return errors.New("Files: 10 to 200000")
	case s.FetchMinutes < 1 || s.FetchMinutes > 30:
		return errors.New("Fetch time limit: 1 to 30 minutes")
	}
	return nil
}

// Run is one plan or apply run.
type Run struct {
	ID string `json:"id"`
	// Kind is plan or apply; PlanRunID is the plan an apply runs.
	Kind             string  `json:"kind"`
	PlanRunID        string  `json:"planRunId,omitempty"`
	ProjectID        string  `json:"projectId"`
	Project          string  `json:"project"`
	EnvironmentID    string  `json:"environmentId"`
	Environment      string  `json:"environment"`
	JobID            string  `json:"jobId"`
	Trigger          string  `json:"trigger"`
	Commit           string  `json:"commit"`
	MergeRequest     string  `json:"mergeRequest"`
	Untrusted        bool    `json:"untrusted"`
	CredentialsGiven bool    `json:"credentialsGiven"`
	State            string  `json:"state"`
	Summary          Summary `json:"summary"`
	Error            string  `json:"error"`
	StartedBy        string  `json:"startedBy"`
	// ApprovedBy is who approved this commit of a merge request, for a
	// plan with Credentials; ApprovedFrom the untrusted run they reviewed.
	ApprovedBy   string     `json:"approvedBy,omitempty"`
	ApprovedFrom string     `json:"approvedFrom,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	StartedAt    *time.Time `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	// PlanFile says a sealed plan file is kept, until PlanExpires.
	PlanFile    bool       `json:"planFile"`
	PlanExpires *time.Time `json:"planExpires,omitempty"`
	// StateSerial is the built-in state's serial a plan was made from (-1
	// when the state is kept elsewhere). Approvers are who approved an
	// apply so far, of ApprovalsNeeded.
	StateSerial     int64    `json:"stateSerial"`
	ApprovalsNeeded int      `json:"approvalsNeeded,omitempty"`
	Approvers       []string `json:"approvers,omitempty"`
	ApprovalID      string   `json:"approvalId,omitempty"`
	// Tool is the project's tool; Limit and Tags narrow an Ansible run to
	// some hosts and tags.
	Tool  string `json:"tool"`
	Limit string `json:"limit,omitempty"`
	Tags  string `json:"tags,omitempty"`
	// HostAccess is how an Ansible check reached the hosts: none (syntax and
	// inventory only), check_login (the environment's Check Login) or login
	// (a Check On Hosts, approved as a run is, with the run's login).
	HostAccess string `json:"hostAccess,omitempty"`
	// Cost is the plan's cost estimate, when its environment asks for one.
	Cost *CostEstimate `json:"cost,omitempty"`
	// Overrides are Terraform variables set for this run only, such as the
	// server count a Cloud pool asked for.
	Overrides map[string]string `json:"overrides,omitempty"`
	// AutoscaleWarning says an autoscale plan's changes do not go the way
	// its pool asked (a scale-out that destroys, or more changes than the
	// step); it is applied only with the environment's name typed.
	AutoscaleWarning string `json:"autoscaleWarning,omitempty"`
	// Fingerprint, image and StateVersion seal what a plan was made from.
	Fingerprint  string `json:"-"`
	StateVersion string `json:"-"`
	image        string
}

// RunDetail is a run with its output and resource changes.
type RunDetail struct {
	Run
	Output  string           `json:"output"`
	Changes []ResourceChange `json:"changes"`
	Outputs []OutputChange   `json:"outputs"`
	// Truncated says the plan had more changes than are kept.
	Truncated bool `json:"truncated"`
	// Applies are the apply runs of a plan.
	Applies []Run `json:"applies"`
	// Hosts and Tasks are an Ansible run's results.
	Hosts []HostResult `json:"hosts"`
	Tasks []TaskGroup  `json:"tasks"`
}

// Summary counts a plan's resource changes.
type Summary struct {
	Add     int `json:"add"`
	Change  int `json:"change"`
	Destroy int `json:"destroy"`
	Import  int `json:"import"`
	// Deferred counts the changes with values decided only at apply (a
	// Pulumi plan does not bind them).
	Deferred int `json:"deferred,omitempty"`
}

var (
	branchPattern    = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	imagePattern     = regexp.MustCompile(`^[a-z0-9]([a-z0-9._/-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?@sha256:[a-f0-9]{64}$`)
	versionPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,39}$`)
	networkPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	workspacePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,90}$`)
	// stackPattern is a Pulumi stack: stack, project/stack or
	// organization/project/stack, each part starting with a letter, digit
	// or _ (so never . or ..).
	stackPattern     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}(/[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}){0,2}$`)
	variablePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	principalPattern = regexp.MustCompile(`^(user|group):[A-Za-z0-9-]{1,64}$`)
	playbookPattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}\.ya?ml$`)
	vaultIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)
	loginPattern     = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	hostListPattern  = regexp.MustCompile(`^[A-Za-z0-9_.*][A-Za-z0-9_.*-]{0,99}$`)
	uuidPattern      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// cleanText trims a name or description and refuses control and format
// characters, which could hide or reorder what a person reads.
func cleanText(s string, max int, multiline bool) (string, bool) {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > max {
		return "", false
	}
	for _, r := range s {
		if multiline && r == '\n' {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return s, true
}

// Licence is a tool's licence.
func Licence(tool string) string {
	switch tool {
	case "terraform":
		return "BUSL-1.1 (image you supply; not bundled)"
	case "ansible":
		return "GPL-3.0 (ansible-core in an image you supply; not bundled)"
	case "pulumi":
		return "Apache-2.0 (the Pulumi CLI and language runtimes in an image you supply; not bundled)"
	case "tflint":
		return "MPL-2.0 (image you supply; not bundled)"
	case "checkov", "trivy":
		return "Apache-2.0 (image you supply; not bundled)"
	}
	return "MPL-2.0"
}

func (in *RunnerImageInput) check() error {
	var ok bool
	if in.Name, ok = cleanText(in.Name, 80, false); !ok || in.Name == "" {
		return errors.New("Give a name of up to 80 characters")
	}
	if in.Tool != "tofu" && in.Tool != "terraform" && in.Tool != "ansible" && in.Tool != "pulumi" && !isScanner(in.Tool) {
		return errors.New("Choose OpenTofu, Terraform, Ansible, Pulumi, tflint, Checkov or Trivy")
	}
	in.Version = strings.TrimSpace(in.Version)
	if in.Version != "" && !versionPattern.MatchString(in.Version) {
		return errors.New("Give a version such as 1.9.0")
	}
	in.Image = strings.TrimSpace(in.Image)
	if !imagePattern.MatchString(in.Image) || strings.Contains(in.Image, "..") {
		return errors.New("Give the image pinned by its digest, such as registry.example.com/tools/opentofu:1.9.0@sha256:<64 hex digits>")
	}
	return nil
}

func (in *ProjectInput) check() error {
	var ok bool
	if in.Name, ok = cleanText(in.Name, 80, false); !ok || in.Name == "" {
		return errors.New("Give a name of up to 80 characters")
	}
	if in.Description, ok = cleanText(in.Description, 500, true); !ok {
		return errors.New("Keep the description to 500 characters, without control characters")
	}
	if !uuidPattern.MatchString(in.RepositoryID) {
		return errors.New("Choose a Git repository")
	}
	if !uuidPattern.MatchString(in.ImageID) {
		return errors.New("Choose a runner image")
	}
	in.Branch = strings.TrimSpace(in.Branch)
	if in.Branch != "" && (!branchPattern.MatchString(in.Branch) || strings.HasPrefix(in.Branch, "-") || strings.Contains(in.Branch, "..") || strings.HasSuffix(in.Branch, "/")) {
		return errors.New("Give a branch name, or leave it empty for the repository's branch")
	}
	in.Path = strings.Trim(strings.TrimSpace(in.Path), "/")
	if in.Path == "" {
		in.Path = "."
	}
	if in.Path != "." && !git.ValidPath(in.Path) {
		return errors.New("Give a folder in the repository, without .. or a leading slash")
	}
	in.WorkspaceID = strings.TrimSpace(in.WorkspaceID)
	if in.WorkspaceID != "" && !uuidPattern.MatchString(in.WorkspaceID) {
		return errors.New("Choose an Automation workspace")
	}
	in.Playbook = strings.TrimSpace(in.Playbook)
	if in.Playbook != "" && (!playbookPattern.MatchString(in.Playbook) || !git.ValidPath(in.Playbook)) {
		return errors.New("Give the playbook as a .yml or .yaml file in the project's folder, such as site.yml")
	}
	if len(in.Access) > 50 {
		return errors.New("Give at most 50 people and groups")
	}
	access := []string{}
	for _, p := range in.Access {
		p = strings.TrimSpace(p)
		if !principalPattern.MatchString(p) {
			return fmt.Errorf("%q is not a person or group", p)
		}
		if !contains(access, p) {
			access = append(access, p)
		}
	}
	in.Access = access
	return nil
}

func (in *EnvironmentInput) check() error {
	var ok bool
	if in.Name, ok = cleanText(in.Name, 60, false); !ok || in.Name == "" {
		return errors.New("Give a name of up to 60 characters")
	}
	if in.RunnerKind != "server" && in.RunnerKind != "builder" {
		return errors.New("Choose a Docker Server or a Build Runner to run plans on")
	}
	if !uuidPattern.MatchString(in.RunnerID) {
		return errors.New("Choose where plans run")
	}
	in.Network = strings.TrimSpace(in.Network)
	if in.Network == "" {
		in.Network = "none"
	}
	if !networkPattern.MatchString(in.Network) || in.Network == "host" || in.Network == "default" {
		return errors.New("Choose No Network, or a Docker network on the runner (not host)")
	}
	in.ProxyURL = strings.TrimSpace(in.ProxyURL)
	if in.ProxyURL != "" {
		u, err := url.Parse(in.ProxyURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("Give the proxy as http://host:port, without a user name or password")
		}
		if in.Network == "none" {
			return errors.New("A proxy needs a network: choose the Docker network that reaches it")
		}
	}
	if in.CPUs == 0 {
		in.CPUs = 1
	}
	if in.MemoryMB == 0 {
		in.MemoryMB = 1024
	}
	if in.DiskMB == 0 {
		in.DiskMB = 2048
	}
	if in.Pids == 0 {
		in.Pids = 512
	}
	if in.TimeoutMinutes == 0 {
		in.TimeoutMinutes = 30
	}
	switch {
	case in.CPUs < 0.25 || in.CPUs > 16:
		return errors.New("CPUs: 0.25 to 16")
	case in.MemoryMB < 256 || in.MemoryMB > 16384:
		return errors.New("Memory: 256 to 16384 MB")
	case in.DiskMB < 256 || in.DiskMB > 51200:
		return errors.New("Disk: 256 to 51200 MB")
	case in.Pids < 64 || in.Pids > 4096:
		return errors.New("Processes: 64 to 4096")
	case in.TimeoutMinutes < 1 || in.TimeoutMinutes > 240:
		return errors.New("Time limit: 1 to 240 minutes")
	}
	if in.Backend == "" {
		in.Backend = "repository"
	}
	if in.Backend != "repository" && in.Backend != "none" && in.Backend != "builtin" {
		return errors.New("Choose the repository's backend, built-in state or none")
	}
	in.WorkspaceName = strings.TrimSpace(in.WorkspaceName)
	if in.WorkspaceName != "" && !workspacePattern.MatchString(in.WorkspaceName) && !stackPattern.MatchString(in.WorkspaceName) {
		return errors.New("A workspace name is letters, digits, - and _ (a Pulumi stack may also be organization/project/stack)")
	}
	if in.Backend == "builtin" && in.WorkspaceName != "" {
		return errors.New("Built-in state keeps one state per environment: leave the workspace empty")
	}
	if in.Approvals == 0 {
		in.Approvals = 1
	}
	if in.Approvals < 1 || in.Approvals > 2 {
		return errors.New("An apply needs one or two approvals")
	}
	if len(in.ApproverGroups) > 10 {
		return errors.New("Give at most 10 approver groups")
	}
	groups := []string{}
	for _, g := range in.ApproverGroups {
		g, ok := cleanText(g, 80, false)
		if !ok || g == "" {
			return errors.New("Give approver groups by name")
		}
		if !contains(groups, g) {
			groups = append(groups, g)
		}
	}
	in.ApproverGroups = groups
	if in.Safe && in.Approvals > 1 {
		return errors.New("An environment where people approve their own applies needs one approval")
	}
	in.CredentialID = strings.TrimSpace(in.CredentialID)
	if in.CredentialID != "" && !uuidPattern.MatchString(in.CredentialID) {
		return errors.New("Choose a Credential")
	}
	if in.ServerTags, ok = cleanList(in.ServerTags, 20, 64); !ok {
		return errors.New("Give at most 20 Server tags")
	}
	if len(in.Servers) > 200 {
		return errors.New("Choose at most 200 Servers; use tags for more")
	}
	servers := []string{}
	for _, s := range in.Servers {
		if s = strings.TrimSpace(s); !uuidPattern.MatchString(s) {
			return errors.New("Choose Servers from the list")
		}
		if !contains(servers, s) {
			servers = append(servers, s)
		}
	}
	in.Servers = servers
	in.SSHLogin = strings.TrimSpace(in.SSHLogin)
	if in.SSHLogin != "" && !loginPattern.MatchString(in.SSHLogin) {
		return errors.New("Give the SSH login as a Unix user name, such as deploy")
	}
	in.CheckLogin = strings.TrimSpace(in.CheckLogin)
	if in.CheckLogin != "" && !loginPattern.MatchString(in.CheckLogin) {
		return errors.New("Give the Check Login as a Unix user name, such as ansible-check")
	}
	if in.AutoHostChecks && in.CheckLogin == "" {
		return errors.New("Automatic Checks On Hosts need a Check Login")
	}
	if in.ScheduleHours < 0 || in.ScheduleHours > 168 {
		return errors.New("Plan on a schedule every 1 to 168 hours, or turn the schedule off")
	}
	if in.ScanImages == nil {
		in.ScanImages = []string{}
	}
	if len(in.ScanImages) > len(scanners) {
		return errors.New("Choose at most one scan image per scanner")
	}
	for _, id := range in.ScanImages {
		if !uuidPattern.MatchString(id) {
			return errors.New("Choose scan images from the runner images")
		}
	}
	if in.ScanFailAt != "" && severityRank(in.ScanFailAt) < 0 {
		return errors.New("Fail on findings from low, medium, high or critical, or never")
	}
	return nil
}

// cleanList trims, drops empty entries and duplicates, and bounds a list.
func cleanList(list []string, most, size int) ([]string, bool) {
	out := []string{}
	for _, s := range list {
		s, ok := cleanText(s, size, false)
		if !ok {
			return nil, false
		}
		if s != "" && !contains(out, s) {
			out = append(out, s)
		}
	}
	return out, len(out) <= most
}

// checkRunLimits checks an Ansible run's host limit and tags: names and
// patterns separated by commas, nothing a shell or the tool reads as more.
func checkRunLimits(limit, tags string) (string, string, error) {
	clean := func(s string, most int) (string, bool) {
		var parts []string
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if !hostListPattern.MatchString(p) {
				return "", false
			}
			parts = append(parts, p)
		}
		return strings.Join(parts, ","), len(parts) <= most
	}
	l, ok := clean(limit, 50)
	if !ok {
		return "", "", errors.New("Limit to at most 50 hosts or groups, separated by commas (letters, digits, . _ - and *)")
	}
	t, ok := clean(tags, 20)
	if !ok {
		return "", "", errors.New("Give at most 20 tags, separated by commas (letters, digits, . _ - and *)")
	}
	return l, t, nil
}

// reservedEnv are environment variables a variable may not set: they
// change how the shell, the tool or its downloads behave, or point it at
// other files and hosts.
var reservedEnv = map[string]bool{
	"PATH": true, "HOME": true, "SHELL": true, "ENV": true, "BASH_ENV": true, "IFS": true, "PS4": true, "CDPATH": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true, "ALL_PROXY": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
	"CHECKPOINT_DISABLE": true, "TMPDIR": true, "USER": true, "PWD": true, "HOSTNAME": true,
}

// checkEnvName refuses names that would change how the run behaves rather
// than what a provider reads.
func checkEnvName(name string) error {
	if !variablePattern.MatchString(name) {
		return errors.New("A name is letters, digits and _, not starting with a digit")
	}
	upper := strings.ToUpper(name)
	for _, p := range []string{"TF_", "WMI_", "LD_", "DYLD_", "GIT_", "TOFU_", "OPENTOFU_", "ANSIBLE_", "PYTHON"} {
		if strings.HasPrefix(upper, p) {
			return fmt.Errorf("Names starting %s are reserved; use a Terraform variable instead", p)
		}
	}
	if reservedEnv[upper] {
		return fmt.Errorf("%s is reserved", name)
	}
	return nil
}

func (in *VariableInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	switch in.Kind {
	case "terraform":
		if !variablePattern.MatchString(in.Name) {
			return errors.New("A name is letters, digits and _, not starting with a digit")
		}
		if strings.EqualFold(in.Name, "wmi_tags") {
			return errors.New("wmi_tags is set by WeManageIt on every run; choose another name")
		}
	case "env":
		if err := checkEnvName(in.Name); err != nil {
			return err
		}
	case "ansible":
		if !variablePattern.MatchString(in.Name) || strings.HasPrefix(strings.ToLower(in.Name), "ansible_") || strings.HasPrefix(strings.ToLower(in.Name), "wmi_") {
			return errors.New("An Ansible variable is letters, digits and _, not starting with a digit, ansible_ or wmi_")
		}
	case "vault":
		if !vaultIDPattern.MatchString(in.Name) {
			return errors.New("A vault ID is letters, digits, - and _, such as default")
		}
		in.Sensitive = true
	default:
		return errors.New("Choose a Terraform variable, an environment variable, an Ansible variable or an Ansible Vault password")
	}
	if in.EnvironmentID != "" && !uuidPattern.MatchString(in.EnvironmentID) {
		return errors.New("Choose an environment, or all of them")
	}
	switch in.Source {
	case "value":
		if len(in.Value) > 64<<10 || strings.ContainsRune(in.Value, 0) {
			return errors.New("A value is up to 64 KB of text")
		}
		in.Reference = ""
	case "reference":
		in.Reference = strings.TrimSpace(in.Reference)
		if in.Reference == "" {
			return errors.New("Give a Shared Value's name or a secret reference such as bao://secret/web/db#password")
		}
		in.Value, in.Sensitive = "", true
	default:
		return errors.New("Choose a value or a reference")
	}
	return nil
}

// blockedHost reports whether a module source's host is loopback, private,
// link-local, a cloud metadata address or a name for one: plans must not
// fetch from inside networks.
func blockedHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.Trim(h, "[]")
	}
	switch {
	case host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local"):
		return true
	case host == "metadata" || host == "metadata.google.internal" || host == "instance-data":
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, cidr := range []string{"100.64.0.0/10", "168.63.129.16/32", "100.100.100.200/32", "192.0.0.0/24", "198.18.0.0/15", "64:ff9b::/96", "fd00:ec2::/32"} {
		if _, n, _ := net.ParseCIDR(cidr); n.Contains(ip) {
			return true
		}
	}
	return false
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
