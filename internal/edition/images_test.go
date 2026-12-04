package edition

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestRunningProduct: messages name WeManageIt until Core chooses an
// edition, then the edition's product.
func TestRunningProduct(t *testing.T) {
	defer SetRunning(Edition{})
	if got := Product(); got != "WeManageIt" {
		t.Fatalf("before SetRunning %q", got)
	}
	SetRunning(MustGet(Status))
	if got := Product(); got != "WeMonitorIt" {
		t.Fatalf("status %q", got)
	}
	SetRunning(Edition{})
	if got := Product(); got != "WeManageIt" {
		t.Fatalf("zero edition %q", got)
	}
}

// TestPublishedApps keeps the standalone apps' packaging in step with the
// editions: each app scripts/image-args.sh builds is an edition whose image
// key is the image's name and whose product is its title, CI builds and
// releases it, and it has a Compose file that runs that image by default.
func TestPublishedApps(t *testing.T) {
	script, err := os.ReadFile("../../scripts/image-args.sh")
	if err != nil {
		t.Fatal(err)
	}
	ci, err := os.ReadFile("../../.gitlab-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	apps := regexp.MustCompile(`(?m)^([a-z0-9]+)\) edition=([a-z]+) title=([A-Za-z]+) ;;$`).FindAllStringSubmatch(string(script), -1)
	if len(apps) == 0 {
		t.Fatal("scripts/image-args.sh lists no standalone apps")
	}
	editionImages := regexp.MustCompile(`(?m)^  EDITION_IMAGES: (.*)$`).FindStringSubmatch(string(ci))
	matrix := regexp.MustCompile(`(?m)^      - IMAGE: \[(.*)\]$`).FindStringSubmatch(string(ci))
	if editionImages == nil || matrix == nil {
		t.Fatal(".gitlab-ci.yml has no EDITION_IMAGES or images matrix")
	}
	inList := func(list, sep, name string) bool {
		for _, s := range strings.Split(list, sep) {
			if strings.TrimSpace(s) == name {
				return true
			}
		}
		return false
	}
	published := 0
	for _, app := range apps {
		image, id, title := app[1], app[2], app[3]
		e, err := Get(id)
		if err != nil || e.IsFull() {
			t.Errorf("%s: edition %q is not a standalone edition: %v", image, id, err)
			continue
		}
		if e.ImageKey != image || e.Product != title {
			t.Errorf("%s: edition %s has image key %q and product %q", image, id, e.ImageKey, e.Product)
		}
		if !inList(editionImages[1], " ", image) || !inList(matrix[1], ",", image) {
			t.Errorf("%s: not in EDITION_IMAGES (%s) and the images matrix (%s)", image, editionImages[1], matrix[1])
		}
		compose, err := os.ReadFile("../../compose." + id + ".yaml")
		if err != nil {
			t.Errorf("%s: %v", image, err)
		} else if !strings.Contains(string(compose), "${WMI_IMAGE:-"+image+"}") {
			t.Errorf("compose.%s.yaml does not run the %s image by default", id, image)
		}
		published++
	}
	for _, image := range strings.Fields(editionImages[1]) {
		found := false
		for _, app := range apps {
			found = found || app[1] == image
		}
		if !found {
			t.Errorf("EDITION_IMAGES lists %s, which scripts/image-args.sh does not build", image)
		}
	}
	// No registry address is built into the Compose files: only a
	// placeholder the operator replaces.
	for _, app := range apps {
		compose, _ := os.ReadFile("../../compose." + app[2] + ".yaml")
		if !strings.Contains(string(compose), "${WMI_REGISTRY:-registry.example.com/") {
			t.Errorf("compose.%s.yaml does not take its registry from WMI_REGISTRY", app[2])
		}
	}
	if published == 0 {
		t.Fatal("no app checked")
	}
}
