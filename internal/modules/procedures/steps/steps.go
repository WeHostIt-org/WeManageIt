// Package steps holds the plain types a Procedure is written in. They live
// apart from package procedures so modules that only describe a Procedure
// or offer it targets (backups, which the wmi command-line client also
// builds) do not import what running one needs: Actions, Alerts and,
// through them, the script engines and database drivers.
package steps

// Step is one operation of a stage, on its targets.
type Step struct {
	Action  string   `json:"action"`
	Targets []string `json:"targets"`
	Tags    []string `json:"tags"`
	Image   string   `json:"image,omitempty"`
	// Arguments are an action.run step's inputs for its Actions.
	Arguments map[string]any `json:"arguments,omitempty"`
}

// Stage is a named group of steps.
type Stage struct {
	Name  string `json:"name"`
	Steps []Step `json:"steps"`
}

// Target is something a step can act on.
type Target struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	Tags []string `json:"tags"`
}
