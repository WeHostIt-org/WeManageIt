package agent

import (
	"fmt"
	"net/netip"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// Windows writes sign-ins and changes to accounts in its Security log, in
// its own language and with a page of text each. Detections need one line
// that always reads the same, so the agent writes it from the event's
// values. Each starts with "Windows ".

// signInSource follows only these events of the Security log.
const signInSource = "signins"

// signInsToo reports whether a server with the default log sources also
// sends its sign-ins: not a workstation, whose owner's comings and goings
// are nobody's business, and not when the Security log is a source anyway.
func (o *observer) signInsToo(cfg observeConfig) bool {
	if o.c.config.Profile == agentprotocol.ProfileWorkstation {
		return false
	}
	for _, s := range cfg.Sources {
		for _, ch := range s.Channels {
			if strings.EqualFold(ch, "Security") {
				return false
			}
		}
	}
	return true
}

// signInQuery selects the events after a record: failed sign-ins, those of
// people at the computer or over Remote Desktop (services and file shares
// sign in all the time), and changes to accounts, groups and the log. The
// log service takes at most about 20 conditions in one query.
func signInQuery(last int64) string {
	after := fmt.Sprintf("EventRecordID>%d and ", last)
	return "*[System[" + after + "(EventID=1102 or EventID=4625 or EventID=4719 or EventID=4720 or EventID=4724 or EventID=4726 or EventID=4728 or EventID=4732 or EventID=4740 or EventID=4756)]]" +
		" or *[System[" + after + "EventID=4624] and EventData[Data[@Name='LogonType']='2' or Data[@Name='LogonType']='10' or Data[@Name='LogonType']='11']]"
}

var signInTypes = map[string]string{"2": "at the computer", "3": "over the network", "4": "as a scheduled task", "5": "as a service", "7": "by unlocking", "8": "over the network",
	"10": "over Remote Desktop", "11": "at the computer", "13": "by unlocking"}

var signInFailures = map[string]string{"0xc000006a": "wrong password", "0xc0000064": "no such account", "0xc0000234": "the account is locked", "0xc0000072": "the account is off",
	"0xc0000071": "the password has expired", "0xc0000224": "the password must be changed", "0xc0000193": "the account has expired", "0xc000006f": "outside the allowed hours",
	"0xc0000070": "not allowed from this computer", "0xc000015b": "not allowed to sign in this way"}

// signInGroups are the groups that give power over a computer or domain,
// by the end of their identifier, since their names are translated.
var signInGroups = map[string]string{"S-1-5-32-544": "Administrators", "S-1-5-32-551": "Backup Operators", "S-1-5-32-555": "Remote Desktop Users", "S-1-5-32-578": "Hyper-V Administrators",
	"S-1-5-32-580": "Remote Management Users", "S-1-5-32-548": "Account Operators", "S-1-5-32-549": "Server Operators", "-512": "Domain Admins", "-518": "Schema Admins", "-519": "Enterprise Admins"}

// signInLine is an event as one line, or nothing for any other event. What
// a stranger chooses (the account's name) comes last, so that it cannot
// stand in for the address.
func signInLine(provider, id string, d map[string]string) string {
	account := func(prefix string) string {
		name, domain := d[prefix+"UserName"], d[prefix+"DomainName"]
		if domain != "" && name != "" {
			name = domain + `\` + name
		}
		return cutName(name)
	}
	if provider == "Service Control Manager" && id == "7045" {
		return fmt.Sprintf("Windows service installed: %s, runs %s as %s", cutName(d["ServiceName"]), cutName(d["ImagePath"]), cutName(d["AccountName"]))
	}
	if id == "1102" && provider == "Microsoft-Windows-Eventlog" {
		return "Windows Security log cleared by " + account("Subject")
	}
	if provider != "Microsoft-Windows-Security-Auditing" {
		return ""
	}
	by := " by " + account("Subject")
	switch id {
	case "4624", "4625":
		from := "this computer"
		if a, err := netip.ParseAddr(d["IpAddress"]); err == nil && !a.IsLoopback() && !a.IsUnspecified() {
			from = a.Unmap().WithZone("").String()
		}
		how := signInTypes[d["LogonType"]]
		if how == "" {
			how = "another way"
		}
		if id == "4624" {
			// Windows signs in its own accounts for drawing the screen.
			if d["TargetDomainName"] == "Window Manager" || d["TargetDomainName"] == "Font Driver Host" {
				return ""
			}
			return fmt.Sprintf("Windows sign-in succeeded from %s %s for %s", from, how, account("Target"))
		}
		why := signInFailures[strings.ToLower(d["SubStatus"])]
		if why == "" {
			why = signInFailures[strings.ToLower(d["Status"])]
		}
		if why == "" {
			why = "refused"
		}
		return fmt.Sprintf("Windows sign-in failed from %s %s (%s) for %s", from, how, why, account("Target"))
	case "4719":
		return "Windows audit policy changed" + by
	case "4720":
		return "Windows account created: " + account("Target") + by
	case "4724":
		return "Windows password reset for " + account("Target") + by
	case "4726":
		return "Windows account deleted: " + account("Target") + by
	case "4740":
		// The domain's place holds the computer that the attempts came from.
		return fmt.Sprintf("Windows account locked out: %s, after attempts from %s", cutName(d["TargetUserName"]), cutName(d["TargetDomainName"]))
	case "4728", "4732", "4756":
		sid := d["TargetSid"]
		group := signInGroups[sid]
		if strings.HasPrefix(sid, "S-1-5-21-") {
			group = signInGroups[sid[strings.LastIndex(sid, "-"):]]
		}
		kind := "powerful group"
		if group == "" {
			kind, group = "group", cutName(d["TargetUserName"])
		}
		member := d["MemberName"]
		if member == "" {
			member = d["MemberSid"]
		}
		return fmt.Sprintf("Windows %s %s has a new member: %s%s", kind, group, cutName(member), by)
	}
	return ""
}

// cutName keeps a name to one short line.
func cutName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "unknown"
	}
	if r := []rune(s); len(r) > 256 {
		s = string(r[:256])
	}
	return s
}
