package agent

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/stacks"
)

// Agent flags limit features; they are not a boundary against Core
// (Security 18). The Docker socket is root on the host, so by default
// whoever controls Core can run a privileged container with / mounted on
// any Docker server. -docker-restricted makes the agent itself refuse what
// would give away the host, with the same checks as Core's Environment
// Security, so a compromised Core cannot skip them:
//   - container creates with host paths, privileged mode, host namespaces,
//     devices, added capabilities, security options or sysctls;
//   - Swarm services with the same;
//   - privileged execs, and execs, archive uploads and changes in the
//     agent's own container (which holds its identity);
//   - plugin installs (plugins run with host privileges);
//   - Compose definitions with any of the above, inline or, for Git Stacks
//     and repository projects, as Compose resolves them from the extracted
//     files (restrictProject; a file outside the project or one that cannot
//     be checked is refused);
//   - image builds, whose Dockerfiles the agent does not check.

// strictDocker is the policy -docker-restricted enforces.
var strictDocker = environments.AgentRestricted

const restrictedServer = environments.AgentRestrictedName

var apiVersion = regexp.MustCompile(`^/v[0-9]+(\.[0-9]+)?(/|$)`)

// enginePath is a Docker API path without its version prefix and query.
func enginePath(p string) string {
	if u, err := url.Parse(p); err == nil {
		p = u.Path
	}
	if loc := apiVersion.FindStringIndex(p); loc != nil {
		p = "/" + strings.TrimPrefix(p[loc[1]:], "/")
	}
	return strings.TrimRight(p, "/")
}

// checkDocker refuses a Docker API request -docker-restricted does not allow.
func (c *Client) checkDocker(method, path string, body []byte) error {
	if !c.config.DockerRestricted || method == "GET" || method == "HEAD" {
		return nil
	}
	p := enginePath(path)
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	var config any
	decode := func() error {
		if len(body) == 0 {
			config = map[string]any{}
			return nil
		}
		if json.Unmarshal(body, &config) != nil {
			return errors.New("Unreadable Docker request")
		}
		return nil
	}
	switch {
	case p == "/containers/create":
		if err := decode(); err != nil {
			return err
		}
		return strictDocker.CheckContainer(restrictedServer, config)
	case p == "/services/create" || (len(parts) == 3 && parts[0] == "services" && parts[2] == "update"):
		if err := decode(); err != nil {
			return err
		}
		return strictDocker.CheckService(restrictedServer, config)
	case len(parts) >= 1 && parts[0] == "plugins":
		return &environments.Restricted{Environment: restrictedServer, What: "Docker plugins"}
	case len(parts) >= 2 && parts[0] == "containers":
		if c.ownContainer(parts[1]) {
			return &environments.Restricted{Environment: restrictedServer, What: "changes to the agent's own container"}
		}
		if len(parts) == 3 && parts[2] == "exec" {
			var exec struct{ Privileged bool }
			if len(body) > 0 && json.Unmarshal(body, &exec) != nil {
				return errors.New("Unreadable Docker request")
			}
			if exec.Privileged {
				return &environments.Restricted{Environment: restrictedServer, What: "privileged commands in containers"}
			}
		}
	case p == "/build":
		return &environments.Restricted{Environment: restrictedServer, What: "image builds"}
	}
	return nil
}

// ownContainer reports whether a container ID or name is the agent's own.
func (c *Client) ownContainer(ref string) bool {
	own := agentprotocol.Container
	if own == "" || own == "none" || ref == "" {
		return false
	}
	ref = strings.TrimPrefix(ref, "/")
	return ref == own || (len(ref) >= 12 && strings.HasPrefix(own, ref)) || (c.ownName != "" && ref == c.ownName)
}

// checkCompose refuses a Compose definition (and a bundle's extra files)
// -docker-restricted does not allow (stacks.CheckAgentCompose, which Core
// also uses to show what would be refused).
func (c *Client) checkCompose(definition string, options []byte) error {
	if !c.config.DockerRestricted {
		return nil
	}
	var opts *stacks.ExecutionOptions
	if len(options) > 0 {
		opts = &stacks.ExecutionOptions{}
		if json.Unmarshal(options, opts) != nil {
			return errors.New("Invalid Compose options")
		}
	}
	return stacks.CheckAgentCompose(definition, opts)
}

// checkBundleCommand refuses a Stack command in a Compose bundle of any
// kind but v3, the only one Core sends commands in.
func checkBundleCommand(kind string, options []byte) error {
	if kind == agentprotocol.ComposeV3Task || len(options) == 0 {
		return nil
	}
	var opts struct {
		Run string `json:"run"`
	}
	if json.Unmarshal(options, &opts) != nil {
		return errors.New("Invalid Compose options")
	}
	if opts.Run != "" {
		return errors.New("Stack commands come only in " + agentprotocol.ComposeV3Task + " tasks")
	}
	return nil
}

// checkTerminal refuses terminals -docker-restricted does not allow: a
// command in the agent's own container.
func (c *Client) checkExecTerminal(container string) error {
	if c.config.DockerRestricted && c.ownContainer(container) {
		return &environments.Restricted{Environment: restrictedServer, What: "terminals in the agent's own container"}
	}
	return nil
}

// tunnelAllowed reports whether a tunnel may reach a loopback port: any
// when -tunnel-ports is not set, otherwise only those.
func (c *Client) tunnelAllowed(port int) error {
	if len(c.config.TunnelPorts) == 0 || slices.Contains(c.config.TunnelPorts, port) {
		return nil
	}
	return errors.New("This server's agent allows tunnels only to its -tunnel-ports")
}

// refuseUnchecked refuses, under -docker-restricted, work whose files
// arrive in an archive the agent does not check (image builds).
func (c *Client) refuseUnchecked(what string) error {
	if c.config.DockerRestricted {
		return &environments.Restricted{Environment: restrictedServer, What: what}
	}
	return nil
}
