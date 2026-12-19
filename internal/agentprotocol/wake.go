package agentprotocol

// WakeTask sends a Wake-on-LAN magic packet from a server to a machine on
// its own network (Remote Access, a connection's Wake). The agent needs
// -jump, like reaching hosts behind it, and sends only to broadcast
// addresses of its own private networks (docs/REMOTE-ACCESS.md, "Wake On
// LAN").
const WakeTask = "wake-on-lan"

// Wake is the body of a WakeTask.
type Wake struct {
	// MAC is the machine's network card, six bytes in colon form.
	MAC string `json:"mac"`
}

// WakeResult says where the packet went: the broadcast addresses, with
// port 9.
type WakeResult struct {
	Sent []string `json:"sent"`
}
