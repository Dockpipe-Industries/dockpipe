package workspacegit

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWorkspaceGitHeadMatchesIndividualGitQueries(t *testing.T) {
	root := initGitSessionTestRepo(t)
	commit := strings.TrimSpace(mustGitOutput(t, root, "rev-parse", "HEAD"))
	mustGitOutput(t, root, "update-ref", "refs/heads/plain", commit)
	mustGitOutput(t, root, "update-ref", "refs/heads/review", commit)
	mustGitOutput(t, root, "update-ref", "refs/tags/review", commit)
	mustGitOutput(t, root, "symbolic-ref", "refs/heads/alias", "refs/heads/review")

	check := func(t *testing.T) {
		t.Helper()
		ctx := workspaceGitTestContext(t)
		wantBranch, err := workspaceGitCommand(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
		if err != nil && !workspaceGitMissingRef(err) {
			t.Fatal(err)
		}
		wantHead, err := workspaceGitCommand(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
		if err != nil && !workspaceGitMissingRef(err) {
			t.Fatal(err)
		}

		branch, head, err := readWorkspaceGitHead(ctx, root)
		if err != nil || branch != strings.TrimSpace(string(wantBranch)) || head != strings.TrimSpace(string(wantHead)) {
			t.Fatalf("got branch %q and HEAD %q (%v), want %q and %q", branch, head, err, wantBranch, wantHead)
		}
	}
	for _, test := range []struct {
		name string
		ref  string
	}{
		{"attached", "refs/heads/plain"},
		{"unborn", "refs/heads/unborn"},
		{"branch and tag share a name", "refs/heads/review"},
		{"symbolic ref chain", "refs/heads/alias"},
		{"symbolic HEAD points to a tag", "refs/tags/review"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mustGitOutput(t, root, "symbolic-ref", "HEAD", test.ref)
			check(t)
		})
	}
	mustGitOutput(t, root, "update-ref", "refs/tags/HEAD", commit)
	t.Run("unborn with a tag named HEAD", func(t *testing.T) {
		mustGitOutput(t, root, "symbolic-ref", "HEAD", "refs/heads/unborn")
		check(t)
	})
	t.Run("detached with a tag named HEAD", func(t *testing.T) {
		mustGitOutput(t, root, "checkout", "--detach", "refs/heads/plain")
		check(t)
	})
}

func TestWorkspaceGitSafePathNormalizesRootSeparators(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	invalidPaths := []string{"../outside", "nested/../../outside", "/outside"}
	if runtime.GOOS == "windows" {
		invalidPaths = append(invalidPaths, `\outside`, `C:outside`, `C:/outside`, `\\server\share\outside`, "NUL")
	}
	for _, reportedRoot := range []string{root, filepath.ToSlash(root), root + string(filepath.Separator) + "."} {
		for _, path := range []string{"file.txt", "nested/file.txt"} {
			absolute, err := workspaceGitSafePath(reportedRoot, path)
			want := filepath.Join(root, filepath.FromSlash(path))
			if err != nil || absolute != want {
				t.Fatalf("root %q path %q: got %q, %v; want %q", reportedRoot, path, absolute, err, want)
			}
		}
		for _, path := range invalidPaths {
			if absolute, err := workspaceGitSafePath(reportedRoot, path); err == nil {
				t.Fatalf("accepted escaped path %q as %q", path, absolute)
			}
		}
	}
}

func TestWorkspaceGitSafePathRejectsLinkedParent(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "linked")); err != nil {
		t.Skipf("host cannot create directory symlinks: %v", err)
	}
	_, err := workspaceGitSafePath(filepath.ToSlash(root), "linked/file.txt")
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("linked parent was not rejected: %v", err)
	}
}

func TestWorkspaceGitSnapshotReadsLinkedWorktreeMetadata(t *testing.T) {
	for _, name := range []string{"ordinary", "newline"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			if name == "newline" {
				if runtime.GOOS == "windows" {
					t.Skip("Windows paths cannot contain newlines")
				}
				parent = filepath.Join(parent, "workspace\nparent")
				if err := os.Mkdir(parent, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			main := initGitSessionTestRepo(t)
			linked := filepath.Join(parent, "linked")
			mustGitOutput(t, main, "worktree", "add", "--detach", linked)
			head := strings.TrimSpace(mustGitOutput(t, linked, "rev-parse", "HEAD"))
			gitDirectory := strings.TrimSuffix(mustGitOutput(t, linked, "rev-parse", "--absolute-git-dir"), "\n")
			if err := os.WriteFile(filepath.Join(gitDirectory, "MERGE_HEAD"), []byte(head+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			linkedSnapshot := gitWorkspaceStatus(t, linked)
			if linkedSnapshot.Branch != "" || linkedSnapshot.Head != head ||
				linkedSnapshot.Operation == nil || linkedSnapshot.Operation.Kind != "merge" ||
				linkedSnapshot.Operation.Current != head {
				t.Fatalf("linked worktree snapshot missed its own operation: %+v", linkedSnapshot)
			}

			mainSnapshot := gitWorkspaceStatus(t, main)
			if mainSnapshot.Operation != nil {
				t.Fatalf("linked worktree metadata leaked into the main worktree: %+v", mainSnapshot.Operation)
			}
		})
	}
}
