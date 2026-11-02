package agentprotocol

// StackDriftTask reads a Git Stack's directory on the Server, read-only,
// for config drift: the commit it holds and the Git blob hash of each
// tracked file, so Core compares them with the repository without file
// contents leaving the Server.
const StackDriftTask = "stack-drift"

// StackDriftRequest is the body of a "stack-drift" task. The directory is
// WorkingDirectory (the repository root of an adopted Stack, below the
// Server's WMI_STACK_DIRS) or the Stack's project directory in the
// projects directory (WMI_PROJECTS; EnvironmentID names Core's own
// per-Server subdirectory and is empty on agents).
type StackDriftRequest struct {
	Project          string `json:"project"`
	EnvironmentID    string `json:"environmentId,omitempty"`
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	// Paths are repository paths to hash; EnvFiles are env files to read
	// key by key, each value as HMAC-SHA256 with Nonce (hex), so values are
	// compared without being sent.
	Paths    []string `json:"paths"`
	EnvFiles []string `json:"envFiles,omitempty"`
	Nonce    string   `json:"nonce"`
	// Read returns one tracked file's content instead (for a diff view);
	// ReadEnv masks its values first.
	Read    string `json:"read,omitempty"`
	ReadEnv bool   `json:"readEnv,omitempty"`
}

// Hash values in StackDriftResult.Files besides a Git blob SHA-1.
const (
	DriftMissing  = "missing"
	DriftTooLarge = "too-large"
	DriftDir      = "directory"
)

// StackDriftResult answers a "stack-drift" task.
type StackDriftResult struct {
	Directory string `json:"directory"`
	// Commit is the commit the directory holds, from WeManageIt's manifest
	// (Source "manifest") or a Git checkout's .git (Source "git").
	Commit string `json:"commit,omitempty"`
	Source string `json:"source,omitempty"`
	// Files maps each requested path to its Git blob SHA-1 or one of the
	// Drift* values; an error reading one is "error: …".
	Files map[string]string `json:"files"`
	// Env maps each env file found to its keys' value HMACs.
	Env     map[string]map[string]string `json:"env,omitempty"`
	Content *string                      `json:"content,omitempty"`
	Error   string                       `json:"error,omitempty"`
}
