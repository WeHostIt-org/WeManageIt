package firewall

import (
	"net/http"
	"slices"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwdevice"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/platform"
)

// Where an engine is reached.
const (
	EngineOnServer = "server" // through a Server's agent
	EngineOnDevice = "device" // through a connection to an appliance or cloud account
	EngineByLogs   = "logs"   // only its log lines arrive
	EngineByModule = "module" // through another module or integration
)

// Engine describes a firewall engine: its support tier, how it is reached,
// what this version can do with it, and how fresh its data is. What a
// Server's own engine can do now is in that Server's state.
type Engine struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Tier         int      `json:"tier"`
	Available    bool     `json:"available"`
	Capabilities []string `json:"capabilities"`
	Freshness    string   `json:"freshness"`
	Reached      string   `json:"reached"`
}

var (
	reads  = []string{agentprotocol.CapDetect, agentprotocol.CapReadState}
	writes = []string{agentprotocol.CapDiff, agentprotocol.CapApply, agentprotocol.CapRollback}
)

func caps(lists ...[]string) []string { return slices.Concat(lists...) }

func one(list ...string) []string { return list }

// Engines is the engine catalog (docs/FIREWALL-ENGINES.md).
var Engines = append([]Engine{
	{agentprotocol.EngineNftables, "nftables", 1, true, caps(reads, one(agentprotocol.CapReadLogs, agentprotocol.CapStream, agentprotocol.CapValidate), writes), "live", EngineOnServer},
	{agentprotocol.EngineUFW, "UFW", 1, true, caps(reads, one(agentprotocol.CapReadLogs, agentprotocol.CapStream), writes), "live", EngineOnServer},
	{agentprotocol.EngineIptables, "iptables", 1, true, caps(reads, one(agentprotocol.CapReadLogs, agentprotocol.CapStream, agentprotocol.CapValidate), writes), "live", EngineOnServer},
	{agentprotocol.EngineIp6tables, "ip6tables", 1, true, caps(reads, one(agentprotocol.CapStream)), "live, changed together with iptables", EngineOnServer},
	{agentprotocol.EngineFirewalld, "firewalld", 1, true, caps(reads, one(agentprotocol.CapStream), writes), "live", EngineOnServer},
	{fwrules.Windows, "Windows Firewall", 1, true, caps(reads, one(agentprotocol.CapReadLogs), writes), "live", EngineOnServer},
	{fwrules.CSF, "CSF/LFD", 1, true, caps(one(agentprotocol.CapDetect, agentprotocol.CapStream, agentprotocol.CapValidate), writes), "live, read as iptables", EngineOnServer},
	{fwrules.APF, "APF/BFD", 1, true, caps(one(agentprotocol.CapDetect, agentprotocol.CapStream, agentprotocol.CapValidate), writes), "live, read as iptables", EngineOnServer},
	{agentprotocol.EngineDocker, "Docker chains", 1, true, caps(reads, one(agentprotocol.CapStream)), "live, changed through a rule set for containers", EngineOnServer},
	{agentprotocol.EngineProxmox, "Proxmox VE firewall", 1, true, caps(reads, one(agentprotocol.CapReadLogs)), "live", EngineOnServer},
	{agentprotocol.EngineFail2ban, "Fail2ban", 1, true, one(agentprotocol.CapDetect, agentprotocol.CapReadBans, agentprotocol.CapBan, agentprotocol.CapUnban), "every 5 minutes (Fail2ban module)", EngineByModule},
	{agentprotocol.EngineCrowdSec, "CrowdSec", 1, true, one(agentprotocol.CapDetect, agentprotocol.CapReadBans, agentprotocol.CapBan, agentprotocol.CapUnban), "as the CrowdSec integration reports", EngineByModule},
	{"sshguard", "sshguard", 1, false, []string{}, "", EngineOnServer},
	{"traefik", "Traefik access logs", 2, true, one(agentprotocol.CapDetect, agentprotocol.CapReadLogs), "live", EngineOnServer},
	{"pangolin", "Pangolin (its Traefik)", 2, true, one(agentprotocol.CapDetect, agentprotocol.CapReadLogs), "live", EngineOnServer},
	{"cloudflare", "Cloudflare", 2, true, one(agentprotocol.CapReadState, agentprotocol.CapReadLogs, agentprotocol.CapBan, agentprotocol.CapUnban), "every 5 minutes by default (Cloudflare's API limits)", EngineByModule},
	{"pf", "pf", 2, false, []string{}, "", EngineOnServer},
	{"syslog", "Syslog, CEF and JSON log input", 3, true, one(agentprotocol.CapReadLogs), "as its lines arrive", EngineByLogs},
}, deviceEngines()...)

// deviceEngines are the appliances and cloud firewalls.
func deviceEngines() []Engine {
	out := []Engine{}
	for _, id := range fwrules.DeviceEngines {
		fresh := "every 10 minutes, or at once with Read Now"
		if fwdevice.Cloud(id) {
			fresh += " (its provider's API limits)"
		}
		out = append(out, Engine{id, fwrules.DeviceName(id), 2, true, caps(one(agentprotocol.CapReadState), writes), fresh, EngineOnDevice})
	}
	return out
}

func (m *Module) engines(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, Engines)
}
