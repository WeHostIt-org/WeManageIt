package appmanifest

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Limit gives every service of a rendered Compose file the memory,
// processor and process limits it does not set itself, as shared servers
// require: the web service what the manifest suggests, the others 512 MB
// and one processor.
func (m *Manifest) Limit(rendered string) (string, error) {
	return edit(rendered, func(name string, service *yaml.Node) {
		memory, cpus := 512, 1.0
		if m.Web != nil && name == m.Web.Service {
			memory, cpus = max(memory, m.Resources.MemoryMB), max(cpus, m.Resources.CPUs)
		}
		has := pairs(service)
		// Only a limit counts: replicas or reservations under deploy do not
		// hold a service back.
		own := map[string]*yaml.Node{}
		if d := has["deploy"]; d != nil {
			if r := pairs(d)["resources"]; r != nil && pairs(r)["limits"] != nil {
				own = pairs(pairs(r)["limits"])
			}
		}
		for _, l := range []struct{ key, inner, value string }{{"mem_limit", "memory", strconv.Itoa(memory) + "m"}, {"cpus", "cpus", strconv.FormatFloat(cpus, 'f', -1, 64)}, {"pids_limit", "pids", "512"}} {
			if !bounds(has[l.key]) && !bounds(own[l.inner]) {
				if own[l.inner] != nil {
					remove(pairs(pairs(has["deploy"])["resources"])["limits"], l.inner)
				}
				set(service, l.key, l.value)
			}
		}
	})
}

// bounds tells whether a limit is one: zero, -1 and nothing at all mean no
// limit to the engine.
func bounds(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Tag != "!!null" && !strings.HasPrefix(n.Value, "-") && strings.ContainsAny(n.Value, "123456789")
}

// Label adds labels to one service of a rendered Compose file; "" is all.
func Label(rendered, service string, labels map[string]string) (string, error) {
	keys := []string{}
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return edit(rendered, func(name string, n *yaml.Node) {
		if service != "" && name != service {
			return
		}
		at := pairs(n)["labels"]
		if at == nil || empty(at) {
			at = &yaml.Node{Kind: yaml.MappingNode}
			remove(n, "labels")
			n.Content = append(n.Content, scalar("labels"), at)
		}
		for _, k := range keys {
			// A dollar sign would name a variable.
			v := strings.ReplaceAll(labels[k], "$", "$$")
			if at.Kind == yaml.SequenceNode {
				at.Content = append(at.Content, scalar(k+"="+v))
			} else {
				remove(at, k)
				at.Content = append(at.Content, scalar(k), quoted(v))
			}
		}
	})
}

// LabelValues reads one label of every service of a Compose file; "" is a
// service without it.
func LabelValues(definition, label string) ([]string, error) {
	out := []string{}
	var fail error
	_, err := edit(definition, func(_ string, n *yaml.Node) {
		at := pairs(n)["labels"]
		value := ""
		if at != nil {
			list, err := entries(at)
			if err != nil && fail == nil {
				fail = err
			}
			for _, l := range list {
				if k, v, _ := strings.Cut(l, "="); k == label {
					value = v
				}
			}
		}
		out = append(out, value)
	})
	return out, errors.Join(err, fail)
}

// Join attaches one service to an existing network of the server, beside
// the app's own.
func Join(rendered, service, network string) (string, error) {
	return join(rendered, service, "wmi-proxy", network)
}

// join adds a network of the server to a Compose file as key.
func join(rendered, service, key, network string) (string, error) {
	if !volumePattern.MatchString(network) {
		return "", fmt.Errorf("%q is not a network name", clip(network))
	}
	out, err := edit(rendered, func(name string, n *yaml.Node) {
		if name != service {
			return
		}
		at := pairs(n)["networks"]
		switch {
		case at == nil || empty(at):
			remove(n, "networks")
			n.Content = append(n.Content, scalar("networks"), &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{scalar("default"), scalar(key)}})
		case at.Kind == yaml.SequenceNode:
			at.Content = append(at.Content, scalar(key))
		default:
			at.Content = append(at.Content, scalar(key), &yaml.Node{Kind: yaml.MappingNode})
		}
	})
	if err != nil {
		return "", err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		return "", err
	}
	root := doc.Content[0]
	nets := pairs(root)["networks"]
	if nets == nil || empty(nets) {
		nets = &yaml.Node{Kind: yaml.MappingNode}
		remove(root, "networks")
		root.Content = append(root.Content, scalar("networks"), nets)
	}
	remove(nets, key)
	nets.Content = append(nets.Content, scalar(key), &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar("external"), {Kind: yaml.ScalarNode, Value: "true"}, scalar("name"), quoted(network)}})
	return encode(&doc)
}

func scalar(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: s} }
func quoted(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s, Style: yaml.DoubleQuotedStyle}
}

func set(n *yaml.Node, key, value string) {
	remove(n, key)
	n.Content = append(n.Content, scalar(key), scalar(value))
}

func remove(n *yaml.Node, key string) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content = slices.Delete(n.Content, i, i+2)
			return
		}
	}
}

func encode(doc *yaml.Node) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	err := enc.Encode(doc)
	return b.String(), err
}

func edit(rendered string, change func(name string, service *yaml.Node)) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(rendered), &doc); err != nil || len(doc.Content) != 1 {
		return "", fmt.Errorf("The Compose file could not be read")
	}
	services := pairs(doc.Content[0])["services"]
	if services == nil {
		return "", fmt.Errorf("The Compose file has no services")
	}
	for i := 0; i+1 < len(services.Content); i += 2 {
		change(services.Content[i].Value, services.Content[i+1])
	}
	return encode(&doc)
}
