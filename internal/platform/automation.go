package platform

import "context"

type automationKey struct{}

// WithAutomation marks ctx as a call an automation makes into Core's own
// API as a person (a Work webhook or alert intake): source names it, such
// as work.hook:<id>. Only Core sets it, in process. Audit entries made
// under it name the source next to the person.
func WithAutomation(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, automationKey{}, source)
}

// Automation is the automation that made the call under ctx, if one did.
func Automation(ctx context.Context) string {
	s, _ := ctx.Value(automationKey{}).(string)
	return s
}
