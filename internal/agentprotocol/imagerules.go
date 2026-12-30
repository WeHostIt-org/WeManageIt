package agentprotocol

import (
	"slices"
	"time"

	"wemanageit/internal/imageref"
)

// ImageRulesTask gives an agent the supply chain rules for its server
// (docs/SUPPLY-CHAIN.md), so that containers which start without a
// deployment through Core are held to them too: a restart policy after a
// reboot, a command typed on the server, anything while Core is away. The
// body is an ImageRules, the answer an ImageRulesReply. The agent keeps the
// rules and posts what starts to images/started.
const ImageRulesTask = "image-rules"

// What an agent does about a container that starts from an image the rules
// do not accept.
const (
	ImageStartsAllow = "allow" // nothing; the agent does not even look
	ImageStartsWarn  = "warn"  // it tells Core
	ImageStartsStop  = "stop"  // it stops the container
)

// ImageRules are the deploy rules for one server and the images on it that
// meet them.
type ImageRules struct {
	// Revision changes with the rest.
	Revision string `json:"revision"`
	// Mode is one of the ImageStarts values.
	Mode  string      `json:"mode"`
	Rules []ImageRule `json:"rules"`
	// Other is what happens to an image no rule covers: allow, warn or
	// block.
	Other string `json:"other"`
	// Accepted are the IDs of images that meet the rules or that an
	// administrator allowed on this server.
	Accepted []string `json:"accepted"`
}

// ImageRule is a rule's patterns of image names; Mode is warn or block.
type ImageRule struct {
	Name   string   `json:"name"`
	Images []string `json:"images"`
	Mode   string   `json:"mode"`
}

// ImageRulesReply is the agent's answer to an ImageRulesTask.
type ImageRulesReply struct {
	Revision string `json:"revision"`
}

// ImageStart is a container that started from an image the agent's rules do
// not accept.
type ImageStart struct {
	Container string    `json:"container"`
	Name      string    `json:"name"`
	Reference string    `json:"reference"`
	ImageID   string    `json:"imageId"`
	At        time.Time `json:"at"`
	// Decided reports that the agent settled it by itself because Core
	// could not be reached, and Stopped that it stopped the container.
	Decided bool `json:"decided"`
	Stopped bool `json:"stopped"`
}

// ImageStarts is the body of images/started. Core answers with one
// ImageVerdict for each start, in the same order.
type ImageStarts struct {
	Revision string       `json:"revision"`
	Starts   []ImageStart `json:"starts"`
}

// ImageVerdict is what Core says about a start.
type ImageVerdict struct {
	// Accepted reports that the image meets the rules, or only warnings are
	// about it.
	Accepted bool     `json:"accepted"`
	Reasons  []string `json:"reasons"`
}

// ImageVerdicts is Core's answer to images/started.
type ImageVerdicts struct {
	Verdicts []ImageVerdict `json:"verdicts"`
}

// Concerns reports whether the rules have anything to say about an image
// that is not accepted yet: names are the repositories it goes by on the
// server, in full. block says that they refuse it, and rule by which one;
// an empty rule is the setting for images without one.
func (r ImageRules) Concerns(id string, names []string) (concerns, block bool, rule string) {
	if r.Mode != ImageStartsWarn && r.Mode != ImageStartsStop || slices.Contains(r.Accepted, id) {
		return false, false, ""
	}
	covered := false
	for _, x := range r.Rules {
		if !slices.ContainsFunc(names, func(name string) bool {
			return slices.ContainsFunc(x.Images, func(p string) bool { return imageref.Match(p, name) })
		}) {
			continue
		}
		if !covered || !block && x.Mode == "block" {
			rule = x.Name
		}
		covered, block = true, block || x.Mode == "block"
	}
	if covered {
		return true, block, rule
	}
	return r.Other != "allow", r.Other == "block", ""
}
