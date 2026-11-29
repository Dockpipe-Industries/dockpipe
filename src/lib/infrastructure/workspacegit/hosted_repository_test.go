package workspacegit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceGitCatalogReturnsHostedRepositoryIdentities(t *testing.T) {
	root := initGitSessionTestRepo(t)
	ctx := workspaceGitTestContext(t)
	remotes := map[string]string{
		"origin":    "https://operator:fixture-password@github.com/team/project.git",
		"gitlab":    "git@gitlab.com:group/subgroup/project.git",
		"bitbucket": "ssh://git@bitbucket.org/workspace/project.git",
		"azure":     "git@ssh.dev.azure.com:v3/company/project/repo",
		"local":     "/private/fixture/project.git",
		"unknown":   "https://user:fixture-secret@example.com/team/project.git",
		"invalid":   "https://github.com/team/project.git?token=fixture-secret",
	}
	for remote, cloneURL := range remotes {
		mustGitOutput(t, root, "remote", "add", remote, cloneURL)
	}

	snapshot, err := RunWorkspaceGit(ctx, WorkspaceGitRequest{Workdir: root, Action: "catalog"})
	if err != nil {
		t.Fatal(err)
	}
	expected := []HostedRepository{
		{Remote: "azure", Provider: "azure-devops", WebURL: "https://dev.azure.com/company/project/_git/repo"},
		{Remote: "bitbucket", Provider: "bitbucket", WebURL: "https://bitbucket.org/workspace/project"},
		{Remote: "gitlab", Provider: "gitlab", WebURL: "https://gitlab.com/group/subgroup/project"},
		{Remote: "origin", Provider: "github", WebURL: "https://github.com/team/project"},
	}
	if !reflect.DeepEqual(snapshot.Catalog.HostedRepositories, expected) {
		t.Fatalf("hosted repositories = %#v, want %#v", snapshot.Catalog.HostedRepositories, expected)
	}
	if len(snapshot.Catalog.Remotes) != len(remotes) {
		t.Fatal("the catalog lost ordinary remote names")
	}
	wire, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"fixture-password", "fixture-secret", "/private/fixture/project.git"} {
		if strings.Contains(string(wire), forbidden) {
			t.Fatal("the Git catalog serialized a private remote value")
		}
	}
}

func TestWorkspaceGitCatalogWithoutRemotes(t *testing.T) {
	root := initGitSessionTestRepo(t)
	ctx := workspaceGitTestContext(t)
	snapshot, err := RunWorkspaceGit(ctx, WorkspaceGitRequest{Workdir: root, Action: "catalog"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Catalog.HostedRepositories) != 0 || len(snapshot.Catalog.Remotes) != 0 {
		t.Fatal("a repository without remotes returned hosted repository identities")
	}
}
