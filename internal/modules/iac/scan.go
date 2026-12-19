package iac

// Configuration scans (WMI-2540): tflint, Checkov and Trivy, each from a
// runner image an administrator adds and approves at its digest, run as
// steps of a plan in their own container with the commit only (no
// variables, no Credentials, no network), with Core's own configuration
// for the scanner so the repository can neither load plugins or checks
// nor hide findings. Findings are shown as policy results (source
// "scanner"); an environment chooses from which severity they fail.

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// scanners are the tools a scan image may hold.
var scanners = []string{"tflint", "checkov", "trivy"}

func isScanner(tool string) bool {
	for _, s := range scanners {
		if s == tool {
			return true
		}
	}
	return false
}

// scanSeverities are the severities findings are ranked by, lowest first.
var scanSeverities = []string{"low", "medium", "high", "critical"}

func severityRank(s string) int {
	for i, v := range scanSeverities {
		if v == s {
			return i
		}
	}
	return -1
}

// maxScanFile bounds a scanner's findings file; maxScanMessages the
// findings kept per scanner.
const (
	maxScanFile     = 8 << 20
	maxScanMessages = 200
)

// suppressedPrefix marks a finding the repository suppressed: it counts
// all the same.
const suppressedPrefix = "Suppressed in the Repository: "

// finding is one scanner finding.
type finding struct {
	Severity, Rule, Message, File string
	Line                          int
}

// scanConfig are Core's configuration files for the scanners, which take
// the place of any the repository holds: tflint with only its bundled
// Terraform rules, Checkov and Trivy with their built-in checks, no
// external checks and no ignore files.
func scanConfig(tool string) []extraFile {
	switch tool {
	case "tflint":
		return []extraFile{{Name: "wmi/tflint.hcl", Mode: 0o444, Body: []byte("config {\n  plugin_dir = \"/tmp/wmi-scan/plugins\"\n}\nplugin \"terraform\" {\n  enabled = true\n  preset  = \"recommended\"\n}\n")}}
	case "checkov":
		return []extraFile{{Name: "wmi/checkov.yaml", Mode: 0o444, Body: []byte("framework:\n  - terraform\ncompact: true\nquiet: true\nskip-check: []\nskip-path: []\n")}}
	case "trivy":
		return []extraFile{{Name: "wmi/trivy.yaml", Mode: 0o444, Body: []byte("format: json\n")}, {Name: "wmi/trivyignore", Mode: 0o444, Body: nil}}
	}
	return nil
}

// parseScan reads a scanner's JSON findings.
func parseScan(tool string, b []byte) ([]finding, error) {
	if len(b) == 0 {
		return nil, errors.New("The scanner wrote no findings")
	}
	var out []finding
	switch tool {
	case "tflint":
		var r struct {
			Issues []struct {
				Rule struct {
					Name     string `json:"name"`
					Severity string `json:"severity"`
				} `json:"rule"`
				Message string `json:"message"`
				Range   struct {
					Filename string `json:"filename"`
					Start    struct {
						Line int `json:"line"`
					} `json:"start"`
				} `json:"range"`
			} `json:"issues"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, errors.New("The scanner's findings are not tflint's JSON")
		}
		if len(r.Errors) > 0 {
			return nil, fmt.Errorf("tflint could not check the configuration: %s", clip(r.Errors[0].Message, 200))
		}
		for _, i := range r.Issues {
			sev := map[string]string{"error": "high", "warning": "medium", "notice": "low"}[strings.ToLower(i.Rule.Severity)]
			if sev == "" {
				sev = "medium"
			}
			out = append(out, finding{Severity: sev, Rule: i.Rule.Name, Message: i.Message, File: i.Range.Filename, Line: i.Range.Start.Line})
		}
	case "checkov":
		type check struct {
			ID       string  `json:"check_id"`
			Name     string  `json:"check_name"`
			File     string  `json:"file_path"`
			Lines    []int   `json:"file_line_range"`
			Severity *string `json:"severity"`
		}
		type report struct {
			Results struct {
				Failed  []check `json:"failed_checks"`
				Skipped []check `json:"skipped_checks"`
			} `json:"results"`
			Summary struct {
				ParsingErrors int `json:"parsing_errors"`
			} `json:"summary"`
		}
		// One framework gives an object, several a list; no files gives
		// a summary only.
		var reports []report
		if strings.HasPrefix(strings.TrimSpace(string(b)), "[") {
			if err := json.Unmarshal(b, &reports); err != nil {
				return nil, errors.New("The scanner's findings are not Checkov's JSON")
			}
		} else {
			var one report
			if err := json.Unmarshal(b, &one); err != nil {
				return nil, errors.New("The scanner's findings are not Checkov's JSON")
			}
			reports = []report{one}
		}
		add := func(f check, prefix string) {
			sev := "medium"
			if f.Severity != nil && severityRank(strings.ToLower(*f.Severity)) >= 0 {
				sev = strings.ToLower(*f.Severity)
			}
			line := 0
			if len(f.Lines) > 0 {
				line = f.Lines[0]
			}
			out = append(out, finding{Severity: sev, Rule: f.ID, Message: prefix + f.Name, File: f.File, Line: line})
		}
		for _, r := range reports {
			// A file Checkov could not parse was not checked.
			if r.Summary.ParsingErrors > 0 {
				return nil, fmt.Errorf("Checkov could not parse %d files, so they were not checked", r.Summary.ParsingErrors)
			}
			for _, f := range r.Results.Failed {
				add(f, "")
			}
			// Checks skipped by the repository count as findings.
			for _, f := range r.Results.Skipped {
				add(f, suppressedPrefix)
			}
		}
	case "trivy":
		var r struct {
			Results []struct {
				Target            string `json:"Target"`
				Misconfigurations []struct {
					ID       string `json:"ID"`
					Title    string `json:"Title"`
					Message  string `json:"Message"`
					Severity string `json:"Severity"`
					Status   string `json:"Status"`
					Cause    struct {
						StartLine int `json:"StartLine"`
					} `json:"CauseMetadata"`
				} `json:"Misconfigurations"`
				// Suppressed are findings the repository set aside
				// (--show-suppressed): they count as findings.
				Suppressed []struct {
					Finding struct {
						ID       string `json:"ID"`
						Title    string `json:"Title"`
						Severity string `json:"Severity"`
					} `json:"Finding"`
				} `json:"ModifiedFindings"`
			} `json:"Results"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, errors.New("The scanner's findings are not Trivy's JSON")
		}
		for _, res := range r.Results {
			for _, m := range res.Misconfigurations {
				if m.Status != "" && m.Status != "FAIL" {
					continue
				}
				sev := strings.ToLower(m.Severity)
				if severityRank(sev) < 0 {
					sev = "medium"
				}
				msg := m.Title
				if m.Message != "" {
					msg += ": " + m.Message
				}
				out = append(out, finding{Severity: sev, Rule: m.ID, Message: msg, File: res.Target, Line: m.Cause.StartLine})
			}
			for _, s := range res.Suppressed {
				sev := strings.ToLower(s.Finding.Severity)
				if severityRank(sev) < 0 {
					sev = "medium"
				}
				out = append(out, finding{Severity: sev, Rule: s.Finding.ID, Message: suppressedPrefix + s.Finding.Title, File: res.Target})
			}
		}
	default:
		return nil, errors.New("Unknown scanner")
	}
	return out, nil
}

// scanResult is a scanner's policy result: it fails when a finding is at
// or above failAt (an empty failAt only warns), warns on other findings
// and passes without any; a scan that could not run is an error, which
// blocks like a failure when the environment fails on findings. Messages
// are plain text, masked and bounded.
func scanResult(tool string, findings []finding, err error, failAt string, secrets []string) PolicyResult {
	r := PolicyResult{Name: tool, Source: "scanner", Enforced: failAt != "", Messages: []string{}}
	if err != nil {
		r.Outcome, r.Messages = "error", []string{clip(maskText(err.Error(), secrets), 300)}
		return r
	}
	sort.SliceStable(findings, func(i, j int) bool { return severityRank(findings[i].Severity) > severityRank(findings[j].Severity) })
	fail := false
	for _, f := range findings {
		if failAt != "" && severityRank(f.Severity) >= severityRank(failAt) {
			fail = true
		}
		if len(r.Messages) < maxScanMessages {
			at := f.File
			if f.Line > 0 {
				at = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			r.Messages = append(r.Messages, clip(maskText(fmt.Sprintf("%s %s %s: %s", strings.ToUpper(f.Severity), f.Rule, at, f.Message), secrets), 400))
		}
	}
	if len(findings) > maxScanMessages {
		r.Messages = append(r.Messages, fmt.Sprintf("and %d more findings", len(findings)-maxScanMessages))
	}
	switch {
	case fail:
		r.Outcome = "fail"
	case len(findings) > 0:
		r.Outcome = "warn"
	default:
		r.Outcome = "pass"
	}
	return r
}

// checkScans checks an environment's scan images: runner images of this
// tenant holding a scanner, one per scanner, for OpenTofu and Terraform
// projects only.
func (m *Module) checkScans(ctx context.Context, p Project, in EnvironmentInput) error {
	if len(in.ScanImages) == 0 {
		return nil
	}
	if p.Tool == "ansible" || p.Tool == "pulumi" {
		return errors.New("Configuration scans are for OpenTofu and Terraform projects")
	}
	seen := map[string]bool{}
	for _, id := range in.ScanImages {
		var tool string
		if m.DB.QueryRow(ctx, `SELECT tool FROM iac_runner_images WHERE id::text=$1 AND tenant_id=$2`, id, tenantArg(ctx)).Scan(&tool) != nil || !isScanner(tool) {
			return errors.New("Choose scan images from the runner images that hold tflint, Checkov or Trivy")
		}
		if seen[tool] {
			return errors.New("Choose at most one scan image per scanner")
		}
		seen[tool] = true
	}
	return nil
}

// runScans runs an environment's configuration scans after its plan, one
// fresh container each from the scan image with the commit only, and
// gives their policy results. A scan image that is not approved at its
// digest, or a scan that cannot run, gives an error result.
func (m *Module) runScans(ctx context.Context, l loaded, sourceName string, base containerSpec, run func(containerSpec) (containerResult, error), secrets []string, out io.Writer) []PolicyResult {
	var results []PolicyResult
	if len(l.Environment.ScanImages) == 0 {
		return nil
	}
	scanCopy, copyErr := scanSource(sourceName)
	if copyErr == nil {
		defer os.Remove(scanCopy)
	}
	for _, id := range l.Environment.ScanImages {
		var name, image, tool string
		var approved bool
		if err := m.DB.QueryRow(ctx, `SELECT name,image,tool,approved_image=image FROM iac_runner_images WHERE id::text=$1 AND tenant_id=$2`, id, tenantArg(ctx)).
			Scan(&name, &image, &tool, &approved); err != nil || !isScanner(tool) {
			results = append(results, scanResult("scan image", nil, errors.New("The environment's scan image is gone; choose another"), l.Environment.ScanFailAt, secrets))
			continue
		}
		if !approved {
			results = append(results, scanResult(tool, nil, fmt.Errorf("The scan image %s is not approved by an administrator at this digest", name), l.Environment.ScanFailAt, secrets))
			continue
		}
		fmt.Fprintf(out, "Scanning with %s (%s).\n", tool, image)
		files, err := runFiles(map[string]string{"WMI_MODE": "scan", "WMI_SCANNER": tool, "WMI_PATH": l.Project.Path,
			"WMI_TIMEOUT": strconv.Itoa(int(base.Timeout.Seconds()))}, scanConfig(tool)...)
		var findings []finding
		if err == nil {
			err = copyErr
		}
		if err == nil {
			var src *os.File
			if src, err = os.Open(scanCopy); err == nil {
				spec := base
				spec.Image, spec.Step, spec.Scanner, spec.Network, spec.ProxyURL = image, "scan", tool, "none", ""
				spec.Source, spec.Files, spec.ReadPlan, spec.Cost, spec.Apply, spec.ReadBack = src, files, nil, false, false, nil
				var res containerResult
				if res, err = run(spec); err == nil {
					findings, err = parseScan(tool, res.Files["scan"])
				}
				src.Close()
			}
		}
		r := scanResult(tool, findings, err, l.Environment.ScanFailAt, secrets)
		fmt.Fprintf(out, "Scan %s: %s, %d findings.\n", tool, r.Outcome, len(findings))
		results = append(results, r)
	}
	return results
}

// scannerConfigFile says whether a path in the source is a scanner's own
// configuration or ignore file, which the scan copy leaves out.
func scannerConfigFile(name string) bool {
	for _, part := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if part == ".tflint.d" {
			return true
		}
	}
	base := path.Base(strings.TrimSuffix(name, "/"))
	switch {
	case base == ".checkov.yaml", base == ".checkov.yml", base == ".tflint.hcl", base == "trivy.yaml", base == "trivy.yml",
		strings.HasPrefix(base, ".trivyignore"):
		return true
	}
	return false
}

// suppressionPattern finds the inline markers the scanners honour to set
// a finding aside; the scan copy defuses them so every finding counts.
var suppressionPattern = regexp.MustCompile(`(?i)(tflint-ignore|checkov:skip|trivy:ignore|tfsec:ignore)`)

// scanSource writes the copy of the source a scan sees: without the
// scanners' own configuration and ignore files, and with inline
// suppressions defused in configuration files. The caller removes it.
func scanSource(sourceName string) (string, error) {
	in, err := os.Open(sourceName)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp("", "wmi-scan-*.tar")
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		out.Close()
		os.Remove(out.Name())
		return "", err
	}
	tr, tw := tar.NewReader(in), tar.NewWriter(out)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fail(err)
		}
		name := strings.TrimPrefix(h.Name, "work/")
		if scannerConfigFile(name) {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size > maxConfigFile || !scannedText(name) {
			if err := tw.WriteHeader(h); err != nil {
				return fail(err)
			}
			if _, err := io.Copy(tw, tr); err != nil {
				return fail(err)
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return fail(err)
		}
		body = suppressionPattern.ReplaceAll(body, []byte("wmi-suppression-removed"))
		h.Size = int64(len(body))
		if err := tw.WriteHeader(h); err != nil {
			return fail(err)
		}
		if _, err := tw.Write(body); err != nil {
			return fail(err)
		}
	}
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}

// scannedText are the files whose inline comments the scanners read.
func scannedText(name string) bool {
	for _, ext := range []string{".tf", ".tf.json", ".tfvars", ".hcl", ".json", ".yaml", ".yml"} {
		if strings.HasSuffix(strings.ToLower(name), ext) {
			return true
		}
	}
	return false
}
