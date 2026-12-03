package application

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"dockpipe/src/lib/application/internal/compileconfig"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
)

type workflowTestTarget struct {
	Name        string
	WorkflowDir string
	ConfigPath  string
	ScriptRel   string
	ScriptAbs   string
}

func cmdWorkflowTest(args []string) error {
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Print(workflowTestUsageText)
		return nil
	}
	var (
		workdir string
		only    string
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--workdir" && i+1 < len(args):
			workdir = args[i+1]
			i++
		case args[i] == "--only" && i+1 < len(args):
			only = args[i+1]
			i++
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %s (try: dockpipe workflow test --help)", args[i])
		default:
			return fmt.Errorf("unexpected argument %q", args[i])
		}
	}
	if workdir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		workdir = wd
	}
	return RunWorkflowTestsFromFlags(workdir, only)
}

func RunWorkflowTestsFromFlags(workdir, only string) error {
	root, err := domain.FindProjectRootWithDockpipeConfig(workdir)
	if err != nil {
		return err
	}
	targets, err := discoverWorkflowTestTargets(root, only)
	if err != nil {
		return err
	}
	ids := mergeOperationResultIDs(buildOperationIDs(root, ""), map[string]string{
		"count": strconv.Itoa(len(targets)),
	})
	if strings.TrimSpace(only) != "" {
		ids["workflow"] = strings.TrimSpace(only)
	}
	if len(targets) == 0 {
		ids["result"] = "noop"
		infrastructure.LogOperationResult(os.Stderr, infrastructure.OperationResult{
			Unit:       "workflow.test.workflows",
			Status:     infrastructure.OperationStatusDone,
			DurationMs: 0,
			IDs:        ids,
		})
		return nil
	}
	dockpipeBin, _ := resolveDockpipeBinForChildProcess(root)
	if err := infrastructure.RunOperationWithOptions(os.Stderr, "workflow.test.workflows", "Running workflow tests…", ids, infrastructure.OperationOptions{Spinner: false, ProgressEvery: 5 * time.Second}, func() error {
		for _, target := range targets {
			targetIDs := mergeOperationResultIDs(buildOperationIDs(root, ""), map[string]string{
				"workflow": target.Name,
				"script":   filepath.ToSlash(target.ScriptRel),
			})
			if err := infrastructure.RunOperationWithOptions(os.Stderr, "workflow.test.workflow", "Running workflow test…", targetIDs, infrastructure.OperationOptions{Spinner: false, ProgressEvery: 5 * time.Second}, func() error {
				if err := runWorkflowTestTarget(root, target, dockpipeBin); err != nil {
					return fmt.Errorf("workflow %q test: %w", target.Name, err)
				}
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}

func discoverWorkflowTestTargets(workdir, only string) ([]workflowTestTarget, error) {
	only = strings.TrimSpace(only)
	if only != "" && strings.ContainsRune(only, os.PathListSeparator) {
		return nil, fmt.Errorf("workflow test --only accepts one workflow name")
	}
	cfg, err := compileconfig.Load(workdir)
	if err != nil {
		return nil, err
	}
	discovery := workflowTestDiscovery{only: only, seen: make(map[string]struct{})}
	for _, root := range compileconfig.WorkflowRoots(cfg, workdir) {
		absolute, err := filepath.Abs(filepath.Clean(root))
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(absolute)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		if err := discovery.scan(context.Background(), os.DirFS(absolute), ".", absolute); err != nil {
			return nil, err
		}
	}
	return discovery.sorted(), nil
}

type workflowTestDiscovery struct {
	only       string
	seen       map[string]struct{}
	targets    []workflowTestTarget
	visitLimit int
	visited    int
}

func (discovery *workflowTestDiscovery) scan(ctx context.Context, filesystem fs.FS, start, base string) error {
	return fs.WalkDir(filesystem, start, func(filename string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if discovery.visitLimit != 0 {
			discovery.visited++
			if discovery.visited > discovery.visitLimit {
				return fmt.Errorf("workflow test discovery exceeded the workspace scan limit")
			}
			if entry.IsDir() && strings.EqualFold(entry.Name(), ".git") {
				return fs.SkipDir
			}
		}
		if entry.IsDir() || entry.Name() != "config.yml" {
			return nil
		}

		directory := path.Dir(filename)
		workflowDir := filepath.Join(base, filepath.FromSlash(directory))
		name := filepath.Base(workflowDir)
		if strings.HasPrefix(name, ".") || (discovery.only != "" && name != discovery.only) {
			return nil
		}
		if _, found := discovery.seen[name]; found {
			return nil
		}
		if discovery.visitLimit != 0 {
			info, err := fs.Stat(filesystem, filename)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		for _, script := range []string{"tests/run.sh", "tests/run.ps1", "tests/run.cmd", "tests/run.bat"} {
			candidate := path.Join(directory, script)
			info, err := fs.Stat(filesystem, candidate)
			if err != nil || info.IsDir() || (discovery.visitLimit != 0 && !info.Mode().IsRegular()) {
				continue
			}
			discovery.seen[name] = struct{}{}
			discovery.targets = append(discovery.targets, workflowTestTarget{
				Name:        name,
				WorkflowDir: workflowDir,
				ConfigPath:  filepath.Join(base, filepath.FromSlash(filename)),
				ScriptRel:   script,
				ScriptAbs:   filepath.Join(base, filepath.FromSlash(candidate)),
			})
			break
		}
		return nil
	})
}

func (discovery *workflowTestDiscovery) sorted() []workflowTestTarget {
	sort.Slice(discovery.targets, func(i, j int) bool {
		return discovery.targets[i].Name < discovery.targets[j].Name
	})
	return discovery.targets
}

func runWorkflowTestTarget(workdir string, target workflowTestTarget, exe string) error {
	cmd, bashExe, err := dockpipeScriptCommand(target.ScriptAbs)
	if err != nil {
		return err
	}
	cmd.Dir = target.WorkflowDir
	cmd.Env = append(os.Environ(),
		"DOCKPIPE_WORKDIR="+workdir,
		"DOCKPIPE_WORKFLOW_TEST=1",
		"DOCKPIPE_WORKFLOW_NAME="+target.Name,
		"DOCKPIPE_WORKFLOW_ROOT="+target.WorkflowDir,
		"DOCKPIPE_WORKFLOW_CONFIG="+target.ConfigPath,
		"DOCKPIPE_WORKFLOW_TEST_SCRIPT="+target.ScriptRel,
		"DOCKPIPE_BIN="+exe,
	)
	if bashExe != "" {
		cmd.Env = upsertEnvLocal(cmd.Env, "DOCKPIPE_HOST_BASH_BIN", bashExe)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

const workflowTestUsageText = `dockpipe workflow test

Run workflow-local tests from the current project/workdir. Workflow tests are
discovered from on-disk workflow directories that contain:
  tests/run.sh
  tests/run.ps1
  tests/run.cmd
  tests/run.bat

Usage:
  dockpipe workflow test [--workdir <path>] [--only <workflow>]

Options:
  --workdir <path>   Project/worktree root (default: current directory)
  --only <workflow>  Run one workflow by directory name
`
