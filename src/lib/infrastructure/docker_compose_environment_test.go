package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"text/template"

	"dockpipe/src/lib/model/managedenvironment"
)

func TestComposeInventory(t *testing.T) {
	project := managedenvironment.ComposeProject{Project: "demo", Files: []string{"/base", "/override"}}
	row := `{"id":"` + strings.Repeat("c", 64) + `","state":"running","service":"db","files":"/base,/override","project":"demo","oneoff":"False","status":"Up 1 minute","owner":""}`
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
	oneOffID := strings.Repeat("a", 64)
	project := managedenvironment.ComposeProject{Project: "demo", Files: []string{"/private/base"}}
	snapshot := collectDockerInventory(t.Context(), func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] != "container" {
			return nil, nil
		}
		if args[1] == "ls" {
			return []byte(`{"ID":"` + id + `","State":"running","Status":"Up (healthy)"}
{"ID":"` + oneOffID + `","State":"exited","Status":"Exited (0)"}`), nil
		}
		return []byte(`{"Id":"` + id + `","Labels":{"files":"/private/base","oneoff":"False","com.docker.compose.project":"demo","com.docker.compose.service":"web"}}
{"Id":"` + oneOffID + `","Labels":{"files":"/private/base","oneoff":"True","com.docker.compose.project":"demo","com.docker.compose.service":"web"}}`), nil
	})

	encoded, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(encoded), "/private") {
		t.Fatal("worker exposed paths")
	}
	services, err := PairedComposeServices(project, snapshot)
	if err != nil || len(services) != 1 || services[0].ID != id || services[0].Health != "healthy" {
		t.Fatal("worker projection failed", err)
	}
	if _, err := ComposeServiceID(append(services, services...), "web"); err == nil {
		t.Fatal("accepted scaled service")
	}

	delete(snapshot.Topology[1].Labels, "com.docker.compose.oneoff")
	if _, err := PairedComposeServices(project, snapshot); err == nil {
		t.Fatal("accepted unclassified container without file identity")
	}

	snapshot.Topology[1].Labels["com.docker.compose.oneoff"] = "true"
	project.Files = []string{"/other"}
	if _, err := PairedComposeServices(project, snapshot); err == nil {
		t.Fatal("accepted unrelated project files")
	}
}

// Model the Docker CLI formatter surface before HealthStatus was available.
type composeContainerFormatter struct {
	ID     string
	State  string
	Status string
}

func (composeContainerFormatter) Label(key string) string {
	switch key {
	case "com.docker.compose.project":
		return "demo"
	case "com.docker.compose.service":
		return "web"
	case "com.docker.compose.project.config_files":
		return "/base"
	case "com.docker.compose.oneoff":
		return "False"
	default:
		return ""
	}
}

func TestComposeInventoryWithStatusFormatter(t *testing.T) {
	functions := template.FuncMap{
		"json": func(value string) (string, error) {
			encoded, err := json.Marshal(value)
			return string(encoded), err
		},
	}
	format, err := template.New("container").Funcs(functions).Parse(composeInventoryFormat)
	if err != nil {
		t.Fatal(err)
	}

	project := managedenvironment.ComposeProject{Project: "demo", Files: []string{"/base"}}
	for _, test := range []struct {
		status string
		health string
	}{
		{"Up 1 minute (healthy)", "healthy"},
		{"Up 1 minute (unhealthy)", "unhealthy"},
		{"Up 1 minute (health: starting)", "starting"},
		{"Up 1 minute", ""},
	} {
		t.Run(test.status, func(t *testing.T) {
			container := composeContainerFormatter{
				ID:     strings.Repeat("c", 64),
				State:  "running",
				Status: test.status,
			}
			var output bytes.Buffer
			if err := format.Execute(&output, container); err != nil {
				t.Fatal(err)
			}

			services, err := composeServices(project, output.Bytes())
			if err != nil || len(services) != 1 || services[0].Health != test.health {
				t.Fatalf("expected health %q, got %v, error %v", test.health, services, err)
			}
		})
	}
}
