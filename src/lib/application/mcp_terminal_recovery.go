package application

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"slices"
	"time"

	"dockpipe/src/lib/infrastructure/remote"
)

func runMCPTerminalRecovery(ctx context.Context, args []string, output io.Writer) error {
	if len(args) == 0 || args[0] != "list" && args[0] != "reconcile" {
		return usageError(mcpUsage)
	}
	mode := args[0]
	flags := flag.NewFlagSet("mcp terminal-recovery "+mode, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	workdir := flags.String("workdir", "", "Absolute serving workspace")
	configFile := flags.String("capabilities-file", "", "Operator capability configuration outside the workspace")
	var id, digest string
	if mode == "reconcile" {
		flags.StringVar(&id, "receipt", "", "Original terminal receipt ID")
		flags.StringVar(&digest, "expected-sha256", "", "Reviewed terminal receipt digest")
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 ||
		!filepath.IsAbs(*workdir) || !filepath.IsAbs(*configFile) ||
		(mode == "reconcile" && (id == "" || digest == "")) {
		return usageError(mcpUsage)
	}
	workspace, err := filepath.EvalSymlinks(*workdir)
	if err != nil {
		return err
	}
	config, err := loadMCPCapabilities(workspace, *configFile)
	if err != nil {
		return err
	}
	if !slices.Contains(config.Enable, "terminal") || config.LocalTerminalState == "" {
		return errors.New("terminal recovery requires a configured persistent embedded terminal worker")
	}
	terminal := remote.LocalTerminal{Workspace: workspace, StateRoot: config.LocalTerminalState}
	if mode == "list" {
		receipts, err := remote.ListLocalTerminalRecovery(terminal)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(receipts)
	}

	recovery, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	if err := remote.ReconcileLocalTerminalRecovery(recovery, terminal, id, digest); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(struct {
		Receipt    string `json:"receipt"`
		Reconciled bool   `json:"reconciled"`
	}{Receipt: id, Reconciled: true})
}
