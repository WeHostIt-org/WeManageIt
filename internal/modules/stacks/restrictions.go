package stacks

import (
	"os"
	"strings"
)

// checkRestrictions applies the environment's security restrictions to the
// Compose files a deployment uses, with the stack's env file and bound
// variables for interpolation (bound variables win, as in the run).
func checkRestrictions(in execution) error {
	s := in.Environment.Security
	if !s.Any() {
		return nil
	}
	files, values := []string{in.Definition}, map[string]string{}
	if in.Options != nil {
		c := in.Options.Configuration
		if c.Source == "host" {
			files = nil
			for _, p := range c.HostFiles {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				files = append(files, string(b))
			}
		} else {
			for _, f := range c.Files {
				files = append(files, f.Content)
			}
		}
		for _, line := range strings.Split(c.EnvFile, "\n") {
			line = strings.TrimSpace(line)
			if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
				values[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
		for k, v := range in.Options.Variables {
			values[k] = v
		}
	}
	return s.CheckCompose(in.Environment.Name, files, values)
}
