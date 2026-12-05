package workspacegit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceGitIgnoresMalformedPrivateRefsAndTracksActionRefs(t *testing.T) {
	root := initGitSessionTestRepo(t)
	privateRef := filepath.Join(root, ".git", "refs", "private-tool", "invalid")
	if err := os.MkdirAll(filepath.Dir(privateRef), 0o755); err != nil {
		t.Fatal(err)
	}
	invalid := strings.Repeat("0", 40) + "\n"
	if err := os.WriteFile(privateRef, []byte(invalid), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := workspaceGitTestContext(t)
	before, err := RunWorkspaceGit(ctx, WorkspaceGitRequest{Workdir: root, Action: "status"})
	if err != nil {
		t.Fatalf("unrelated private ref disabled status: %v", err)
	}
	for _, reference := range []string{"refs/heads/review", "refs/remotes/origin/review", "refs/tags/review"} {
		mustGitOutput(t, root, "update-ref", reference, "HEAD")
		after, err := RunWorkspaceGit(ctx, WorkspaceGitRequest{Workdir: root, Action: "status"})
		if err != nil {
			t.Fatal(err)
		}
		if before.Snapshot == after.Snapshot {
			t.Fatalf("snapshot did not include %s", reference)
		}
		before = after
	}
	content, err := os.ReadFile(privateRef)
	if err != nil || string(content) != invalid {
		t.Fatal("status changed the private ref instead of leaving it alone")
	}
}

func TestWorkspaceGitSnapshotTracksPackedStashFromLinkedWorktree(t *testing.T) {
	root := initGitSessionTestRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	mustGitOutput(t, root, "worktree", "add", "--detach", linked, "HEAD")
	before := gitWorkspaceStatus(t, linked)

	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("saved edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGitOutput(t, root, "stash", "push", "-m", "shared stash")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("second saved edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGitOutput(t, root, "stash", "push", "-m", "second shared stash")
	mustGitOutput(t, root, "pack-refs", "--all")

	ctx := workspaceGitTestContext(t)
	reflog, err := readWorkspaceGitStashIdentity(ctx, linked)
	if err != nil {
		t.Fatal(err)
	}
	want := mustGitOutput(t, linked, "stash", "list", "--format=%H%x00%gd")
	if strings.Count(want, "\x00") != 2 || string(reflog) != want {
		t.Fatal("snapshot reflog differs from Git's stash listing")
	}

	packed := gitWorkspaceStatus(t, linked)
	if packed.Snapshot == before.Snapshot || len(packed.Changes) != 0 {
		t.Fatal("linked worktree snapshot did not track the packed stash")
	}

	mustGitOutput(t, root, "stash", "clear")
	reflog, err = readWorkspaceGitStashIdentity(ctx, linked)
	if err != nil || len(reflog) != 0 {
		t.Fatalf("reading a stash cleared after enumeration: got %q, %v", reflog, err)
	}

	after := gitWorkspaceStatus(t, linked)
	if after.Snapshot != before.Snapshot {
		t.Fatal("clearing the stash did not restore the original snapshot")
	}
}
