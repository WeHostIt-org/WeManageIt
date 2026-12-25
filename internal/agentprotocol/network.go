package agentprotocol

import "time"

// NetworkFactsTask reads how a server is connected, read-only: its network
// interfaces with their addresses, the routes it uses, and the neighbours
// the kernel has in its ARP and neighbour tables (answer NetworkFacts). It
// runs no command, sends nothing to the network and takes no input. Agents
// that predate it answer "Unknown agent operation".
const NetworkFactsTask = "network-facts"

// Limits of an answer, kept by the agent and checked again by Core.
const (
	MaxNetworkInterfaces = 256
	MaxNetworkAddresses  = 64
	MaxNetworkRoutes     = 512
	MaxNetworkNeighbours = 4096
)

// NetworkFacts answers a NetworkFactsTask. State is one of the exposure
// states (ExposureOK, ExposureUnavailable).
type NetworkFacts struct {
	State      string             `json:"state"`
	Message    string             `json:"message,omitempty"`
	Interfaces []NetworkInterface `json:"interfaces"`
	Routes     []NetworkRoute     `json:"routes"`
	Neighbours []NetworkNeighbour `json:"neighbours"`
	// Truncated says something beyond the limits was left out.
	Truncated bool      `json:"truncated,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

// NetworkInterface is one interface. Virtual ones (bridges, container and
// tunnel devices) have no hardware behind them.
type NetworkInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Up        bool     `json:"up"`
	Virtual   bool     `json:"virtual,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	SpeedMbps int      `json:"speedMbps,omitempty"`
	Addresses []string `json:"addresses"`
}

// NetworkRoute is one route; an empty Gateway is a directly connected
// network.
type NetworkRoute struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway,omitempty"`
	Interface   string `json:"interface"`
	Metric      int    `json:"metric,omitempty"`
}

// NetworkNeighbour is another machine the server has spoken to on a
// directly connected network.
type NetworkNeighbour struct {
	Address   string `json:"address"`
	MAC       string `json:"mac"`
	Interface string `json:"interface"`
}
