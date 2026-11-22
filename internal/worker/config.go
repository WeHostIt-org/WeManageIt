package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// FileConfig is a worker's configuration file:
//
//	url: https://manage.example.org
//	tokenFile: /run/secrets/wmi-worker-token   # or token: wmw_…
//	name: gpu-1
//	dir: /var/lib/wmi-worker
//	caFile: /etc/wmi/core-ca.pem
type FileConfig struct {
	URL       string `yaml:"url"`
	Token     string `yaml:"token"`
	TokenFile string `yaml:"tokenFile"`
	Name      string `yaml:"name"`
	Dir       string `yaml:"dir"`
	CAFile    string `yaml:"caFile"`
	Insecure  bool   `yaml:"insecure"`
}

// LoadConfig reads a configuration file; unknown keys are refused, so a
// misspelt one is not silently ignored.
func LoadConfig(path string) (FileConfig, error) {
	var c FileConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err = dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.Token != "" && c.TokenFile != "" {
		return c, fmt.Errorf("%s: give token or tokenFile, not both", path)
	}
	if c.TokenFile != "" {
		b, err := os.ReadFile(c.TokenFile)
		if err != nil {
			return c, err
		}
		c.Token = strings.TrimSpace(string(b))
		if c.Token == "" {
			return c, errors.New(c.TokenFile + " is empty")
		}
	}
	return c, nil
}

// WaitForFile waits until file exists, logging once a minute; "" returns
// at once. The bundled runner's CA file appears once Core has started.
func WaitForFile(ctx context.Context, file string, log io.Writer) error {
	if file == "" {
		return nil
	}
	for i := 0; ; i++ {
		if _, err := os.Stat(file); err == nil {
			return nil
		}
		if i%60 == 0 {
			fmt.Fprintf(log, "Waiting for %s (Core writes it when it starts)\n", file)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Fill sets the options set nowhere else from the file: flags and the
// environment win over it. set names the flags given on the command line.
func (c FileConfig) Fill(o *Options, set map[string]bool) {
	pick := func(flag string, dst *string, v string) {
		if !set[flag] && *dst == "" {
			*dst = v
		}
	}
	pick("url", &o.URL, c.URL)
	pick("token", &o.Token, c.Token)
	pick("name", &o.Name, c.Name)
	pick("dir", &o.Dir, c.Dir)
	pick("ca-file", &o.CAFile, c.CAFile)
	if !set["insecure"] && c.Insecure {
		o.Insecure = true
	}
}
