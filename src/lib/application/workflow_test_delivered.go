package application

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
)

// A delivery worker selects this command only after the broker and worker
// verify the submitted bundle and stage it in a fresh, private work directory.
func cmdWorkflowTestDelivered(args []string) error {
	flags := flag.NewFlagSet("workflow test-delivered", flag.ContinueOnError)
	workdir := flags.String("workdir", "", "private delivery directory")
	workflow := flags.String("path", "", "staged workflow path")
	script := flags.String("script", "", "staged workflow test entrypoint")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if flags.NArg() != 0 || !filepath.IsAbs(*workdir) || !contract.IsWorkflowTestScript(*workflow, *script) {
		return errors.New("workflow test-delivered requires a delivery directory and its exact workflow-local test entrypoint")
	}
	config := filepath.Join(*workdir, filepath.FromSlash(*workflow))
	filename := filepath.Join(*workdir, filepath.FromSlash(*script))
	for _, path := range []string{config, filename} {
		if err := infrastructure.ValidateUnlinkedPath(path); err != nil {
			return fmt.Errorf("staged workflow test path is unavailable: %w", err)
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("staged workflow test requires regular source files")
		}
	}
	directory := filepath.Dir(config)
	relative, err := filepath.Rel(directory, filename)
	if err != nil {
		return err
	}
	target := workflowTestTarget{
		Name: filepath.Base(directory), WorkflowDir: directory, ConfigPath: config, ScriptRel: filepath.ToSlash(relative), ScriptAbs: filename,
	}

	executable, err := resolveDockpipeBinForChildProcess(*workdir)
	if err != nil {
		return err
	}

	return runWorkflowTestTarget(*workdir, target, executable)
}
