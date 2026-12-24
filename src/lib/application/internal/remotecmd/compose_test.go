package remotecmd

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/model/managedenvironment"
)

func TestComposeTarget(t *testing.T) {
	worker := contract.ConnectionMember{Node: "worker", Fingerprint: strings.Repeat("a", 64)}
	catalog := contract.FeatureCatalog{DockerRead: true, Target: featureRequestFixture(t).Target}
	catalog.Target.Node = worker.Node
	target, err := composeTarget([]contract.FeatureCatalog{catalog}, worker)
	if err != nil || target != catalog.Target {
		t.Fatal("captured generation lost")
	}

	denied := catalog
	denied.DockerRead = false
	stale := catalog
	stale.Target.Fingerprint = strings.Repeat("f", 64)
	for _, entries := range [][]contract.FeatureCatalog{nil, {denied}, {stale}, {catalog, catalog}} {
		if _, err := composeTarget(entries, worker); err == nil {
			t.Fatal("unverified worker accepted")
		}
	}
}

func TestComposeBindingReview(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("resolver fixture requires bash")
	}
	root := forwardingTestProject(t)
	file := filepath.Join(root, "compose.yaml")
	writeForwardingFixture(t, file, "services: {web: {image: example}}")
	installForwardingResolver(t, root, `
IFS= read -r input || true
case "$input" in
    *OTHER_REFERENCE*) exit 1 ;;
esac
printf '{"schema":"dockpipe.secret-environment/v1","values":{"TOKEN":"%s"}}' "$FIXTURE_ROTATION"
`)
	selection := &secretenv.Selection{Environment: "development", Bindings: []string{"TOKEN"}}
	project := &managedenvironment.ComposeProject{Project: "demo", Files: []string{file}, Secrets: selection}
	definition := managedenvironment.Definition{Schema: managedenvironment.Schema, Name: "Demo", Kind: "compose", Compose: project}
	digest, values, err := ComposeReview(t.Context(), definition, "web", "")
	if err != nil || values != nil || digest == "" {
		t.Fatalf("preview failed: %v", err)
	}

	for _, rotation := range []string{"first", "second"} {
		t.Setenv("FIXTURE_ROTATION", rotation)
		current, values, err := ComposeReview(t.Context(), definition, "web", digest)
		if err != nil || current != digest || len(values) != 1 || values["TOKEN"] != rotation {
			t.Fatalf("rotation failed: %v", err)
		}
	}

	selection.Bindings = []string{"OTHER"}
	if _, _, err := ComposeReview(t.Context(), definition, "web", digest); err == nil {
		t.Fatal("changed binding reused prior review")
	}
}
