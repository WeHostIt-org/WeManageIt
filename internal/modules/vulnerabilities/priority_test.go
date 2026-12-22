package vulnerabilities

import (
	"strings"
	"testing"
	"time"
)

func TestIngressFactor(t *testing.T) {
	when := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
	base := signals{Severity: "HIGH", Score: 7.5, Fixed: "2", Running: true, InUse: true, Where: "shop/web"}
	plain, _, _ := prioritize(base)
	ingress := func(level string, stale bool) (int, Factor) {
		s := base
		s.Ingress = &Ingress{Level: level, Detail: "Shop (shop.example.com)", Source: "Pangolin Edge", AsOf: &when, Stale: stale}
		score, _, factors := prioritize(s)
		for _, f := range factors {
			if f.Factor == "Ingress" {
				return score, f
			}
		}
		return score, Factor{}
	}
	for level, points := range map[string]int{"unauthenticated": 15, "authenticated": 8, "private": 2} {
		score, f := ingress(level, false)
		if score != plain+points || f.Source != "Pangolin Edge" || f.AsOf == nil {
			t.Fatalf("%s: %d (plain %d) %+v", level, score, plain, f)
		}
	}
	if score, f := ingress("authenticated", true); score != plain+8 || !strings.Contains(f.Detail, "stale evidence, still counted") {
		t.Fatalf("stale %d %+v", score, f)
	}
	s := base
	s.IngressIncomplete = "shop: Edge's import is stale"
	score, _, factors := prioritize(s)
	if score != plain || factors[2].Factor != "Ingress" || factors[2].Points != 0 || !strings.Contains(factors[2].Detail, "not treated as unreachable") {
		t.Fatalf("incomplete %d %+v", score, factors)
	}
	// Ingress evidence for something not in use adds nothing.
	s = signals{Severity: "HIGH", Ingress: &Ingress{Level: "unauthenticated"}}
	if _, _, factors = prioritize(s); len(factors) != 3 {
		t.Fatalf("unused %+v", factors)
	}
}

func TestPrioritize(t *testing.T) {
	when := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	epss, pct := 0.9, 0.995
	// Known exploited, likely to be exploited, published and fixable on a
	// critical server: as urgent as it gets, with every reason shown.
	score, bucket, factors := prioritize(signals{Severity: "CRITICAL", Score: 9.8, ScoreSource: "trivy 0.74.0", Fixed: "1.2.3", Status: "fixed",
		KEV: true, KEVAdded: &when, KEVRansomware: "Known", KEVCatalog: &when, EPSS: &epss, Percentile: &pct, EPSSDate: &when,
		Running: true, Published: true, InUse: true, Where: "shop/web", Criticality: "critical", CriticalityOf: "shop"})
	if score != 100 || bucket != "P1" {
		t.Fatalf("score %d %s %+v", score, bucket, factors)
	}
	text := ""
	for _, f := range factors {
		text += f.Factor + ": " + f.Detail + " [" + f.Source + "]\n"
	}
	for _, want := range []string{"CVSS 9.8", "Known to be exploited, listed 2026-10-09, used in ransomware campaigns [CISA Known Exploited Vulnerabilities catalog]",
		"EPSS 90.0% chance", "higher than 99% of CVEs; percentile 0.99500", "publishing ports: shop/web", "Fixed in 1.2.3", "shop is critical criticality"} {
		if !strings.Contains(text, want) {
			t.Fatalf("rationale lacks %q:\n%s", want, text)
		}
	}
	// The percentile never reads as 100%, whatever it rounds to.
	for p, want := range map[float64]string{1: "higher than 99% of CVEs; percentile 1.00000", 0.99997: "higher than 99% of CVEs; percentile 0.99997", 0.874: "higher than 87% of CVEs; percentile 0.87400"} {
		_, _, f := prioritize(signals{Severity: "HIGH", EPSS: &epss, Percentile: &p})
		if !strings.Contains(f[1].Detail, want) {
			t.Fatalf("percentile %v: %s", p, f[1].Detail)
		}
	}
	// Severity alone, not running anywhere: low.
	score, bucket, factors = prioritize(signals{Severity: "MEDIUM", Status: "affected"})
	if bucket != "P4" || score != 8 || factors[1].Points != -10 || !strings.Contains(factors[2].Detail, "No fixed version (affected)") {
		t.Fatalf("unused medium: %d %s %+v", score, bucket, factors)
	}
	// High and running on a server.
	if _, bucket, _ = prioritize(signals{Severity: "HIGH", Score: 7.5, Fixed: "2", Running: true, InUse: true, Where: "db"}); bucket != "P3" {
		t.Fatalf("running high: %s", bucket)
	}
	// Known exploited and in use is always P1, however low the score.
	if _, bucket, _ = prioritize(signals{Severity: "LOW", Score: 3.1, KEV: true, Host: true, InUse: true, Where: "db"}); bucket != "P1" {
		t.Fatalf("exploited low: %s", bucket)
	}
	// Low criticality lowers the score.
	high, _, _ := prioritize(signals{Severity: "HIGH", Score: 8, Running: true, InUse: true, Criticality: "medium"})
	low, _, f := prioritize(signals{Severity: "HIGH", Score: 8, Running: true, InUse: true, Criticality: "low", CriticalityOf: "lab"})
	if low >= high || f[len(f)-1].Points >= 0 {
		t.Fatalf("criticality %d vs %d %+v", low, high, f)
	}
	if repository("ghcr.io/team/web:1") != "ghcr.io/team/web" || repository("localhost:5000/app@sha256:abc") != "localhost:5000/app" || repository("redis") != "redis" {
		t.Fatal("repository")
	}
	if upgradeCommand("debian 12.1", []string{"libssl3", "bash"}) != "apt-get update && apt-get install --only-upgrade libssl3 bash" || upgradeCommand("gentoo", []string{"x"}) != "" {
		t.Fatal("upgrade command")
	}
}
