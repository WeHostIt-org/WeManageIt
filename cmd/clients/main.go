// Command clients regenerates the TypeScript and Rust client libraries from
// the API catalog. Run it from the repository root after changing routes.
package main

import (
	"log"
	"os"
	"wemanageit/internal/modules/api"
)

func main() {
	for path, content := range map[string]string{
		"clients/typescript/src/generated.ts": api.NodeClient(),
		"clients/rust/src/operations.rs":      api.RustClient(),
	} {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			log.Fatal(err)
		}
	}
}
