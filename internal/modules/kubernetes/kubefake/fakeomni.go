package kubefake

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// OmniState is the stand-in Omni's state, kept in the JSON file named by
// WMI_FAKE_OMNI_STATE so tests can read and change it.
type OmniState struct {
	Key      string               `json:"key"`
	Classes  []string             `json:"classes"`
	Clusters map[string]OmniEntry `json:"clusters"`
}

type OmniEntry struct {
	Template string `json:"template"`
	Ready    bool   `json:"ready"`
}

// OmniKube is the cluster the stand-in's kubeconfigs point at, from
// WMI_FAKE_OMNI_KUBE.
type OmniKube struct {
	Server, Token, CA string
}

var templateName = regexp.MustCompile(`(?m)^name: (\S+)$`)

// Omnictl is a small stand-in for omnictl, for tests: get machineclasses
// and clusterstatus, cluster template validate, sync and delete, and
// kubeconfig. OMNI_SERVICE_ACCOUNT_KEY must match the state's key.
func Omnictl(args []string, stdout, stderr io.Writer) int {
	if err := omnictl(args, stdout); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	return 0
}

func omnictl(args []string, out io.Writer) error {
	path := os.Getenv("WMI_FAKE_OMNI_STATE")
	var st OmniState
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	if st.Clusters == nil {
		st.Clusters = map[string]OmniEntry{}
	}
	if os.Getenv("OMNI_ENDPOINT") == "" || os.Getenv("OMNI_SERVICE_ACCOUNT_KEY") != st.Key {
		return fmt.Errorf("rpc error: code = Unauthenticated desc = invalid signature")
	}
	save := func() error {
		b, _ := json.Marshal(st)
		return os.WriteFile(path, b, 0o600)
	}
	flag := func(name string) string {
		for i, a := range args {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	cmd := strings.Join(args[:min(3, len(args))], " ")
	switch {
	case strings.HasPrefix(cmd, "get machineclasses"):
		for _, c := range st.Classes {
			b, _ := json.Marshal(map[string]any{"metadata": map[string]any{"id": c}, "spec": map[string]any{}})
			fmt.Fprintln(out, string(b))
		}
	case strings.HasPrefix(cmd, "get clusterstatus"):
		c, ok := st.Clusters[args[2]]
		if !ok {
			return fmt.Errorf("NotFound: clusterstatus %s", args[2])
		}
		phase := "SCALING_UP"
		if c.Ready {
			phase = "RUNNING"
		}
		b, _ := json.Marshal(map[string]any{"metadata": map[string]any{"id": args[2]}, "spec": map[string]any{"ready": c.Ready, "phase": phase}})
		fmt.Fprintln(out, string(b))
	case cmd == "cluster template validate", cmd == "cluster template sync", cmd == "cluster template delete":
		data, err := os.ReadFile(flag("-f"))
		if err != nil {
			return err
		}
		t := string(data)
		name := templateName.FindStringSubmatch(t)
		if !strings.Contains(t, "kind: Cluster") || name == nil {
			return fmt.Errorf("template has no Cluster")
		}
		switch args[2] {
		case "sync":
			st.Clusters[name[1]] = OmniEntry{Template: t}
			return save()
		case "delete":
			delete(st.Clusters, name[1])
			return save()
		}
	case args[0] == "kubeconfig":
		name := flag("--cluster")
		if c, ok := st.Clusters[name]; !ok || !c.Ready {
			return fmt.Errorf("cluster %s is not ready", name)
		}
		var k OmniKube
		_ = json.Unmarshal([]byte(os.Getenv("WMI_FAKE_OMNI_KUBE")), &k)
		cfg := fmt.Sprintf("apiVersion: v1\nkind: Config\ncurrent-context: omni-%[1]s\nclusters:\n- name: omni-%[1]s\n  cluster:\n    server: %[2]s\n    certificate-authority-data: %[3]s\nusers:\n- name: wemanageit\n  user:\n    token: %[4]s\ncontexts:\n- name: omni-%[1]s\n  context:\n    cluster: omni-%[1]s\n    user: wemanageit\n",
			name, k.Server, base64.StdEncoding.EncodeToString([]byte(k.CA)), k.Token)
		return os.WriteFile(args[1], []byte(cfg), 0o600)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	return nil
}
