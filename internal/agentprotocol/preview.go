package agentprotocol

// Website previews run as containers on a server's preview network. Core
// reaches them only through the "preview-http" task, which the agent
// answers for containers labelled as the preview the task names.
const (
	// PreviewTask relays a GET or HEAD to a preview: Action is the preview
	// ID, Project the container, Path the request path with its query.
	PreviewTask = "preview-http"
	// PreviewLabel holds a preview container's preview ID.
	PreviewLabel = "wemanageit.preview"
	// PreviewPortLabel is the port the site listens on in the container.
	PreviewPortLabel = "wemanageit.preview.port"
	// PreviewNetwork is the internal network previews run on: no route out.
	PreviewNetwork = "wmi-previews"
)
