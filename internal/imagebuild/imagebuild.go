// Package imagebuild runs one Docker image build with the docker CLI: an
// optional pre-build command, `docker build` or `docker buildx build`, and an
// optional push. Core uses it for engines it reaches directly and the agent
// for its own server, so both build the same way.
package imagebuild

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Spec describes a build. Secrets reach the CLI only through its
// environment; they never appear in arguments or output.
type Spec struct {
	// Builder is "buildx" (default) or "docker".
	Builder string `json:"builder"`
	// Context is the build context, relative to the source, or an absolute
	// path on the build host when HostContext is set.
	Context     string `json:"context"`
	HostContext bool   `json:"hostContext,omitempty"`
	// Dockerfile is relative to the context; DockerfileContent, when set,
	// is used instead.
	Dockerfile        string            `json:"dockerfile"`
	DockerfileContent string            `json:"dockerfileContent,omitempty"`
	Args              map[string]string `json:"args,omitempty"`
	Secrets           map[string]string `json:"secrets,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Flags             []string          `json:"flags,omitempty"`
	PreBuild          string            `json:"preBuild,omitempty"`
	// Images are the full references to tag; the first is the main one.
	Images []string `json:"images"`
	Push   bool     `json:"push"`
	// Legacy uses docker build without BuildKit, for engines such as
	// Podman whose Docker-compatible API has no BuildKit sessions. Build
	// secrets need BuildKit, so they are refused.
	Legacy bool `json:"legacy,omitempty"`
}

var (
	secretID = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	argName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	labelKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-/]{0,127}$`)
	imageRef = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]*(/[a-z0-9][a-z0-9._-]*)*:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// flags that would change where output goes or what is read are refused;
// use the build's own settings instead.
var reserved = []string{"--push", "--load", "--output", "-o", "--tag", "-t", "--file", "-f", "--secret", "--build-arg", "--label", "--iidfile", "--metadata-file", "--builder",
	// Contexts, caches and SSH agents read or write the host's files.
	"--build-context", "--cache-to", "--cache-from", "--ssh", "--allow"}

// reservedShort are the reserved flags' one-letter forms, which may be
// written attached to their value (-otype=local) or after other one-letter
// flags (-qo).
const reservedShort = "otf"

// Validate checks a spec before it is saved or run.
func Validate(s Spec) error {
	if s.Builder != "" && s.Builder != "buildx" && s.Builder != "docker" {
		return errors.New("Builder must be buildx or docker")
	}
	if s.HostContext {
		if (!strings.HasPrefix(s.Context, "/") && !filepath.IsAbs(s.Context)) || strings.Contains(s.Context, "..") {
			return errors.New("A context on the server needs an absolute path without ..")
		}
	} else if !relative(s.Context) {
		return errors.New("Use a context inside the repository, such as . or app")
	}
	if s.DockerfileContent == "" && !relative(s.Dockerfile) {
		return errors.New("Use a Dockerfile path inside the context, such as Dockerfile or docker/app.Dockerfile")
	}
	if len(s.DockerfileContent) > 256<<10 || len(s.PreBuild) > 64<<10 {
		return errors.New("The Dockerfile and pre-build command are limited to 256 KiB and 64 KiB")
	}
	for k, v := range s.Args {
		if !argName.MatchString(k) || len(v) > 8192 || strings.ContainsAny(v, "\x00\r\n") {
			return fmt.Errorf("Build argument %q needs a name of letters, digits and _ and a one-line value", k)
		}
	}
	if s.Legacy && len(s.Secrets) > 0 {
		return errors.New("This engine builds without BuildKit, which build secrets need; remove the secrets or build on a Docker engine")
	}
	for k, v := range s.Secrets {
		if !secretID.MatchString(k) || len(v) > 64<<10 || strings.ContainsRune(v, 0) {
			return fmt.Errorf("Secret %q needs an id of letters, digits, ., _ and - and a value up to 64 KiB", k)
		}
	}
	for k, v := range s.Labels {
		if !labelKey.MatchString(k) || len(v) > 1024 || strings.ContainsAny(v, "\x00\r\n") {
			return fmt.Errorf("Label %q is not valid", k)
		}
	}
	if len(s.Flags) > 32 {
		return errors.New("Use at most 32 extra flags")
	}
	for _, f := range s.Flags {
		name, _, _ := strings.Cut(f, "=")
		if !strings.HasPrefix(f, "-") || len(f) > 512 || strings.ContainsAny(f, "\x00\r\n") {
			return fmt.Errorf("Flag %q must start with - and fit on one line", f)
		}
		for _, r := range reserved {
			if name == r {
				return fmt.Errorf("%s is set by the build's own settings", name)
			}
		}
		if !strings.HasPrefix(f, "--") && strings.ContainsAny(name[1:], reservedShort) {
			return fmt.Errorf("%s may name -o, -t or -f, which the build's own settings set; use the long form of other flags", name)
		}
	}
	if len(s.Images) == 0 || len(s.Images) > 16 {
		return errors.New("Give the image 1–16 tags")
	}
	for _, img := range s.Images {
		if !imageRef.MatchString(img) || len(img) > 512 {
			return fmt.Errorf("%q is not a valid image reference with a tag", img)
		}
	}
	return nil
}

func relative(p string) bool {
	if p == "" || p == "." {
		return true
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	return !filepath.IsAbs(p) && !strings.HasPrefix(p, "/") && clean != ".." && !strings.HasPrefix(clean, "../")
}

// Command creates the processes Run starts; tests replace it.
type Command func(ctx context.Context, name string, args ...string) *exec.Cmd

// Run builds in source (the extracted repository or Dockerfile; ignored for
// host contexts). env is the docker CLI environment (DOCKER_HOST, TLS
// settings, DOCKER_CONFIG with registry credentials).
func Run(ctx context.Context, s Spec, source string, env []string, command Command, out io.Writer) error {
	if err := Validate(s); err != nil {
		return err
	}
	if command == nil {
		command = exec.CommandContext
	}
	dir := filepath.Join(source, filepath.FromSlash(s.Context))
	if s.HostContext {
		dir = s.Context
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("The build context %s does not exist on the build host", s.Context)
	}
	dockerfile := filepath.Join(dir, filepath.FromSlash(s.Dockerfile))
	if s.DockerfileContent != "" {
		tmp, err := os.MkdirTemp("", "wmi-dockerfile-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		dockerfile = filepath.Join(tmp, "Dockerfile")
		if err = os.WriteFile(dockerfile, []byte(s.DockerfileContent), 0600); err != nil {
			return err
		}
	}
	if s.PreBuild != "" {
		fmt.Fprintln(out, "Running the pre-build command.")
		if err := run(ctx, command, out, dir, env, "sh", "-c", s.PreBuild); err != nil {
			return fmt.Errorf("The pre-build command failed: %w", err)
		}
	}
	args := []string{"build"}
	if s.Builder != "docker" && !s.Legacy {
		args = []string{"buildx", "build"}
	}
	// The classic builder without BuildKit has no --progress.
	if !s.Legacy {
		args = append(args, "--progress", "plain")
	}
	args = append(args, "--file", dockerfile)
	for _, img := range s.Images {
		args = append(args, "--tag", img)
	}
	for _, k := range sorted(s.Args) {
		args = append(args, "--build-arg", k+"="+s.Args[k])
	}
	for _, k := range sorted(s.Labels) {
		args = append(args, "--label", k+"="+s.Labels[k])
	}
	buildEnv := append([]string{}, env...)
	for i, k := range sorted(s.Secrets) {
		name := fmt.Sprintf("WMI_BUILD_SECRET_%d", i)
		args = append(args, "--secret", "id="+k+",env="+name)
		buildEnv = append(buildEnv, name+"="+s.Secrets[k])
	}
	if s.Legacy {
		buildEnv = append(buildEnv, "DOCKER_BUILDKIT=0")
	} else if s.Builder == "docker" {
		// Secrets need BuildKit; the classic builder ignores them.
		buildEnv = append(buildEnv, "DOCKER_BUILDKIT=1")
	} else if s.Push {
		args = append(args, "--push")
	} else {
		args = append(args, "--load")
	}
	args = append(args, s.Flags...)
	args = append(args, dir)
	fmt.Fprintf(out, "Building %s with %s.\n", strings.Join(s.Images, ", "), map[bool]string{true: "docker build", false: "docker buildx build"}[s.Builder == "docker" || s.Legacy])
	if err := run(ctx, command, out, dir, buildEnv, "docker", args...); err != nil {
		return fmt.Errorf("The build failed: %w", err)
	}
	if s.Push && (s.Builder == "docker" || s.Legacy) {
		for _, img := range s.Images {
			fmt.Fprintf(out, "Pushing %s.\n", img)
			if err := run(ctx, command, out, dir, env, "docker", "push", img); err != nil {
				return fmt.Errorf("Pushing %s failed: %w", img, err)
			}
		}
	}
	if s.Push {
		fmt.Fprintf(out, "Pushed %s.\n", strings.Join(s.Images, ", "))
	} else {
		fmt.Fprintf(out, "Built %s on the build host.\n", strings.Join(s.Images, ", "))
	}
	return nil
}

func sorted(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func run(ctx context.Context, command Command, out io.Writer, dir string, env []string, name string, args ...string) error {
	cmd := command(ctx, name, args...)
	platform.IsolateCommand(cmd)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return errors.New("stopped before it finished")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("exit status %d", exit.ExitCode())
	}
	return err
}

// BaseEnv is the minimal environment for the docker CLI: PATH, a private
// HOME and DOCKER_CONFIG, and what Windows needs.
func BaseEnv(home string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "DOCKER_CONFIG=" + home}
	if runtime.GOOS == "windows" {
		for _, key := range []string{"SystemRoot", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "TEMP", "TMP"} {
			if value := os.Getenv(key); value != "" {
				env = append(env, key+"="+value)
			}
		}
	}
	return env
}
