package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/workspacefiles"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPWorkspaceWorkflowTests(registry workflowapi.Capabilities, workspace string) error {
	return workflowapi.Register(registry, "dockpipe.workflow.workspace.tests",
		"List test entrypoints discovered in configured workflow roots inside the serving workspace.",
		func(ctx context.Context, input api.WorkspaceWorkflowTestsRequest) (api.WorkspaceWorkflowTests, error) {
			return listMCPWorkspaceWorkflowTests(ctx, workspace, input)
		})
}

func listMCPWorkspaceWorkflowTests(ctx context.Context, workspace string, input api.WorkspaceWorkflowTestsRequest) (api.WorkspaceWorkflowTests, error) {
	if input.Limit < 0 || input.Limit > 32 || !validWorkflowTestFilter(input.Only) || !validWorkflowTestFilter(input.After) {
		return api.WorkspaceWorkflowTests{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid workflow test filter or page size"}
	}
	limit := input.Limit
	if limit == 0 {
		limit = 16
	}
	targets, err := discoverMCPWorkspaceWorkflowTests(ctx, workspace, input.Only)
	if err != nil {
		if ctx.Err() != nil {
			return api.WorkspaceWorkflowTests{}, ctx.Err()
		}
		return api.WorkspaceWorkflowTests{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "could not discover tests within the workspace scan bounds"}
	}
	result := api.WorkspaceWorkflowTests{Tests: []api.WorkspaceWorkflowTest{}}
	for _, target := range targets {
		if target.Name <= input.After || !validWorkflowTestFilter(target.Name) {
			continue
		}
		config, configErr := filepath.Rel(workspace, target.ConfigPath)
		script, scriptErr := filepath.Rel(workspace, target.ScriptAbs)
		config, script = filepath.ToSlash(config), filepath.ToSlash(script)
		if configErr != nil || scriptErr != nil || !validMCPWorkspaceWorkflowPath(config) || !validMCPWorkspaceWorkflowPath(script) {
			continue
		}
		if len(result.Tests) == limit {
			result.After = result.Tests[len(result.Tests)-1].Name
			break
		}
		result.Tests = append(result.Tests, api.WorkspaceWorkflowTest{Name: target.Name, Workflow: config, Script: script})
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return api.WorkspaceWorkflowTests{}, err
	}
	if len(encoded) > maxWorkspaceWorkflowPreviewBytes {
		return api.WorkspaceWorkflowTests{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "workflow test page exceeds the response limit"}
	}
	return result, nil
}

func validWorkflowTestFilter(value string) bool {
	return value == "" || (len(value) <= 255 && !strings.ContainsAny(value, "/\\:") &&
		strings.TrimSpace(value) == value && validMCPWorkspaceWorkflowPath(value))
}

func discoverMCPWorkspaceWorkflowTests(ctx context.Context, workspace, only string) ([]workflowTestTarget, error) {
	file, err := runMCPWorkspaceFile(ctx, workspace, workspacefiles.Request{Action: "read", Path: domain.DockpipeProjectConfigFileName})
	paths := []string{"workflows"}
	if err == nil {
		config, err := domain.ParseDockpipeProjectConfig(domain.DockpipeProjectConfigFileName, file.Content)
		if err != nil {
			return nil, err
		}
		if config.Compile.Workflows != nil {
			paths = *config.Compile.Workflows
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	discovery := workflowTestDiscovery{only: only, seen: make(map[string]struct{}), visitLimit: 50_000}
	for _, configured := range paths {
		configured = strings.TrimSpace(configured)
		if configured == "" {
			continue
		}
		absolute := filepath.Clean(configured)
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(workspace, absolute)
		}
		relative, err := filepath.Rel(workspace, absolute)
		if err != nil || !filepath.IsLocal(relative) {
			continue
		}
		relative = filepath.ToSlash(relative)
		if workflowTestRootIncludesGit(relative) {
			continue
		}
		info, err := root.Stat(relative)
		if err != nil || !info.IsDir() {
			continue
		}
		if err := discovery.scan(ctx, root.FS(), relative, workspace); err != nil {
			return nil, err
		}
	}
	return discovery.sorted(), nil
}

func workflowTestRootIncludesGit(path string) bool {
	for component := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(component, ".git") {
			return true
		}
	}
	return false
}

func registerMCPWorkspaceWorkflowTestRun(registry workflowapi.Capabilities, workspace string, service *workflowapi.Service, paired bool) error {
	return workflowapi.Register(registry, "dockpipe.workflow.workspace.prepare_test",
		"Prepare the selected workflow-local test, its captured source, and reviewed supporting files for a local or paired worker.",
		func(ctx context.Context, input api.WorkspaceWorkflowTestRunRequest) (api.Validation, error) {
			target := input.Target
			if target == "" {
				target = "local"
				if paired {
					target = "paired"
				}
			}
			switch target {
			case "local":
			case "paired":
				if !paired {
					return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "no paired workflow worker is configured"}
				}
			default:
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "test target must be local or paired"}
			}
			if input.Name == "" || !validWorkflowTestFilter(input.Name) || !validReviewedWorkspaceWorkflowDigest(input.Digest) {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "an exact test name and validated workflow digest are required"}
			}
			targets, err := discoverMCPWorkspaceWorkflowTests(ctx, workspace, input.Name)
			if err != nil {
				return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "could not discover the requested workflow test"}
			}
			if len(targets) != 1 {
				return api.Validation{}, &api.APIError{Status: http.StatusNotFound, Message: "workflow test entrypoint not found"}
			}
			return prepareReviewedWorkspaceWorkflowTest(workspace, service, targets[0], input, target == "local")
		})
}

func prepareReviewedWorkspaceWorkflowTest(workspace string, service *workflowapi.Service, target workflowTestTarget, input api.WorkspaceWorkflowTestRunRequest, local bool) (api.Validation, error) {
	config, configErr := filepath.Rel(workspace, target.ConfigPath)
	script, scriptErr := filepath.Rel(workspace, target.ScriptAbs)
	config, script = filepath.ToSlash(config), filepath.ToSlash(script)
	if configErr != nil || scriptErr != nil || !contract.IsWorkflowTestScript(config, script) {
		return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "test entrypoint cannot be staged in a reviewed delivery"}
	}
	files := make([]contract.BundleFileSelection, 0, len(input.Files)+1)
	files = append(files, contract.BundleFileSelection{Path: script})
	files = append(files, input.Files...)
	bundle, sourceDigest, err := infrastructure.CaptureWorkspaceWorkflowBundle(workspace, config, infrastructure.WorkspaceDeliverySelection{
		Files: files, Artifacts: input.Artifacts,
	})
	if err != nil {
		return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
	}
	if sourceDigest != input.Digest {
		return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "saved workflow changed; validate it again before requesting approval"}
	}
	bundle.TestScript = script
	bundleDigest, err := bundle.Digest()
	if err != nil {
		return api.Validation{}, err
	}
	delivery := api.WorkspaceWorkflowDelivery{SourceDigest: sourceDigest, BundleDigest: bundleDigest, Bundle: bundle}
	if local {
		return service.PrepareEmbeddedWorkspaceTest(delivery), nil
	}
	return service.PrepareWorkspaceDelivery(delivery), nil
}
