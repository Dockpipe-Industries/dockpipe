//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/packagecontract"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTPackageInventoryMatchesDesktopCLI(t *testing.T) {
	const token = "fixture-package-inventory-caller-000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-package-inventory-operator-000000")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := t.TempDir()
	packages := filepath.Join(infrastructure.DockpipeDirRel, "internal", "packages", "workflows")
	write := func(name, source string) {
		t.Helper()
		path := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("dockpipe.config.json", "{}")
	write("capabilities.json", `{"enable":["packages.read"]}`)
	write(filepath.Join(packages, "one", "package.yml"), "kind: workflow\nname: fixture.one\nversion: 1.0.0\ndescription: "+strings.Repeat("x", maxPackageInventoryPageBytes)+"\n")
	write(filepath.Join(packages, "two", "package.yml"), "kind: workflow\nname: fixture.two\nversion: 2.0.0\n")
	write(filepath.Join(packages, "broken", "package.yml"), "kind: [")

	cli, err := captureStdout(t, func() error {
		return cmdPackageList([]string{"--format", "json", "--workdir", workspace})
	})
	if err != nil {
		t.Fatal(err)
	}
	var expected packagecontract.PackageInventory
	if err := json.Unmarshal([]byte(cli), &expected); err != nil {
		t.Fatal(err)
	}
	if len(expected.Packages) < 2 || len(expected.Warnings) == 0 {
		t.Fatal("fixture did not populate the package and warning inventories")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows",
		"--capabilities-file", filepath.Join(workspace, "capabilities.json"))
	client := api.NewClient(base, token, nil)
	session := api.NewClient(base, token, nil)

	_, err = client.ListInstalledPackages(ctx, api.PackageInventoryRequest{Limit: 32})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	input := api.PackageInventoryRequest{Limit: 1}
	actual := packagecontract.PackageInventory{Packages: []packagecontract.InstalledPackage{}, Warnings: []string{}}
	for range len(expected.Packages) + len(expected.Warnings) {
		page, err := client.ListInstalledPackages(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		fromCapability := callWorkflowCapability[api.PackageInventoryPage](t, ctx, session, "dockpipe.package.list", input)
		if !reflect.DeepEqual(page, fromCapability) || page.Snapshot == "" || page.NextOffset != input.Offset+1 {
			t.Fatalf("raw and typed REST inventory pages differed or did not advance: %+v, %+v", page, fromCapability)
		}
		actual.InstallRoot = page.InstallRoot
		actual.Packages = append(actual.Packages, page.Packages...)
		actual.Warnings = append(actual.Warnings, page.Warnings...)
		input.Offset, input.Snapshot = page.NextOffset, page.Snapshot
		if page.Done {
			break
		}
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("raw and typed REST inventory differed from desktop's CLI output: %+v, want %+v", actual, expected)
	}
	write(filepath.Join(packages, "two", "package.yml"), "kind: workflow\nname: fixture.two\nversion: 2.1.0\n")
	_, err = client.ListInstalledPackages(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	_, err = client.ListInstalledPackages(ctx, api.PackageInventoryRequest{Offset: 1})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
}
