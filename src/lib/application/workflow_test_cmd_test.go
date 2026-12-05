package application

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRunWorkflowTestsFromFlagsRunsWorkflowLocalTests(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "dockpipe.config.json"), []byte(`{"compile":{"workflows":["workflows"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	wfDir := filepath.Join(repo, "workflows", "demo")
	if err := os.MkdirAll(filepath.Join(wfDir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "config.yml"), []byte("name: demo\nsteps: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "tests", "run.sh"), []byte("#!/usr/bin/env bash\nset -euo pipefail\nprintf ok > \"$DOCKPIPE_WORKDIR/demo.workflow.test\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stderr, err := captureResultStderr(t, func() error {
		return RunWorkflowTestsFromFlags(repo, "")
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"unit=workflow.test.workflows",
		"unit=workflow.test.workflow",
		"workflow=demo",
		"script=tests/run.sh",
		"status=done",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("expected workflow test stderr to contain %q, got:\n%s", want, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "demo.workflow.test")); err != nil {
		t.Fatalf("expected workflow test output: %v", err)
	}
}

func TestRunWorkflowTestsFromFlagsNoMatchEmitsNoopResult(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "dockpipe.config.json"), []byte(`{"compile":{"workflows":["workflows"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr, err := captureResultStderr(t, func() error {
		return RunWorkflowTestsFromFlags(repo, "missing")
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"unit=workflow.test.workflows",
		"workflow=missing",
		"result=noop",
		"status=done",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("expected noop workflow test stderr to contain %q, got:\n%s", want, stderr)
		}
	}
}

func TestRunWorkflowTestsFromFlagsUsesConfiguredRoots(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "dockpipe.config.json"), []byte(`{"compile":{"workflows":["custom-workflows"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	wfDir := filepath.Join(repo, "custom-workflows", "alpha")
	if err := os.MkdirAll(filepath.Join(wfDir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "config.yml"), []byte("name: alpha\nsteps: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "tests", "run.sh"), []byte("#!/usr/bin/env bash\nset -euo pipefail\nprintf ok > \"$DOCKPIPE_WORKDIR/alpha.workflow.test\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RunWorkflowTestsFromFlags(repo, "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "alpha.workflow.test")); err != nil {
		t.Fatalf("expected configured-root workflow test output: %v", err)
	}
}

func TestBoundedWorkflowTestDiscoveryKeepsLexicalWinner(t *testing.T) {
	filesystem := fstest.MapFS{
		"b/demo/config.yml":         {},
		"b/demo/tests/run.sh":       {},
		"a/demo/config.yml":         {},
		"a/demo/tests/run.sh":       {},
		".git/ignored/config.yml":   {},
		".git/ignored/tests/run.sh": {},
	}
	base := t.TempDir()

	discovery := workflowTestDiscovery{seen: make(map[string]struct{}), visitLimit: 12}
	if err := discovery.scan(t.Context(), filesystem, ".", base); err != nil {
		t.Fatal(err)
	}
	targets := discovery.sorted()
	if len(targets) != 1 || targets[0].ConfigPath != filepath.Join(base, "a", "demo", "config.yml") {
		t.Fatalf("unexpected discovered tests: %+v", targets)
	}

	discovery = workflowTestDiscovery{seen: make(map[string]struct{}), visitLimit: 11}
	if err := discovery.scan(t.Context(), filesystem, ".", base); !errors.Is(err, errWorkflowTestScanLimit) {
		t.Fatalf("expected scan limit, got %v", err)
	}
}

func TestDeliveredWorkflowTestHelp(t *testing.T) {
	if err := cmdWorkflowTestDelivered([]string{"--help"}); err != nil {
		t.Fatalf("help failed: %v", err)
	}
	if err := cmdWorkflowTestDelivered([]string{"--unknown"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func TestBoundedWorkflowTestDiscoveryCapsDirectoryReads(t *testing.T) {
	filesystem := workflowTestScanFileSystem{
		FS: fstest.MapFS{
			"one": {}, "two": {}, "three": {}, "four": {},
		},
		readCount: new(int),
	}
	discovery := workflowTestDiscovery{seen: make(map[string]struct{}), visitLimit: 2}
	if err := discovery.scan(t.Context(), filesystem, ".", t.TempDir()); !errors.Is(err, errWorkflowTestScanLimit) {
		t.Fatalf("expected scan limit, got %v", err)
	}
	if *filesystem.readCount != 2 {
		t.Fatalf("directory read requested %d entries, want remaining budget plus one", *filesystem.readCount)
	}
}

type workflowTestScanFileSystem struct {
	fs.FS
	readCount *int
}

func (filesystem workflowTestScanFileSystem) Open(name string) (fs.File, error) {
	file, err := filesystem.FS.Open(name)
	if err != nil {
		return nil, err
	}
	reader, ok := file.(fs.ReadDirFile)
	if !ok {
		return file, nil
	}
	return workflowTestScanDirectory{ReadDirFile: reader, readCount: filesystem.readCount}, nil
}

type workflowTestScanDirectory struct {
	fs.ReadDirFile
	readCount *int
}

func (directory workflowTestScanDirectory) ReadDir(count int) ([]fs.DirEntry, error) {
	*directory.readCount = count
	return directory.ReadDirFile.ReadDir(count)
}
