package agentprotocol

// ComposeV3Task runs a Compose bundle like "compose-v2", from a Core that
// may set a Stack command in it (stacks.ExecutionOptions.Run): a program
// of the person's choosing run in the Stack's working directory instead
// of Compose. Core sends a run with a Stack command only as this kind, so
// an agent predating Stack commands refuses it ("Unknown agent
// operation") instead of running Compose in its place.
const ComposeV3Task = "compose-v3"

// StackCommandsTask reads a Stack's working directory, read-only and only
// below the agent's WMI_STACK_DIRS, for scripts to suggest as Stack
// commands (stacks.DetectCommands). Nothing is run.
const StackCommandsTask = "stack-commands"

// StackCommandsRequest is the body of a "stack-commands" task.
type StackCommandsRequest struct {
	Directory string `json:"directory"`
}
