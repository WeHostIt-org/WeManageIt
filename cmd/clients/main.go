// Command clients regenerates the TypeScript, Rust and Python client
// libraries and the wmi CLI's operation catalog from the API catalog, the
// VS Code extension's schemas of definition files, and the Terraform
// provider's and Ansible collection's resources. Run it from the repository root after changing routes.
package main

import (
	"log/slog"
	"os"
	"path/filepath"

	"wemanageit/internal/definitions"
	"wemanageit/internal/integrations"
	"wemanageit/internal/modules/api"
)

func main() {
	files := map[string]string{
		"clients/typescript/src/generated.ts":      api.NodeClient(),
		"clients/rust/src/operations.rs":           api.RustClient(),
		"clients/rust/src/models.rs":               api.RustModels(),
		"clients/python/wemanageit/_operations.py": api.PythonClient(),
		"internal/cli/operations.json":             api.OperationsJSON(),
	}
	for name, body := range definitions.EditorSchemas() {
		files["clients/vscode/schemas/"+name] = string(body)
	}
	for path, content := range integrations.Files() {
		files[path] = content
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			slog.Error("Creating a directory failed", "path", path, "error", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			slog.Error("Writing a client file failed", "path", path, "error", err)
			os.Exit(1)
		}
	}
}
