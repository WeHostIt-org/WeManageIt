package stacks

import (
	"os"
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
		if len(in.gitFiles) > 0 {
			files = in.gitFiles
		} else if c.Source == "host" {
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
		values = parseEnv(c.EnvFile)
		for k, v := range in.Options.Variables {
			values[k] = v
		}
	}
	return s.CheckCompose(in.Environment.Name, files, values)
}
