package remote

import (
	"path"
	"strings"

	"dockpipe/src/lib/domain/workflow"
)

// IsPackageRuntimeArtifact recognizes the generated runtime and image metadata
// for the selected compiled package workflow.
func IsPackageRuntimeArtifact(workflowFile, name string) bool {
	if !SafeBundlePath(workflowFile) || path.Base(workflowFile) != "config.yml" ||
		!strings.HasPrefix(workflowFile, "workflows/") || path.Dir(workflowFile) == "workflows" ||
		!SafeRelative(name) || len(name) > 512 {
		return false
	}

	prefix := path.Join(path.Dir(workflowFile), workflow.RuntimeManifestDirName) + "/"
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
