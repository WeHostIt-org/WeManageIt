package secanalytics

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// MITRE ATT&CK coverage (phase SA5): which techniques the detection rules
// cover, which of them had hits, and where the gaps are. The catalogue is
// the part of the ATT&CK Enterprise matrix that can happen on Linux
// Servers, containers and WeManageIt itself, from Initial Access to Impact;
// Reconnaissance and Resource Development happen outside your Servers and
// are left out. ATT&CK is a registered trademark of The MITRE Corporation;
// technique names are from its public matrix.

// Technique is an ATT&CK technique of the catalogue.
type Technique struct {
	ID   string
	Name string
}

// Tactic is an ATT&CK tactic with its techniques, in matrix order.
type Tactic struct {
	ID         string
	Name       string
	Techniques []Technique
}

var (
	tValidAccounts     = Technique{"T1078", "Valid Accounts"}
	tExternalRemote    = Technique{"T1133", "External Remote Services"}
	tScheduledTask     = Technique{"T1053", "Scheduled Task/Job"}
	tAccountManip      = Technique{"T1098", "Account Manipulation"}
	tSystemProcess     = Technique{"T1543", "Create or Modify System Process"}
	tAutostart         = Technique{"T1547", "Boot or Logon Autostart Execution"}
	tElevation         = Technique{"T1548", "Abuse Elevation Control Mechanism"}
	tHijackFlow        = Technique{"T1574", "Hijack Execution Flow"}
	tDeployContainer   = Technique{"T1610", "Deploy Container"}
	tCreateAccount     = Technique{"T1136", "Create Account"}
	tEventTriggered    = Technique{"T1546", "Event Triggered Execution"}
	tBootScripts       = Technique{"T1037", "Boot or Logon Initialization Scripts"}
	tServerSoftware    = Technique{"T1505", "Server Software Component"}
	tEscapeToHost      = Technique{"T1611", "Escape to Host"}
	tExploitPrivEsc    = Technique{"T1068", "Exploitation for Privilege Escalation"}
	tExploitPublic     = Technique{"T1190", "Exploit Public-Facing Application"}
	tCompromiseBinary  = Technique{"T1554", "Compromise Host Software Binary"}
	tImplantImage      = Technique{"T1525", "Implant Internal Image"}
	tModifyAuthProcess = Technique{"T1556", "Modify Authentication Process"}
)

// AttackMatrix is the catalogue, in the matrix's order.
var AttackMatrix = []Tactic{
	{"TA0001", "Initial Access", []Technique{tExploitPublic, tExternalRemote, tValidAccounts, {"T1195", "Supply Chain Compromise"}, {"T1199", "Trusted Relationship"}, {"T1566", "Phishing"}}},
	{"TA0002", "Execution", []Technique{{"T1059", "Command and Scripting Interpreter"}, tDeployContainer, {"T1609", "Container Administration Command"}, tScheduledTask, {"T1072", "Software Deployment Tools"}, {"T1203", "Exploitation for Client Execution"}}},
	{"TA0003", "Persistence", []Technique{tAccountManip, tCreateAccount, tScheduledTask, tSystemProcess, tAutostart, tBootScripts, tEventTriggered, tServerSoftware, tCompromiseBinary, tImplantImage, tValidAccounts, tExternalRemote, tModifyAuthProcess}},
	{"TA0004", "Privilege Escalation", []Technique{tElevation, tEscapeToHost, tExploitPrivEsc, tSystemProcess, tAutostart, tScheduledTask, tAccountManip, tHijackFlow, tValidAccounts}},
	{"TA0005", "Defense Evasion", []Technique{{"T1070", "Indicator Removal"}, {"T1562", "Impair Defenses"}, {"T1222", "File and Directory Permissions Modification"}, {"T1036", "Masquerading"}, {"T1014", "Rootkit"}, {"T1564", "Hide Artifacts"}, {"T1027", "Obfuscated Files or Information"}, {"T1612", "Build Image on Host"}, tDeployContainer, tElevation, tHijackFlow, tValidAccounts, tModifyAuthProcess}},
	{"TA0006", "Credential Access", []Technique{{"T1110", "Brute Force"}, {"T1552", "Unsecured Credentials"}, {"T1003", "OS Credential Dumping"}, {"T1555", "Credentials from Password Stores"}, tModifyAuthProcess, {"T1040", "Network Sniffing"}, {"T1528", "Steal Application Access Token"}, {"T1539", "Steal Web Session Cookie"}}},
	{"TA0007", "Discovery", []Technique{{"T1046", "Network Service Discovery"}, {"T1082", "System Information Discovery"}, {"T1083", "File and Directory Discovery"}, {"T1087", "Account Discovery"}, {"T1613", "Container and Resource Discovery"}, {"T1049", "System Network Connections Discovery"}, {"T1057", "Process Discovery"}}},
	{"TA0008", "Lateral Movement", []Technique{{"T1021", "Remote Services"}, {"T1570", "Lateral Tool Transfer"}, {"T1210", "Exploitation of Remote Services"}, {"T1563", "Remote Service Session Hijacking"}}},
	{"TA0009", "Collection", []Technique{{"T1005", "Data from Local System"}, {"T1560", "Archive Collected Data"}, {"T1074", "Data Staged"}, {"T1119", "Automated Collection"}}},
	{"TA0011", "Command and Control", []Technique{{"T1071", "Application Layer Protocol"}, {"T1571", "Non-Standard Port"}, {"T1572", "Protocol Tunneling"}, {"T1090", "Proxy"}, {"T1105", "Ingress Tool Transfer"}, {"T1095", "Non-Application Layer Protocol"}}},
	{"TA0010", "Exfiltration", []Technique{{"T1041", "Exfiltration Over C2 Channel"}, {"T1048", "Exfiltration Over Alternative Protocol"}, {"T1567", "Exfiltration Over Web Service"}, {"T1030", "Data Transfer Size Limits"}, {"T1029", "Scheduled Transfer"}}},
	{"TA0040", "Impact", []Technique{{"T1485", "Data Destruction"}, {"T1486", "Data Encrypted for Impact"}, {"T1490", "Inhibit System Recovery"}, {"T1489", "Service Stop"}, {"T1496", "Resource Hijacking"}, {"T1498", "Network Denial of Service"}, {"T1499", "Endpoint Denial of Service"}, {"T1531", "Account Access Removal"}, {"T1565", "Data Manipulation"}}},
}

// CoverageRule is a rule tagged with a technique.
type CoverageRule struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	// Tag is the technique or sub-technique the rule names, such as
	// T1548.003.
	Tag     string `json:"tag"`
	Hits30d int    `json:"hits30d"`
}

// CoverageTechnique is a technique and the rules covering it.
type CoverageTechnique struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Status is covered (an enabled rule), drafted (rules, none enabled)
	// or gap (no rule).
	Status  string         `json:"status"`
	Enabled int            `json:"enabled"`
	Rules   []CoverageRule `json:"rules"`
	Hits30d int            `json:"hits30d"`
}

// CoverageTactic is a tactic's column.
type CoverageTactic struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Techniques []CoverageTechnique `json:"techniques"`
	Covered    int                 `json:"covered"`
}

// CoverageTotals count distinct techniques of the catalogue.
type CoverageTotals struct {
	Techniques int `json:"techniques"`
	Covered    int `json:"covered"`
	Drafted    int `json:"drafted"`
	Gaps       int `json:"gaps"`
	WithHits   int `json:"withHits"`
}

// Coverage is the ATT&CK view, with hits of the Servers the reader may
// read in the last 30 days.
type Coverage struct {
	Tactics []CoverageTactic `json:"tactics"`
	// Other are techniques rules name that the catalogue leaves out.
	Other  []CoverageTechnique `json:"other"`
	Totals CoverageTotals      `json:"totals"`
}

// parentTechnique is a technique ID without its sub-technique.
func parentTechnique(id string) string {
	if i := strings.IndexByte(id, '.'); i > 0 {
		return id[:i]
	}
	return id
}

// coverage builds the view from rules (with their 30-day hits in scope).
func coverage(rules []Rule, hits map[string]int) Coverage {
	by := map[string][]CoverageRule{}
	for _, r := range rules {
		for _, tag := range r.Mitre {
			p := parentTechnique(tag)
			by[p] = append(by[p], CoverageRule{ID: r.ID, Name: r.Name, State: r.State, Tag: tag, Hits30d: hits[r.ID]})
		}
	}
	tech := func(t Technique) CoverageTechnique {
		ct := CoverageTechnique{ID: t.ID, Name: t.Name, Rules: by[t.ID], Status: "gap"}
		if ct.Rules == nil {
			ct.Rules = []CoverageRule{}
		}
		for _, r := range ct.Rules {
			ct.Hits30d += r.Hits30d
			if r.State == "enabled" || r.State == "tuned" {
				ct.Enabled++
			}
		}
		switch {
		case ct.Enabled > 0:
			ct.Status = "covered"
		case len(ct.Rules) > 0:
			ct.Status = "drafted"
		}
		sort.Slice(ct.Rules, func(i, j int) bool { return ct.Rules[i].Name < ct.Rules[j].Name })
		return ct
	}
	out := Coverage{Tactics: []CoverageTactic{}, Other: []CoverageTechnique{}}
	known := map[string]CoverageTechnique{}
	for _, ta := range AttackMatrix {
		col := CoverageTactic{ID: ta.ID, Name: ta.Name, Techniques: []CoverageTechnique{}}
		for _, t := range ta.Techniques {
			ct := tech(t)
			if ct.Status == "covered" {
				col.Covered++
			}
			col.Techniques = append(col.Techniques, ct)
			known[t.ID] = ct
		}
		out.Tactics = append(out.Tactics, col)
	}
	for _, ct := range known {
		out.Totals.Techniques++
		switch ct.Status {
		case "covered":
			out.Totals.Covered++
		case "drafted":
			out.Totals.Drafted++
		default:
			out.Totals.Gaps++
		}
		if ct.Hits30d > 0 {
			out.Totals.WithHits++
		}
	}
	var other []string
	for id := range by {
		if _, ok := known[id]; !ok {
			other = append(other, id)
		}
	}
	sort.Strings(other)
	for _, id := range other {
		out.Other = append(out.Other, tech(Technique{ID: id}))
	}
	return out
}

func (m *Module) coverageView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the coverage")
		return
	}
	rules, err := m.readRules(ctx, sc, "")
	if err != nil {
		platform.Error(w, 500, "Could not read the coverage")
		return
	}
	hits := map[string]int{}
	rows, err := m.DB.Query(ctx, `SELECT d.rule_id::text,count(*) FROM sec_detections d WHERE d.detected_at >= $1 AND NOT d.false_positive
 AND (d.environment_id::text = ANY($2) OR ($3 AND d.environment_id IS NULL)) GROUP BY 1`, m.now().Add(-30*24*time.Hour), sc.Envs, sc.All)
	if err != nil {
		platform.Error(w, 500, "Could not read the coverage")
		return
	}
	for rows.Next() {
		var id string
		var n int
		if rows.Scan(&id, &n) == nil {
			hits[id] = n
		}
	}
	rows.Close()
	platform.JSON(w, 200, coverage(rules, hits))
}
