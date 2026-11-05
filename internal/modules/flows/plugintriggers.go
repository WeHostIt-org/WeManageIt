package flows

import "context"

// pluginTrigger runs a plugin trigger node at the start of a run: the
// items its poll, webhook or event brought.
func (r *graphRun) pluginTrigger(_ context.Context, c *NodeCall, _ apiNode) ([][]Item, error) {
	return one(c.input0()), nil
}
