package application

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/mcpbundle"
	"dockpipe/src/lib/infrastructure/mcpregistry"
	mcpmodel "dockpipe/src/lib/model/mcp"
)

const mcpUsage = `dockpipe mcp serve --workdir /absolute/workspace (--workflow-file /absolute/config.yml | --allow-submitted-workflows) [--port port] [--allow-cli-invocations]
dockpipe mcp registry search [--search text] [--cursor cursor] [--limit 1..100]
dockpipe mcp registry versions --name namespace/server
dockpipe mcp registry show --name namespace/server [--version version|latest]
dockpipe mcp config validate [--workdir path]
dockpipe mcp terminal-recovery list --workdir /absolute/workspace --capabilities-file /absolute/capabilities.json
dockpipe mcp terminal-recovery reconcile --workdir /absolute/workspace --capabilities-file /absolute/capabilities.json --receipt ID --expected-sha256 SHA256
dockpipe mcp bundle inspect --path archive.mcpb --sha256 digest --platform linux|darwin|win32 --arch amd64|arm64
dockpipe mcp bundle install --workdir project --path archive.mcpb --sha256 digest --platform linux|darwin|win32 --arch amd64|arm64

Directory fields require --user-config bindings.json --workspace-root /authorized/root.

Bundle inspection is inert. Explicit bundle installation only materializes verified
artifacts; it does not register, launch, resolve secrets or expose a gateway.
`

type mcpRegistryReader interface {
	Search(context.Context, mcpregistry.Query) (mcpmodel.RegistryPage, error)
	Versions(context.Context, string) (mcpmodel.RegistryPage, error)
	Version(context.Context, string, string) (mcpmodel.RegistryRecord, error)
}

func cmdMCP(args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if len(args) > 0 && args[0] == "serve" {
		return serveWorkflowMCP(ctx, args[1:], os.Stdout)
	}
	return runMCP(ctx, args, os.Stdout, mcpregistry.NewClient())
}

func runMCP(ctx context.Context, args []string, output io.Writer, client mcpRegistryReader) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(output, mcpUsage)
		return err
	}
	if len(args) < 2 {
		return usageError(mcpUsage)
	}
	if args[0] == "terminal-recovery" {
		return runMCPTerminalRecovery(ctx, args[1:], output)
	}
	if args[0] == "bundle" && (args[1] == "inspect" || args[1] == "install") {
		return inspectMCPBundle(ctx, args[2:], output, args[1] == "install")
	}
	if args[0] == "config" && args[1] == "validate" {
		return validateMCPConfig(args[2:], output)
	}
	if args[0] != "registry" {
		return usageError(mcpUsage)
	}
	flags := flag.NewFlagSet("mcp registry", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	name := flags.String("name", "", "registry server name")
	version := flags.String("version", "latest", "registry version")
	search := flags.String("search", "", "name substring")
	cursor := flags.String("cursor", "", "opaque pagination cursor")
	limit := flags.Int("limit", 30, "page size")
	if err := flags.Parse(args[2:]); err != nil {
		return usageError(mcpUsage)
	}
	if flags.NArg() != 0 {
		return usageError(mcpUsage)
	}
	allowed := map[string]map[string]bool{
		"search":   {"search": true, "cursor": true, "limit": true},
		"versions": {"name": true},
		"show":     {"name": true, "version": true},
	}
	invalidOption := false
	flags.Visit(func(option *flag.Flag) {
		if !allowed[args[1]][option.Name] {
			invalidOption = true
		}
	})
	if invalidOption {
		return usageError(mcpUsage)
	}
	query := mcpregistry.Query{Search: *search, Cursor: *cursor, Limit: *limit}
	var result any
	var err error
	switch args[1] {
	case "search":
		if *name != "" || *version != "latest" {
			return fmt.Errorf("search does not accept a name or version")
		}
		result, err = client.Search(ctx, query)
	case "versions":
		if *name == "" || *search != "" || *version != "latest" {
			return fmt.Errorf("versions requires --name and does not accept --search or --version")
		}
		result, err = client.Versions(ctx, *name)
	case "show":
		if *name == "" || *search != "" || *cursor != "" || *limit != 30 {
			return fmt.Errorf("show requires --name and accepts only --version")
		}
		result, err = client.Version(ctx, *name, *version)
	default:
		return usageError(mcpUsage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}

func validateMCPConfig(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("mcp config validate", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	workdir := flags.String("workdir", ".", "project directory")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return usageError(mcpUsage)
	}
	root, err := domain.FindProjectRootWithDockpipeConfig(*workdir)
	if err != nil {
		return err
	}
	config, err := domain.LoadDockpipeProjectConfig(root)
	if err != nil {
		return err
	}
	result, err := projectMCPValidation(config)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}

func projectMCPValidation(config *domain.DockpipeProjectConfig) (mcpmodel.ProjectValidation, error) {
	if config == nil || config.MCP == nil {
		return mcpmodel.ProjectValidation{}, fmt.Errorf("project has no mcp configuration")
	}
	return mcpmodel.ProjectValidation{
		Schema: "dockpipe.mcp.validation/v1", Valid: true, ConfiguredServers: len(config.MCP.Servers),
	}, nil
}

func inspectMCPBundle(ctx context.Context, args []string, output io.Writer, install bool) error {
	flags := flag.NewFlagSet("mcp bundle inspect", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	filename := flags.String("path", "", "local MCPB archive")
	workdir := flags.String("workdir", ".", "existing project root")
	configPath := flags.String("user-config", "", "operator directory bindings JSON file")
	workspaceRoot := flags.String("workspace-root", "", "authorized directory boundary")
	digest := flags.String("sha256", "", "expected archive digest")
	platform := flags.String("platform", "", "selected native platform")
	arch := flags.String("arch", "", "selected native architecture")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *filename == "" || *digest == "" || *platform == "" || *arch == "" {
		return usageError(mcpUsage)
	}
	bindings := mcpbundle.Bindings{WorkspaceRoot: *workspaceRoot}
	if *configPath != "" {
		values, err := mcpbundle.ReadBindings(ctx, *configPath)
		if err != nil {
			return err
		}
		bindings.Values = values
	}
	if install {
		project, err := domain.FindProjectRootWithDockpipeConfig(*workdir)
		if err != nil {
			return err
		}
		cache, err := infrastructure.MCPBundleCacheDir(project)
		if err != nil {
			return err
		}
		result, err := mcpbundle.InstallConfigured(ctx, *filename, *digest, *platform, *arch, cache, bindings)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(result)
	}
	result, err := mcpbundle.InspectConfigured(ctx, *filename, *digest, *platform, *arch, bindings)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}
