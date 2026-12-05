package remote

import (
	"path"
	"strings"

	"dockpipe/src/lib/domain/workflow"
)

// IsPackageRuntimeArtifact recognizes generated metadata for the selected
// workflow and compiled packages in its delivered dependency store.
func (b Bundle) IsPackageRuntimeArtifact(name string) bool {
	if !b.selectsPackageWorkflow() || !SafeRelative(name) || len(name) > 512 {
		return false
	}

	packageRoot := path.Dir(b.WorkflowFile)
	if strings.HasPrefix(name, "store/") {
		parts := strings.SplitN(name, "/", 4)
		if len(parts) != 4 || (parts[1] != "workflows" && parts[1] != "resolvers") || b.PackageDependencyDigests[parts[2]] == "" {
			return false
		}
		packageRoot = strings.Join(parts[:3], "/")
	}
	prefix := path.Join(packageRoot, workflow.RuntimeManifestDirName) + "/"
	relative, found := strings.CutPrefix(name, prefix)
	if !found {
		return false
	}
	if relative == workflow.RuntimeManifestFileName || relative == workflow.ImageArtifactFileName {
		return true
	}
	if path.Dir(relative) != workflow.StepArtifactsDirName {
		return false
	}

	if step, found := strings.CutSuffix(path.Base(relative), "."+workflow.RuntimeManifestFileName); found {
		return relative == workflow.RuntimeManifestPathForStep(step)
	}
	if step, found := strings.CutSuffix(path.Base(relative), "."+workflow.ImageArtifactFileName); found {
		return relative == workflow.ImageArtifactPathForStep(step)
	}
	return false
}

func (b Bundle) selectsPackageWorkflow() bool {
	return SafeBundlePath(b.WorkflowFile) && path.Base(b.WorkflowFile) == "config.yml" &&
		strings.HasPrefix(b.WorkflowFile, "workflows/") && path.Dir(b.WorkflowFile) != "workflows"
}
