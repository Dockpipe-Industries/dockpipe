package application

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnvironmentCompose(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sample.yaml")
	args := []string{"generate", "--name", "Demo", "--kind", "compose", "--project", "demo",
		"--compose-file", "/app/base.yaml", "--compose-file", "/app/local.yaml",
		"--node", "worker", "--fingerprint", strings.Repeat("a", 64), "--file", file}
	if err := cmdEnvironment(args, nil); err != nil {
		t.Fatal(err)
	}

	entry := inspectEnvironmentDefinition("explicit", file, "")
	if entry.Definition == nil || entry.Definition.Compose == nil {
		t.Fatal("missing project")
	}
	project := entry.Definition.Compose
	if project.Worker == nil || project.Worker.Node != "worker" || !slices.Equal(project.Files, []string{"/app/base.yaml", "/app/local.yaml"}) {
		t.Fatal("lost placement or file order")
	}

	entries := []environmentDefinitionEntry{entry}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	observeSelectedEnvironmentDefinitions(ctx, entries, "")
	status := entries[0].Runtime
	if status != nil && len(status.Services) != 0 {
		t.Fatal("paired definition must not observe local Docker")
	}

	if err := cmdEnvironment([]string{"apply", "--file", file}, nil); err == nil {
		t.Fatal("observation must not grant control")
	}
}

func TestEnvironmentComposeInvalid(t *testing.T) {
	base := "schema: dockpipe.environment/v1\nname: Sample\nkind: compose\ncompose:\n  project: demo\n  files: [/app/base.yaml]\n"
	for _, invalid := range []string{
		base + "provision: {workflow: sample}\n",
		base + "  secrets: [literal]\n",
		base + "  worker: {node: worker}\n",
		strings.Replace(base, "/app/base.yaml", "../base.yaml", 1),
		strings.Replace(base, "/app/base.yaml", "/a, /a", 1),
		strings.Replace(base, "demo", "-invalid", 1),
	} {
		if _, err := decodeEnvironment([]byte(invalid)); err == nil {
			t.Fatal("accepted invalid Compose definition")
		}
	}
}
