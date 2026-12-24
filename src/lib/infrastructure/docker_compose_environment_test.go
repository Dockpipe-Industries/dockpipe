package infrastructure

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"dockpipe/src/lib/model/managedenvironment"
)

func TestComposeInventory(t *testing.T) {
	project := managedenvironment.ComposeProject{Project: "demo", Files: []string{"/base", "/override"}}
	row := `{"id":"` + strings.Repeat("c", 64) + `","state":"running","service":"db","files":"/base,/override","project":"demo","oneoff":"False","health":"none","owner":""}`
	services, err := composeServices(project, []byte(row))
	if err != nil || len(services) != 1 || services[0].Service != "db" {
		t.Fatalf("unexpected inventory %v %v", services, err)
	}

	for _, invalid := range []string{
		strings.Replace(row, "/base,/override", "/override,/base", 1),
		strings.Replace(row, "demo", "other", 1),
		strings.Replace(row, `"owner":""`, `"owner":"another"`, 1),
		strings.Replace(row, "running", "secret-marker", 1),
		"invalid",
	} {
		services, err := composeServices(project, []byte(row+"\n"+invalid))
		if err == nil || len(services) != 0 || strings.Contains(err.Error(), "secret-marker") {
			t.Fatal("invalid inventory must fail closed")
		}
	}
}

func TestComposeWorkerProjection(t *testing.T) {
	id := strings.Repeat("f", 64)
	project := managedenvironment.ComposeProject{Project: "demo", Files: []string{"/private/base"}}
	snapshot := collectDockerInventory(t.Context(), func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] != "container" {
			return nil, nil
		}
		if args[1] == "ls" {
			return []byte(`{"ID":"` + id + `","State":"running","Status":"Up (healthy)"}`), nil
		}
		return []byte(`{"Id":"` + id + `","Labels":{"files":"/private/base","oneoff":"False","com.docker.compose.project":"demo","com.docker.compose.service":"web"}}`), nil
	})

	encoded, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(encoded), "/private") {
		t.Fatal("worker exposed paths")
	}
	services, err := PairedComposeServices(project, snapshot)
	if err != nil || len(services) != 1 || services[0].Health != "healthy" {
		t.Fatal("worker projection failed", err)
	}
	if _, err := ComposeServiceID(append(services, services...), "web"); err == nil {
		t.Fatal("accepted scaled service")
	}

	project.Files = []string{"/other"}
	if _, err := PairedComposeServices(project, snapshot); err == nil {
		t.Fatal("accepted unrelated project files")
	}
}
