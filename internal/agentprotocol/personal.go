package agentprotocol

import (
	"encoding/json"
	"errors"
)

// ErrPersonal is work a personal device (docs/DEVICES.md) is not given.
var ErrPersonal = errors.New("This is a personal device, so Core does not do this kind of work on it")

// ObserveOff are the collection settings that stop collecting.
const ObserveOff = `{"metricsIntervalSeconds":0,"logs":"off"}`

// DeviceOwnership is the argument of DeviceOwnershipWrite.
type DeviceOwnership struct {
	Personal bool `json:"personal"`
}

// PersonalTunnel reports whether a task opens a tunnel, which a personal
// device allows only to the screen its person shares: whoever asks this has
// to know that the tunnel is for that.
func PersonalTunnel(t Task) bool {
	var spec struct{ Mode string }
	return t.Kind == "terminal" && json.Unmarshal(t.Body, &spec) == nil && spec.Mode == "tcp"
}

// PersonalRefuses says why a personal device is not given a task, or nil.
// Core asks it for every task it queues and hands over, and the agent asks
// it again. Everything that is not listed is refused, so patches, scripts,
// terminals, files, software, containers, backups, discovery and whatever is
// added later are, until somebody decides otherwise here.
// docs/DEVICES.md has the same list for people.
func PersonalRefuses(t Task) error {
	switch t.Kind {
	case DeviceTask, "stats", "os-check", NativeUpgradeTask:
		return nil
	case "host":
		if t.Action == "status" || t.Action == "identity" || t.Action == "disks" {
			return nil
		}
	case ObserveConfigTask:
		if string(t.Body) == ObserveOff {
			return nil
		}
	}
	return ErrPersonal
}
