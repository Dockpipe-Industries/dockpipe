package remote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/model/managedenvironment"
)

func TestComposePairedInventory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	executable := filepath.Join(t.TempDir(), "docker")
	script := `#!/bin/sh
case "$1:$2" in
    container:ls)
        echo '{"ID":"CONTAINER_ID","State":"running"}'
        ;;
    container:inspect)
        echo '{"Id":"CONTAINER_ID","Labels":{"files":"/private/base","oneoff":"False","com.docker.compose.project":"demo","com.docker.compose.service":"web"}}'
        ;;
esac
`
	id := Hash("demo")
	if err := os.WriteFile(executable, []byte(strings.ReplaceAll(script, "CONTAINER_ID", id)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKPIPE_DOCKER_BIN", executable)
	t.Setenv("PATH", filepath.Dir(executable))

	_, admin, worker, config, root, permissions, _ := featureFixture(t)
	permissions.DockerRead = true
	if err := WritePrivate(filepath.Join(root, "features.json"), permissions); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- RunFeatureWorker(ctx, root, config, worker)
	}()
	defer func() {
		cancel()
		<-done
	}()

	var target contract.FeatureTarget
	for ctx.Err() == nil {
		catalogs, err := admin.FeatureCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) == 1 && catalogs[0].DockerRead {
			target = catalogs[0].Target
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	request, err := NewFeatureRequest(target, "", "containers.snapshot", map[string]string{}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	operation, err := admin.SubmitFeature(ctx, request)
	for err == nil && operation.Result == nil && ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
		operation, err = admin.FeatureStatus(ctx, request)
	}
	if err != nil || operation.Result == nil || operation.Status != "success" {
		t.Fatalf("snapshot failed: %s %v", operation.Status, err)
	}

	var snapshot telemetry.DockerSnapshot
	if strings.Contains(string(operation.Result.Payload), "/private") || json.Unmarshal(operation.Result.Payload, &snapshot) != nil {
		t.Fatal("invalid inventory projection")
	}
	project := managedenvironment.ComposeProject{Project: "demo", Files: []string{"/private/base"}}
	services, err := infrastructure.PairedComposeServices(project, snapshot)
	if err != nil || len(services) != 1 || services[0].ID != id {
		t.Fatal("missing paired service", err)
	}

	stop, err := NewFeatureRequest(target, "", "containers.stop", map[string]string{"container": id}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SubmitFeature(ctx, stop); err == nil {
		t.Fatal("read-only worker accepted stop")
	}
}
