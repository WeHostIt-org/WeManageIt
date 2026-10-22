package platform

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// LoadEnvFile sets environment variables from a file of KEY=VALUE lines,
// for native installations whose service manager has no environment of
// its own (a Windows service, launchd) or should share one file. Blank
// lines and lines starting with # are skipped, "export " is allowed
// before a key, and a value may be wrapped in single or double quotes.
// Variables already set win over the file, so a service manager or shell
// can still override one. It returns the names it set.
func LoadEnvFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var set []string
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 1; s.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(s.Text(), "\xEF\xBB\xBF"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t\"'") {
			return set, fmt.Errorf("%s:%d: expected KEY=VALUE", path, n)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err = os.Setenv(key, value); err != nil {
			return set, err
		}
		set = append(set, key)
	}
	return set, s.Err()
}

// EnvFileArg finds --env-file FILE (or --env-file=FILE) in args, falling
// back to WMI_ENV_FILE.
func EnvFileArg(args []string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--env-file="); ok {
			return v
		}
		if a == "--env-file" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return os.Getenv("WMI_ENV_FILE")
}
