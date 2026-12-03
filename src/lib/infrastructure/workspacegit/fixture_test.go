package workspacegit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const gitFixtureMaintenanceConfig = `
[maintenance]
	auto = false
[gc]
	auto = 0
[receive]
	autogc = false
`

func initGitSessionTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	appendGitTestConfig(t, filepath.Join(repo, ".git", "config"), gitFixtureMaintenanceConfig+`
[user]
	email = test@example.invalid
	name = Dockpipe Test
[core]
	autocrlf = false
`)

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-m", "init")
	return repo
}

func initBareGitSessionTestRepo(t *testing.T, repo string) {
	t.Helper()
	mustGitOutput(t, repo, "init", "--bare")
	appendGitTestConfig(t, filepath.Join(repo, "config"), gitFixtureMaintenanceConfig)
}

// Write fixture-only settings in one operation. Automatic housekeeping adds
// extra Git processes to short-lived repositories, including local push targets.
func appendGitTestConfig(t *testing.T, path, contents string) {
	t.Helper()
	config, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}

	_, writeErr := config.WriteString(contents)
	if err := errors.Join(writeErr, config.Close()); err != nil {
		t.Fatal(err)
	}
}

func mustGitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git -C %s %v: %v", dir, args, err)
	}
	return string(out)
}
