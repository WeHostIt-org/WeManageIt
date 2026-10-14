package kubefake

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kubectl is a small stand-in for the kubectl program, for tests. It reads
// the server and token from KUBECONFIG and supports get <resource> (names),
// get --raw <path>, delete <resource> <name> and apply -f - (server-side
// apply of ConfigMaps, Services and Deployments), with -n. It returns the
// exit code.
func Kubectl(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if err := kubectl(args, stdin, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

var fakePaths = map[string]string{
	"pods": "/api/v1", "pod": "/api/v1", "po": "/api/v1", "configmaps": "/api/v1", "configmap": "/api/v1", "cm": "/api/v1",
	"services": "/api/v1", "service": "/api/v1", "svc": "/api/v1", "secrets": "/api/v1", "secret": "/api/v1",
	"deployments": "/apis/apps/v1", "deployment": "/apis/apps/v1", "deploy": "/apis/apps/v1",
}

var fakePlural = map[string]string{"pod": "pods", "po": "pods", "configmap": "configmaps", "cm": "configmaps", "service": "services",
	"svc": "services", "secret": "secrets", "deployment": "deployments", "deploy": "deployments",
	"ConfigMap": "configmaps", "Service": "services", "Deployment": "deployments", "Secret": "secrets"}

func plural(s string) string {
	if p := fakePlural[s]; p != "" {
		return p
	}
	return s
}

func kubectl(args []string, stdin io.Reader, out io.Writer) error {
	var cfg struct {
		Clusters []struct {
			Cluster struct {
				Server string `yaml:"server"`
				CA     string `yaml:"certificate-authority-data"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			User struct{ Token string } `yaml:"user"`
		} `yaml:"users"`
	}
	raw, err := os.ReadFile(os.Getenv("KUBECONFIG"))
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil || len(cfg.Clusters) == 0 || len(cfg.Users) == 0 {
		return fmt.Errorf("invalid kubeconfig")
	}
	server, token := cfg.Clusters[0].Cluster.Server, cfg.Users[0].User.Token
	client := http.DefaultClient
	if ca, err := base64.StdEncoding.DecodeString(cfg.Clusters[0].Cluster.CA); err == nil && len(ca) > 0 {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(ca)
		client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	}
	ns, pos, rawPath, file := "default", []string{}, "", ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-n" || a == "--namespace":
			i++
			ns = args[i]
		case strings.HasPrefix(a, "--namespace="):
			ns = strings.TrimPrefix(a, "--namespace=")
		case a == "--raw":
			i++
			rawPath = args[i]
		case a == "-f":
			i++
			file = args[i]
		case strings.HasPrefix(a, "-"):
		default:
			pos = append(pos, a)
		}
	}
	call := func(method, path, contentType string, body []byte) ([]byte, error) {
		req, _ := http.NewRequest(method, server+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 400 {
			var s struct{ Message, Reason string }
			_ = json.Unmarshal(data, &s)
			return nil, fmt.Errorf("Error from server (%s): %s", s.Reason, s.Message)
		}
		return data, nil
	}
	if len(pos) == 0 {
		return fmt.Errorf("no command")
	}
	switch pos[0] {
	case "get":
		if rawPath != "" {
			data, err := call("GET", rawPath, "", nil)
			if err == nil {
				out.Write(data)
			}
			return err
		}
		if len(pos) < 2 || fakePaths[pos[1]] == "" {
			return fmt.Errorf("error: the server doesn't have a resource type")
		}
		data, err := call("GET", fakePaths[pos[1]]+"/namespaces/"+ns+"/"+plural(pos[1]), "", nil)
		if err != nil {
			return err
		}
		var list struct {
			Items []struct {
				Metadata struct{ Name string } `json:"metadata"`
			} `json:"items"`
		}
		_ = json.Unmarshal(data, &list)
		fmt.Fprintln(out, "NAME")
		for _, it := range list.Items {
			fmt.Fprintln(out, it.Metadata.Name)
		}
		return nil
	case "delete":
		if len(pos) < 3 || fakePaths[pos[1]] == "" {
			return fmt.Errorf("error: name a resource and object")
		}
		if _, err := call("DELETE", fakePaths[pos[1]]+"/namespaces/"+ns+"/"+plural(pos[1])+"/"+pos[2], "", nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s \"%s\" deleted\n", pos[1], pos[2])
		return nil
	case "apply":
		if file != "-" {
			return fmt.Errorf("error: must specify -f -")
		}
		data, _ := io.ReadAll(stdin)
		var o map[string]any
		if err := yaml.Unmarshal(data, &o); err != nil {
			return err
		}
		kind, _ := o["kind"].(string)
		md, _ := o["metadata"].(map[string]any)
		name, _ := md["name"].(string)
		if s, _ := md["namespace"].(string); s != "" {
			ns = s
		}
		body, _ := json.Marshal(o)
		if _, err := call("PATCH", fakePaths[plural(kind)]+"/namespaces/"+ns+"/"+plural(kind)+"/"+name+"?fieldManager=kubectl&force=true", "application/apply-patch+yaml", body); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s/%s serverside-applied\n", strings.ToLower(kind), name)
		return nil
	}
	return fmt.Errorf("unknown command %q", pos[0])
}
