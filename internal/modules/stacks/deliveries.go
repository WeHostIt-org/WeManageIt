package stacks

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/sharedvalues"
)

// How a bound value reaches a Stack's containers (docs/STACKS.md). Without
// a choice Compose gets it as a variable, and a container that uses it has
// it in its environment, which everybody who may inspect it can read.
//
//   - A file is a Compose secret of the binding's name: a service that lists
//     it reads /run/secrets/NAME.
//   - A file in memory is written by the Server's agent into the directory
//     the variable WMI_SECRET_FILES names, which a service mounts.
const (
	deliverFile   = "file"
	deliverMemory = "memory"
	// folderVariable names the directory of the files in memory, and
	// fileVariable begins the variable Compose makes a secret from. That
	// one is not the binding's own name, so ${NAME} cannot put the value
	// into an environment by mistake.
	folderVariable = "WMI_SECRET_FILES"
	fileVariable   = "WMI_SECRET_"
)

// SecretFiles asks for a Stack's files in memory. Deploy delivers them;
// otherwise only their directory is asked for.
type SecretFiles struct {
	StackID, Server      string
	Bindings, Deliveries map[string]string
	UID, GID             int
	Deploy               bool
}

// SecretFilesState answers. Changed: a value is not what the containers
// were last deployed with; Done records that they were deployed with it.
type SecretFilesState struct {
	Dir     string
	Changed bool
	Done    func(ctx context.Context)
}

var ownerIDs = regexp.MustCompile(`^(\d{1,9}):(\d{1,9})$`)

// secretOwner is who owns the files in memory, the superuser unless set.
func (c Configuration) secretOwner() (uid, gid int) {
	if p := ownerIDs.FindStringSubmatch(c.SecretOwner); p != nil {
		uid, _ = strconv.Atoi(p[1])
		gid, _ = strconv.Atoi(p[2])
	}
	return uid, gid
}

// delivered lists the bindings delivered one way, in order.
func (c Configuration) delivered(how string) []string {
	out := []string{}
	for _, k := range slices.Sorted(maps.Keys(c.Deliveries)) {
		if c.Deliveries[k] == how {
			out = append(out, k)
		}
	}
	return out
}

func (o *ExecutionOptions) selected() []string {
	if o == nil {
		return nil
	}
	return o.Services
}

func validateDeliveries(c Configuration) error {
	if c.SecretOwner != "" && !ownerIDs.MatchString(c.SecretOwner) {
		return errors.New("The owner of the files in memory is a user and a group ID, such as 1000:1000")
	}
	if len(c.Deliveries) == 0 {
		return nil
	}
	for key, how := range c.Deliveries {
		if how != deliverFile && how != deliverMemory {
			return errors.New("A bound value is delivered as a file or a file in memory, or left out for a variable")
		}
		if _, ok := c.Bindings[key]; !ok {
			return errors.New("Only a bound value can be delivered as a file: " + key + " is not bound")
		}
		if len(key) > 100 {
			return errors.New("The name of a value delivered as a file is at most 100 characters")
		}
	}
	for _, sc := range c.Commands {
		if sc.Mode != "" && sc.Mode != "compose" {
			return errors.New("A Stack that runs its own commands gets bound values as variables only")
		}
	}
	return nil
}

// deliver takes the values that are not variables out of what Compose
// gets, and keeps those of files under a name of their own.
func (c Configuration) deliver(values map[string]string) {
	for key, how := range c.Deliveries {
		v, ok := values[key]
		if !ok {
			continue
		}
		delete(values, key)
		if how == deliverFile {
			values[fileVariable+key] = v
		}
	}
}

// secretsFile is the Compose file that makes secrets of the files' values.
// It holds the names of variables, never a value.
func (c Configuration) secretsFile() []byte {
	names := c.delivered(deliverFile)
	if len(names) == 0 {
		return nil
	}
	list := map[string]any{}
	for _, k := range names {
		list[k] = map[string]string{"environment": fileVariable + k}
	}
	raw, _ := yaml.Marshal(map[string]any{"secrets": list})
	return raw
}

// placeSecrets prepares, on Core, what a run needs of bound values that
// are files. Compose does not see that a file's content changed, so a
// deployment recreates the containers when one did.
func (m *Module) placeSecrets(ctx context.Context, in *execution) (done func(context.Context), err error) {
	done = func(context.Context) {}
	if in.Options == nil || len(in.Options.Configuration.Deliveries) == 0 {
		return done, nil
	}
	c := in.Options.Configuration
	if m.SecretFiles == nil {
		// On a Server's agent Core has done this.
		if len(c.delivered(deliverMemory)) > 0 && in.Options.Variables[folderVariable] == "" {
			return done, errors.New("Files in memory are not available here")
		}
		return done, nil
	}
	uid, gid := c.secretOwner()
	to := sharedvalues.Settled(ctx)
	if in.Options.Consumer != nil {
		to = sharedvalues.WithConsumer(ctx, *in.Options.Consumer)
	} else {
		// Nobody was asked whether this Stack may have them.
		for k := range c.Deliveries {
			if c.Bindings[k] != "" {
				return done, errors.New("This execution does not say which Stack gets the secrets it delivers. Run it again")
			}
		}
	}
	state, err := m.SecretFiles(to, SecretFiles{StackID: in.StackID, Server: in.Environment.ID, Bindings: c.Bindings, Deliveries: c.Deliveries, UID: uid, GID: gid, Deploy: in.Action == "deploy"})
	if err != nil {
		return done, err
	}
	options := *in.Options
	if state.Dir != "" {
		options.Variables = maps.Clone(options.Variables)
		if options.Variables == nil {
			options.Variables = map[string]string{}
		}
		options.Variables[folderVariable] = state.Dir
	}
	if in.Action == "deploy" && state.Changed {
		args := slices.DeleteFunc(slices.Clone(c.Arguments["deploy"]), func(a string) bool { return a == "--no-recreate" })
		if !slices.Contains(args, "--force-recreate") {
			args = append(args, "--force-recreate")
		}
		options.Configuration.Arguments = maps.Clone(c.Arguments)
		if options.Configuration.Arguments == nil {
			options.Configuration.Arguments = map[string][]string{}
		}
		options.Configuration.Arguments["deploy"] = args
	}
	in.Options = &options
	if state.Done != nil {
		done = state.Done
	}
	return done, nil
}

// withSecrets adds the Compose file of the Stack's secrets to a command.
func withSecrets(in execution, dir string, base []string) ([]string, error) {
	if in.Options == nil {
		return base, nil
	}
	raw := in.Options.Configuration.secretsFile()
	if raw == nil {
		return base, nil
	}
	p := filepath.Join(dir, "wemanageit-secrets.yaml")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		return nil, err
	}
	return append(base, "--file", p), nil
}

// unmasked leaves the directory out of what is hidden in output.
func unmasked(variables map[string]string) []string {
	out := []string{}
	for k, v := range variables {
		if k != folderVariable || !strings.HasPrefix(v, "/") {
			out = append(out, v)
		}
	}
	return out
}
