package kubernetes

import (
	"fmt"
	"slices"
	"strings"
)

// Pod Security Standards (https://kubernetes.io/docs/concepts/security/pod-security-standards/):
// the checks of the baseline and restricted levels, as the cluster's Pod
// Security admission makes them. WeManageIt uses them to show which running
// pods a level would refuse before it is enforced, and to refuse workloads
// in its own writes with a clear reason, since the cluster only warns about
// workloads and refuses their pods later.

// Pod Security levels, from least to most strict.
var podSecurityLevels = []string{"privileged", "baseline", "restricted"}

const pssPrefix = "pod-security.kubernetes.io/"

var (
	baselineCaps = []string{"AUDIT_WRITE", "CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "MKNOD", "NET_BIND_SERVICE",
		"SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYS_CHROOT"}
	safeSysctls = []string{"kernel.shm_rmid_forced", "net.ipv4.ip_local_port_range", "net.ipv4.ip_unprivileged_port_start",
		"net.ipv4.tcp_syncookies", "net.ipv4.ping_group_range", "net.ipv4.ip_local_reserved_ports", "net.ipv4.tcp_keepalive_time",
		"net.ipv4.tcp_fin_timeout", "net.ipv4.tcp_keepalive_intvl", "net.ipv4.tcp_keepalive_probes"}
	restrictedVolumes = []string{"configMap", "csi", "downwardAPI", "emptyDir", "ephemeral", "persistentVolumeClaim", "projected", "secret"}
	seLinuxTypes      = []string{"", "container_t", "container_init_t", "container_kvm_t", "container_engine_t"}
)

// podSpecOf finds the pod spec of a Pod or a workload.
func podSpecOf(o map[string]any) map[string]any {
	if str(o["kind"]) == "Pod" {
		return obj(o["spec"])
	}
	return templateOf(o)
}

func allContainers(ps map[string]any) []map[string]any {
	out := []map[string]any{}
	for _, key := range []string{"initContainers", "containers", "ephemeralContainers"} {
		for _, c := range list(ps[key]) {
			if m := obj(c); m != nil {
				out = append(out, m)
			}
		}
	}
	return out
}

func boolAt(m map[string]any, key string) (bool, bool) {
	b, ok := m[key].(bool)
	return b, ok
}

// podSecurityIssues lists what keeps a pod spec from meeting a level.
func podSecurityIssues(ps map[string]any, level string) []string {
	if ps == nil || level == "" || level == "privileged" {
		return nil
	}
	issues := []string{}
	add := func(format string, args ...any) {
		s := fmt.Sprintf(format, args...)
		if !slices.Contains(issues, s) {
			issues = append(issues, s)
		}
	}
	podSC := obj(ps["securityContext"])
	containers := allContainers(ps)
	// Baseline.
	for _, f := range []string{"hostNetwork", "hostPID", "hostIPC"} {
		if b, _ := boolAt(ps, f); b {
			add("uses %s", f)
		}
	}
	for _, v := range list(ps["volumes"]) {
		if obj(v)["hostPath"] != nil {
			add("mounts a hostPath volume (%s)", str(obj(v)["name"]))
		}
	}
	for _, s := range list(podSC["sysctls"]) {
		if n := str(obj(s)["name"]); !slices.Contains(safeSysctls, n) {
			add("sets the unsafe sysctl %s", n)
		}
	}
	unconfined := func(sc map[string]any, who string) {
		if str(obj(sc["seccompProfile"])["type"]) == "Unconfined" {
			add("%s runs without seccomp (Unconfined)", who)
		}
		if str(obj(sc["appArmorProfile"])["type"]) == "Unconfined" {
			add("%s runs without AppArmor (Unconfined)", who)
		}
		se := obj(sc["seLinuxOptions"])
		if !slices.Contains(seLinuxTypes, str(se["type"])) || str(se["user"]) != "" || str(se["role"]) != "" {
			add("%s sets custom SELinux options", who)
		}
	}
	unconfined(podSC, "the pod")
	for _, c := range containers {
		name := "container " + str(c["name"])
		sc := obj(c["securityContext"])
		if b, _ := boolAt(sc, "privileged"); b {
			add("%s is privileged", name)
		}
		for _, cp := range list(obj(sc["capabilities"])["add"]) {
			if !slices.Contains(baselineCaps, strings.TrimPrefix(str(cp), "CAP_")) {
				add("%s adds the capability %s", name, str(cp))
			}
		}
		for _, p := range list(c["ports"]) {
			if num(obj(p)["hostPort"]) != 0 {
				add("%s uses host port %d", name, num(obj(p)["hostPort"]))
			}
		}
		if pm := str(sc["procMount"]); pm != "" && pm != "Default" {
			add("%s sets procMount %s", name, pm)
		}
		unconfined(sc, name)
	}
	if level != "restricted" {
		return issues
	}
	// Restricted.
	for _, v := range list(ps["volumes"]) {
		ok := false
		for k := range obj(v) {
			if k != "name" && slices.Contains(restrictedVolumes, k) {
				ok = true
			}
		}
		if !ok && obj(v)["hostPath"] == nil {
			add("uses a volume type restricted pods cannot use (%s)", str(obj(v)["name"]))
		}
	}
	podNonRoot, _ := boolAt(podSC, "runAsNonRoot")
	podSeccomp := str(obj(podSC["seccompProfile"])["type"])
	if num(podSC["runAsUser"]) == 0 && podSC["runAsUser"] != nil {
		add("the pod runs as user 0 (root)")
	}
	for _, c := range containers {
		name := "container " + str(c["name"])
		sc := obj(c["securityContext"])
		if b, ok := boolAt(sc, "allowPrivilegeEscalation"); !ok || b {
			add("%s must set allowPrivilegeEscalation: false", name)
		}
		if b, ok := boolAt(sc, "runAsNonRoot"); ok && !b || !ok && !podNonRoot {
			add("%s must set runAsNonRoot: true", name)
		}
		if sc["runAsUser"] != nil && num(sc["runAsUser"]) == 0 {
			add("%s runs as user 0 (root)", name)
		}
		t := str(obj(sc["seccompProfile"])["type"])
		if t == "" {
			t = podSeccomp
		}
		if t != "RuntimeDefault" && t != "Localhost" {
			add("%s must use the RuntimeDefault or Localhost seccomp profile", name)
		}
		caps := obj(sc["capabilities"])
		drops := false
		for _, d := range list(caps["drop"]) {
			if str(d) == "ALL" {
				drops = true
			}
		}
		if !drops {
			add("%s must drop ALL capabilities", name)
		}
		for _, cp := range list(caps["add"]) {
			if s := strings.TrimPrefix(str(cp), "CAP_"); s != "NET_BIND_SERVICE" {
				add("%s may only add NET_BIND_SERVICE, not %s", name, s)
			}
		}
	}
	return issues
}

func validLevel(l string) bool { return l == "" || slices.Contains(podSecurityLevels, l) }
