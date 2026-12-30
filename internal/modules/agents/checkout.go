package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

type artifactKey struct{}

// Checkout runs a checkout task on an agent and copies its output to out.
// For sync, archive is a local tar file the agent downloads from Core; the
// file must stay in place until Checkout returns.
func (m *Module) Checkout(ctx context.Context, id, action string, spec agentprotocol.Checkout, archive string, out io.Writer) error {
	body, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	if archive != "" {
		ctx = context.WithValue(ctx, artifactKey{}, archive)
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "checkout", Action: action, Body: body, Artifact: archive != ""})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates checkouts. Upgrade the agent and start it with -checkouts")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// Build runs an image build on an agent and copies its output to out.
// archive, when set, is the build source the agent downloads from Core.
func (m *Module) Build(ctx context.Context, id string, spec, dockerConfig []byte, archive string, out io.Writer) error {
	body, err := json.Marshal(agentprotocol.Build{Spec: spec, DockerConfig: dockerConfig})
	if err != nil {
		return err
	}
	if archive != "" {
		ctx = context.WithValue(ctx, artifactKey{}, archive)
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "build", Body: body, Artifact: archive != ""})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates image builds. Upgrade the agent and start it with -builds")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// ComposeTree runs Compose on an agent in a project directory holding a
// commit's files; archive is the commit's local tar file.
func (m *Module) ComposeTree(ctx context.Context, id, action, project, file, commit, archive string, dockerConfig, security []byte, out io.Writer) error {
	body, err := json.Marshal(agentprotocol.ComposeTree{File: file, Commit: commit, DockerConfig: dockerConfig, Security: security})
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, artifactKey{}, archive)
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "compose-tree", Action: action, Project: project, Body: body, Artifact: true})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates deployments with repository files. Upgrade the agent and start it with -projects")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// artifact streams a pending task's file to the agent it was sent to.
func (m *Module) artifact(w http.ResponseWriter, id string, body []byte) {
	var in struct{ ID string }
	if json.Unmarshal(body, &in) != nil {
		platform.Error(w, 400, "Invalid artifact request")
		return
	}
	m.mu.Lock()
	p := m.tasks[in.ID]
	valid := p != nil && p.agent == id && p.ctx.Err() == nil && p.artifact != ""
	m.mu.Unlock()
	if !valid {
		platform.Error(w, 410, "Operation is no longer active")
		return
	}
	f, err := os.Open(p.artifact)
	if err != nil {
		platform.Error(w, 410, "Artifact unavailable")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		platform.Error(w, 500, "Artifact unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	_, _ = io.Copy(w, f)
}

// Upload sends a Docker request whose body is a file on Core, such as a
// volume archive. The agent downloads it through the artifact operation, so
// its size is not limited like other request bodies. Agents from before
// this operation send no body.
func (m *Module) Upload(ctx context.Context, id, method, path, contentType, file string) (*http.Response, error) {
	ctx = context.WithValue(ctx, artifactKey{}, file)
	headers := http.Header{}
	headers.Set("Content-Type", contentType)
	return m.stream(ctx, id, agentprotocol.Task{Kind: "docker", Method: method, Path: path, Header: headers, Artifact: true})
}

// Backup runs a backup task on an agent. For resolve, out receives the JSON
// list of sources; for run, the output and the result line.
func (m *Module) Backup(ctx context.Context, id, action string, spec agentprotocol.Backup, out io.Writer) error {
	body, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "backup", Action: action, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates backups. Upgrade the agent and start it with -backups")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// Packages streams a tar archive of a server's package databases, for its
// host inventory. The agent needs -host-root.
func (m *Module) Packages(ctx context.Context, id string, out io.Writer) error {
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "packages"})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates host inventories; upgrade it")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// OSCheck lists a server's pending package updates through its agent
// (-host-root), read-only.
func (m *Module) OSCheck(ctx context.Context, id string) (agentprotocol.OSUpdateCheck, error) {
	var res agentprotocol.OSUpdateCheck
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "os-check"})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, errors.New("This server's agent predates update checks; upgrade it")
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// Fail2banStatus reads a server's Fail2ban jails and banned addresses
// through its agent, read-only.
func (m *Module) Fail2banStatus(ctx context.Context, id string) (agentprotocol.Fail2banStatus, error) {
	var res agentprotocol.Fail2banStatus
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.Fail2banStatusTask})
	if err != nil {
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// FirewallState reads a server's host firewall through its agent,
// read-only. An agent that predates it says so.
func (m *Module) FirewallState(ctx context.Context, id string, in agentprotocol.FirewallStateRequest) (agentprotocol.FirewallState, error) {
	var res agentprotocol.FirewallState
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.FirewallStateTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredates
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// FirewallWatch keeps a server's host firewall read through its agent, and
// gives each frame the agent sends to frame until that returns an error,
// ctx ends or the watch does.
func (m *Module) FirewallWatch(ctx context.Context, id string, in agentprotocol.FirewallWatchRequest, frame func(agentprotocol.FirewallFrame) error) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.FirewallWatchTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return ErrAgentPredates
		}
		return err
	}
	defer response.Body.Close()
	// Bounded per frame, not in all: a watch lasts minutes.
	limited := &io.LimitedReader{R: response.Body}
	d := json.NewDecoder(limited)
	for {
		limited.N = 32 << 20
		var f agentprotocol.FirewallFrame
		if err := d.Decode(&f); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("The agent stopped answering, or in a form Core does not read")
		}
		if err := frame(f); err != nil {
			return err
		}
	}
}

// ProxyLog reads a server's reverse proxy access log through its agent,
// read-only, from the cursor in the request.
func (m *Module) ProxyLog(ctx context.Context, id string, in agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error) {
	var res agentprotocol.ProxyLog
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.ProxyLogTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesProxy
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// Traffic samples a server's connections through its agent, read-only:
// what changed since the previous sample, as flow records.
func (m *Module) Traffic(ctx context.Context, id string, in agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
	var res agentprotocol.TrafficSample
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.TrafficTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesTraffic
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// ErrAgentPredatesTraffic is an agent too old to sample traffic.
var ErrAgentPredatesTraffic = errors.New("This Server's agent predates traffic sampling; upgrade it")

// ErrAgentPredatesProxy is an agent too old to read proxy access logs.
var ErrAgentPredatesProxy = errors.New("This Server's agent predates proxy log reads; upgrade it")

// ErrAgentPredates is an agent too old for the task Core sent.
var ErrAgentPredates = errors.New("This Server's agent predates firewall reads; upgrade it")

// Fail2banAction bans or unbans one address in one Fail2ban jail on a
// server through its agent.
func (m *Module) Fail2banAction(ctx context.Context, id string, in agentprotocol.Fail2banAction) (agentprotocol.Fail2banActionResult, error) {
	var res agentprotocol.Fail2banActionResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.Fail2banActionTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, errors.New("This server's agent predates Fail2ban actions; upgrade it")
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// CrowdSecStatus reads a server's CrowdSec through its agent, read-only.
func (m *Module) CrowdSecStatus(ctx context.Context, id string) (agentprotocol.CrowdSecStatus, error) {
	var res agentprotocol.CrowdSecStatus
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.CrowdSecStatusTask})
	if err != nil {
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// CrowdSecAction makes one CrowdSec change on a server through its agent.
// A new bouncer's key comes back in the result, for Core to show once.
func (m *Module) CrowdSecAction(ctx context.Context, id string, in agentprotocol.CrowdSecAction) (agentprotocol.CrowdSecActionResult, error) {
	var res agentprotocol.CrowdSecActionResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.CrowdSecActionTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, errors.New("This server's agent predates CrowdSec; upgrade it")
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// crowdsecTask sends a CrowdSec management task and decodes its answer.
func (m *Module) crowdsecTask(ctx context.Context, id, kind string, in, out any, limit int64) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: kind, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates CrowdSec configuration management; upgrade it")
		}
		return err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, limit)).Decode(out); err != nil {
		return errors.New("The agent answered in a form Core does not read")
	}
	return nil
}

// CrowdSecConfig reads a server's CrowdSec hub catalog and masked
// configuration through its agent, read-only.
func (m *Module) CrowdSecConfig(ctx context.Context, id string, in agentprotocol.CrowdSecConfigRequest) (agentprotocol.CrowdSecConfig, error) {
	var res agentprotocol.CrowdSecConfig
	return res, m.crowdsecTask(ctx, id, agentprotocol.CrowdSecConfigTask, in, &res, 64<<20)
}

// CrowdSecApply applies a reviewed CrowdSec plan through the agent. The
// plan travels as the task's artifact, a private temporary file the agent
// downloads and checks against the digest in the signed task: a database
// restore is far larger than a task body may be.
func (m *Module) CrowdSecApply(ctx context.Context, id string, in agentprotocol.CrowdSecApply) (agentprotocol.CrowdSecApplyResult, error) {
	var res agentprotocol.CrowdSecApplyResult
	dir, err := os.MkdirTemp("", "wmi-crowdsec-plan-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "plan.json")
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return res, err
	}
	err = json.NewEncoder(f).Encode(in)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return res, err
	}
	response, err := m.stream(context.WithValue(ctx, artifactKey{}, file), id, agentprotocol.Task{Kind: agentprotocol.CrowdSecApplyTask, Body: []byte("{}"), Artifact: true})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, errors.New("This server's agent predates CrowdSec configuration management; upgrade it")
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// CrowdSecBackup reads a server's CrowdSec backup through its agent. It
// carries credentials: the caller seals it at once.
func (m *Module) CrowdSecBackup(ctx context.Context, id string, in agentprotocol.CrowdSecBackupRequest) (agentprotocol.CrowdSecBackup, error) {
	var res agentprotocol.CrowdSecBackup
	return res, m.crowdsecTask(ctx, id, agentprotocol.CrowdSecBackupTask, in, &res, 128<<20)
}

// OSUpdate upgrades packages on a server through its agent (-host-root and
// -os-updates).
func (m *Module) OSUpdate(ctx context.Context, id, family string, packages []string, out io.Writer) error {
	body, err := json.Marshal(agentprotocol.OSUpdate{Family: family, Packages: packages})
	if err != nil {
		return err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "os-update", Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates package upgrades; upgrade it and start it with -os-updates")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// Reboot restarts a server through its agent (-host-root and -os-updates)
// and returns once the restart is queued.
func (m *Module) Reboot(ctx context.Context, id string, out io.Writer) error {
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "os-reboot"})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates restarts; upgrade it and start it with -os-updates")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// agentJSON runs a task that answers with JSON and decodes it.
func (m *Module) agentJSON(ctx context.Context, id string, task agentprotocol.Task, what string, out any) error {
	response, err := m.stream(ctx, id, task)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates " + what + "; upgrade it")
		}
		return err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(out); err != nil {
		return errors.New("The agent answered in a form Core does not read")
	}
	return nil
}

// OSCandidates asks a server's package manager which version of each
// package it would install, and whether that reaches the fixed version
// (-host-root; refreshing metadata also needs -os-updates).
func (m *Module) OSCandidates(ctx context.Context, id string, in agentprotocol.OSCandidatesRequest) (agentprotocol.OSCandidates, error) {
	var res agentprotocol.OSCandidates
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: "os-candidates", Body: body}, "package fix checks", &res)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	return res, err
}

// OSProcesses finds what still runs replaced files of packages on a
// server, and whether it needs a restart (-host-root).
func (m *Module) OSProcesses(ctx context.Context, id string, packages []string) (agentprotocol.OSProcesses, error) {
	var res agentprotocol.OSProcesses
	body, err := json.Marshal(agentprotocol.OSProcessesRequest{Packages: packages})
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: "os-processes", Body: body}, "service restart checks", &res)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	return res, err
}

// OSProcessesUsing lists what maps packages' files on a server now,
// replaced or not, to predict which services an install restarts.
func (m *Module) OSProcessesUsing(ctx context.Context, id string, packages []string) (agentprotocol.OSProcesses, error) {
	var res agentprotocol.OSProcesses
	body, err := json.Marshal(agentprotocol.OSProcessesRequest{Packages: packages, Using: true})
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: "os-processes", Body: body}, "service restart checks", &res)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	return res, err
}

// OSRestart restarts systemd units on a server (-host-root and
// -os-updates).
func (m *Module) OSRestart(ctx context.Context, id string, units []string) (agentprotocol.OSRestart, error) {
	var res agentprotocol.OSRestart
	body, err := json.Marshal(agentprotocol.OSRestartRequest{Units: units})
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: "os-restart", Body: body}, "service restarts", &res)
	return res, err
}

// OSInstall installs exact package versions on a server, or simulates it
// (-host-root; installing also needs -os-updates).
func (m *Module) OSInstall(ctx context.Context, id string, spec agentprotocol.OSUpdate, out io.Writer) error {
	body, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "os-update", Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent predates package upgrades; upgrade it and start it with -os-updates")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// Facts collects compliance facts from a server's agent (read-only).
// Servers waiting for approval are not asked.
func (m *Module) Facts(ctx context.Context, id string, in agentprotocol.FactsRequest) (agentprotocol.Facts, error) {
	var res agentprotocol.Facts
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: "facts", Body: body}, "compliance facts", &res)
	return res, err
}

// StackDrift reads a Git Stack's directory on a server's agent, read-only,
// for config drift.
func (m *Module) StackDrift(ctx context.Context, id string, in agentprotocol.StackDriftRequest) (agentprotocol.StackDriftResult, error) {
	var res agentprotocol.StackDriftResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: agentprotocol.StackDriftTask, Body: body}, "Git Stack drift checks", &res)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	return res, err
}

// ComplianceTool runs Lynis, OpenSCAP or kube-bench on a server whose agent
// runs with -compliance-tools.
func (m *Module) ComplianceTool(ctx context.Context, id string, in agentprotocol.ComplianceToolRequest) (agentprotocol.ComplianceToolResult, error) {
	var res agentprotocol.ComplianceToolResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	err = m.agentJSON(ctx, id, agentprotocol.Task{Kind: "compliance-tool", Body: body}, "compliance tools", &res)
	return res, err
}

// ComposeTreeV2 runs a Git Stack on an agent: the commit's files with the
// Stack's settings (stacks.ExecutionOptions) in the signed task.
func (m *Module) ComposeTreeV2(ctx context.Context, id, action, project, file, commit, archive string, options []byte, out io.Writer) error {
	body, err := json.Marshal(agentprotocol.ComposeTreeV2{File: file, Commit: commit, Options: options})
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, artifactKey{}, archive)
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "compose-tree-v3", Action: action, Project: project, Body: body, Artifact: true})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This server's agent is too old for Git Stacks: upgrade it. older agents could deploy an adopted Stack from a new directory, moving its relative bind mounts")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}
