// Command clients regenerates the TypeScript, Rust and Python client
// libraries and the wmi CLI's operation catalog from the API catalog, and
// the VS Code extension's schemas of definition files. Run it from the repository root after changing routes.
package main

import (
	"log/slog"
	"os"

	"wemanageit/internal/definitions"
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
	if err := os.MkdirAll("clients/vscode/schemas", 0755); err != nil {
		slog.Error("Creating the schemas directory failed", "error", err)
		os.Exit(1)
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			slog.Error("Writing a client file failed", "path", path, "error", err)
			os.Exit(1)
		}
	}
}
