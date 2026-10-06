package kubernetes

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/environments"
)

// kubeconfig is the subset of the client configuration format WeManageIt reads.
type kubeconfig struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server   string `yaml:"server"`
			CAData   string `yaml:"certificate-authority-data"`
			CAFile   string `yaml:"certificate-authority"`
			Insecure bool   `yaml:"insecure-skip-tls-verify"`
			Proxy    string `yaml:"proxy-url"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Token        string `yaml:"token"`
			TokenFile    string `yaml:"tokenFile"`
			CertData     string `yaml:"client-certificate-data"`
			KeyData      string `yaml:"client-key-data"`
			CertFile     string `yaml:"client-certificate"`
			KeyFile      string `yaml:"client-key"`
			Username     string `yaml:"username"`
			Exec         any    `yaml:"exec"`
			AuthProvider any    `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster   string `yaml:"cluster"`
			User      string `yaml:"user"`
			Namespace string `yaml:"namespace"`
		} `yaml:"context"`
	} `yaml:"contexts"`
}

// Context is one kubeconfig context, with whether WeManageIt can use it.
type Context struct {
	Name      string `json:"name"`
	Cluster   string `json:"cluster"`
	Server    string `json:"server"`
	User      string `json:"user"`
	Namespace string `json:"namespace"`
	Auth      string `json:"auth"`
	Current   bool   `json:"current"`
	Problem   string `json:"problem,omitempty"`
}

func parse(raw string) (kubeconfig, error) {
	var k kubeconfig
	if len(raw) > 1<<20 {
		return k, errors.New("The kubeconfig is larger than 1 MiB")
	}
	if err := yaml.Unmarshal([]byte(raw), &k); err != nil {
		return k, errors.New("This is not a valid kubeconfig file")
	}
	if len(k.Contexts) == 0 {
		return k, errors.New("The kubeconfig has no contexts")
	}
	return k, nil
}

func decode(field, value string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return "", fmt.Errorf("%s is not valid base64", field)
	}
	return string(b), nil
}

// resolve turns a context into an API address and stored credentials. Files,
// exec plugins and disabled certificate checks cannot be used from Core.
func (k kubeconfig) resolve(name string) (Context, string, *environments.TLSCredentials, error) {
	c := Context{Name: name}
	found := false
	for _, x := range k.Contexts {
		if x.Name == name {
			c.Cluster, c.User, c.Namespace, found = x.Context.Cluster, x.Context.User, x.Context.Namespace, true
		}
	}
	if !found {
		return c, "", nil, fmt.Errorf("Context %s is not in the kubeconfig", name)
	}
	c.Current = name == k.CurrentContext
	creds := &environments.TLSCredentials{}
	server := ""
	for _, x := range k.Clusters {
		if x.Name != c.Cluster {
			continue
		}
		server = x.Cluster.Server
		c.Server = server
		switch {
		case x.Cluster.Insecure:
			return c, "", nil, errors.New("The cluster disables certificate verification (insecure-skip-tls-verify); WeManageIt requires a verified connection")
		case x.Cluster.Proxy != "":
			return c, "", nil, errors.New("Proxied clusters (proxy-url) are not supported")
		case x.Cluster.CAFile != "":
			return c, "", nil, errors.New("The cluster's CA is a file path; embed it with kubectl config view --minify --flatten")
		case x.Cluster.CAData != "":
			ca, err := decode("certificate-authority-data", x.Cluster.CAData)
			if err != nil {
				return c, "", nil, err
			}
			creds.CA = ca
		}
	}
	if server == "" {
		return c, "", nil, fmt.Errorf("Cluster %s is not in the kubeconfig", c.Cluster)
	}
	for _, x := range k.Users {
		if x.Name != c.User {
			continue
		}
		u := x.User
		switch {
		case u.Exec != nil || u.AuthProvider != nil:
			c.Auth = "plugin"
			return c, "", nil, errors.New("This user signs in through an exec or auth-provider plugin (such as aws or gke-gcloud-auth-plugin), which Core cannot run. Use a service account token instead")
		case u.TokenFile != "" || u.CertFile != "" || u.KeyFile != "":
			return c, "", nil, errors.New("The user's credentials are file paths; embed them with kubectl config view --minify --flatten --raw")
		case u.Token != "":
			c.Auth, creds.Token = "token", u.Token
		case u.CertData != "" && u.KeyData != "":
			cert, err := decode("client-certificate-data", u.CertData)
			if err != nil {
				return c, "", nil, err
			}
			key, err := decode("client-key-data", u.KeyData)
			if err != nil {
				return c, "", nil, err
			}
			c.Auth, creds.Certificate, creds.Key = "certificate", cert, key
		case u.Username != "":
			return c, "", nil, errors.New("Basic authentication is not supported; use a token or client certificate")
		default:
			return c, "", nil, errors.New("The user has no token or client certificate")
		}
	}
	if c.Auth == "" {
		return c, "", nil, fmt.Errorf("User %s is not in the kubeconfig", c.User)
	}
	return c, server, creds, nil
}

// Contexts lists every context with its cluster, user and whether it can be imported.
func Contexts(raw string) ([]Context, error) {
	k, err := parse(raw)
	if err != nil {
		return nil, err
	}
	out := []Context{}
	for _, x := range k.Contexts {
		c, _, _, err := k.resolve(x.Name)
		if err != nil {
			c.Problem = err.Error()
		}
		out = append(out, c)
	}
	return out, nil
}
