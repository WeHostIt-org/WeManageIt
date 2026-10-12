// Command standin serves the Pangolin Integration API stand-in for the
// browser suite: it prints one JSON line with its API address, CA and
// keys, then serves until stdin closes.
package main

import (
	"encoding/json"
	"io"
	"os"

	"wemanageit/internal/modules/pangolin/pangolintest"
)

func main() {
	s := pangolintest.New()
	defer s.Close()
	s.SeedDemo()
	_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"url": s.API(), "ca": s.CA(), "key": "org-key", "org": "acme"})
	_, _ = io.Copy(io.Discard, os.Stdin)
}
