package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"wemanageit/internal/deploypolicy"
)

const policyUsage = "usage: wmi policy check FILE... [--type compose|swarm|kubernetes] [--server SERVER] [--name STACK] [--namespace NAMESPACE] [--env-file FILE] [--policy FILE|ID] [--fail-on block|approve|warn] [--json] | wmi policy list [--json] | wmi policy violations [--json] | wmi policy decisions [--json]"

// policyResult is a check's outcome, from Core or worked out here.
type policyResult struct {
	Outcome    string           `json:"outcome"`
	Policies   []string         `json:"policies"`
	Violations []policyBreaches `json:"violations"`
	NotChecked []string         `json:"notChecked"`
}

type policyBreaches struct {
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
}

func (c *CLI) deployPolicy(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(policyUsage)
	}
	switch args[0] {
	case "check":
		return c.policyCheck(ctx, args[1:])
	case "list", "violations", "decisions":
	default:
		return usageError(policyUsage)
	}
	fs := flag.NewFlagSet("policy "+args[0], flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return usageError(policyUsage)
	}
	path := "/api/deploy-policies"
	if args[0] != "list" {
		path += "/" + args[0]
	}
	var raw json.RawMessage
	if err = c.api(ctx, "GET", path, nil, &raw); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(raw)
	}
	var list []struct {
		ID, Name, Policy, RuleName, Mode, Severity, Message, Fix, Container, EnvironmentName, Subject, Outcome, At, Actor string
		Enabled                                                                                                           bool
		OpenViolations                                                                                                    int
		Rules                                                                                                             []deploypolicy.Rule
		Breaches                                                                                                          []policyBreaches
	}
	if err = json.Unmarshal(raw, &list); err != nil {
		return err
	}
	for _, x := range list {
		switch args[0] {
		case "list":
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%d rules\t%d open\n", x.ID, x.Name, map[bool]string{true: "on", false: "off"}[x.Enabled], len(x.Rules), x.OpenViolations)
		case "violations":
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\t%s\t%s\n", x.Severity, x.EnvironmentName, x.Container, x.Policy, x.Message, x.Fix)
		case "decisions":
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\t%d broken\n", x.At, x.Outcome, x.Subject, x.Actor, len(x.Breaches))
		}
	}
	if len(list) == 0 {
		fmt.Fprintln(c.Stderr, "None found.")
	}
	return nil
}

func (c *CLI) policyCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("policy check", flag.ContinueOnError)
	kind := fs.String("type", deploypolicy.TypeCompose, "what the files are: compose, swarm or kubernetes")
	namespace := fs.String("namespace", "", "the namespace of Kubernetes objects that name none")
	server := fs.String("server", "", "the server or cluster it would run on (name or ID)")
	name := fs.String("name", "", "the stack's name, for exceptions that name it")
	envPath := fs.String("env-file", "", "values for the file's variables")
	policy := fs.String("policy", "", "a policy file, which needs no Core, or the ID of one policy")
	failOn := fs.String("fail-on", "approve", "exit 1 from this outcome on: warn, approve or block")
	asJSON := fs.Bool("json", false, "print JSON")
	files, err := parse(fs, args)
	if err != nil {
		return err
	}
	order := []string{"pass", "warn", "approve", "block"}
	if len(files) == 0 || slices.Index(order, *failOn) < 1 || !slices.Contains([]string{deploypolicy.TypeCompose, deploypolicy.TypeSwarm, deploypolicy.TypeKubernetes}, *kind) {
		return usageError(policyUsage)
	}
	contents := []string{}
	for _, f := range files {
		b, err := readPolicyInput(f)
		if err != nil {
			return err
		}
		contents = append(contents, string(b))
	}
	env := ""
	if *envPath != "" {
		b, err := readPolicyInput(*envPath)
		if err != nil {
			return err
		}
		env = string(b)
	}
	var out policyResult
	if info, statErr := os.Stat(*policy); *policy != "" && statErr == nil && !info.IsDir() {
		if *server != "" {
			return errors.New("A policy file is checked here, without a Core: leave --server out")
		}
		if out, err = checkLocally(*policy, *kind, *namespace, contents, env); err != nil {
			return err
		}
	} else {
		body := map[string]any{"type": *kind, "namespace": *namespace, "name": *name, "files": contents, "envFile": env, "policyId": *policy}
		if *server != "" {
			e, err := c.environment(ctx, *server)
			if err != nil {
				return err
			}
			body["environmentId"] = e.ID
		}
		var raw json.RawMessage
		if err = c.api(ctx, "POST", "/api/deploy-policies/check", body, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &out); err != nil {
			return err
		}
	}
	if *asJSON {
		if err = c.printJSON(out); err != nil {
			return err
		}
	} else {
		for _, v := range out.Violations {
			mode := v.Mode
			if mode == "enforce" {
				mode = deploypolicy.Block
			}
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\t%s\n", mode, v.Severity, v.Name, v.Message, v.Fix)
		}
		for _, n := range out.NotChecked {
			fmt.Fprintf(c.Stderr, "Not everything can be checked: %s\n", n)
		}
		if len(out.Policies) == 0 {
			fmt.Fprintln(c.Stderr, "No policy applies, so nothing was checked.")
		}
		fmt.Fprintf(c.Stderr, "Result: %s (%d violations, %d policies)\n", out.Outcome, len(out.Violations), len(out.Policies))
	}
	if slices.Index(order, out.Outcome) >= slices.Index(order, *failOn) {
		return fmt.Errorf("the deploy policies answer %s", out.Outcome)
	}
	return nil
}

func readPolicyInput(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err == nil && len(b) > 1<<20 {
		err = fmt.Errorf("%s is larger than 1 MiB", path)
	}
	return b, err
}

// checkLocally runs a policy file on files with the same engine Core uses.
func checkLocally(policy, kind, namespace string, files []string, env string) (policyResult, error) {
	out := policyResult{Outcome: "pass", Violations: []policyBreaches{}, NotChecked: []string{}}
	b, err := readPolicyInput(policy)
	if err != nil {
		return out, err
	}
	set, err := deploypolicy.ParseSet(b)
	if err != nil {
		return out, err
	}
	if set.Name == "" {
		set.Name = policy
	}
	out.Policies = []string{set.Name}
	var items []deploypolicy.Item
	var missing []string
	if kind == deploypolicy.TypeKubernetes {
		list, err := deploypolicy.FromManifests(files, namespace)
		if err != nil {
			return out, err
		}
		for _, w := range list {
			items = append(items, w.Items...)
		}
		if len(items) == 0 {
			out.NotChecked = append(out.NotChecked, "the manifest runs nothing, so there is nothing to check")
		}
	} else if items, missing, err = deploypolicy.FromCompose(deploypolicy.Source{Files: files, Variables: deploypolicy.EnvFile(env), Swarm: kind == deploypolicy.TypeSwarm}); err != nil {
		return out, err
	}
	out.NotChecked = append(out.NotChecked, missing...)
	found := deploypolicy.Check(set.Rules, items, missing)
	for _, v := range found {
		out.Violations = append(out.Violations, policyBreaches{Name: set.Name, Mode: v.Mode, Severity: v.Severity, Rule: v.Rule, Message: strings.TrimSpace(v.String()), Fix: v.Fix})
	}
	if worst := deploypolicy.Worst(found); worst != deploypolicy.Off {
		out.Outcome = worst
	}
	return out, nil
}
