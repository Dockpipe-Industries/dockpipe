package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"
)

const MaxBundleBytes = 8 << 20
const MaxBundleFiles = 1024
const MaxBundlePackageDependencies = 16

// Bundle carries selected workflow files or reviewed Dockpipe argv.
// It carries no archive entries, environment, executable override or staging metadata.
type Bundle struct {
	TerminalArgv             []string          `json:"terminal_argv,omitempty"`
	WorkflowFile             string            `json:"workflow_file"`
	TestScript               string            `json:"test_script,omitempty"`
	Files                    []BundleFile      `json:"files"`
	Artifacts                []string          `json:"artifacts,omitempty"`
	CLIArguments             []string          `json:"cli_arguments,omitempty"`
	PackageRuntimeArtifacts  bool              `json:"package_runtime_artifacts,omitempty"`
	PackageDependencyDigests map[string]string `json:"package_dependency_digests,omitempty"`
}

// BundleFileSelection names a source and its staging permission before bytes
// are captured. The bundle digest covers the resulting bytes and mode.
type BundleFileSelection struct {
	Path       string `json:"path" jsonschema:"Regular file path relative to the serving workspace"`
	Executable bool   `json:"executable,omitempty" jsonschema:"Stage the reviewed file with execute permission"`
}

type BundleFile struct {
	Path       string `json:"path"`
	Data       []byte `json:"data"`
	Executable bool   `json:"executable,omitempty"`
}

type PackageArchiveSelection struct {
	Archive string `json:"archive" jsonschema:"Absolute installed dependency archive path from the user package inventory"`
	SHA256  string `json:"sha256,omitempty" jsonschema:"Optional exact SHA-256 of the dependency archive for stale selection detection"`
}

type SubmitRequest struct {
	GroupSelection
	Submission
	Bundle *Bundle `json:"bundle,omitempty"`
}

// DeliveryPermission is worker-local authority to execute operator-supplied
// code as the worker user. It is deliberately separate from installed profiles.
type DeliveryPermission struct {
	TimeoutSeconds int    `json:"timeout_seconds"`
	CLIWorkdir     string `json:"cli_workdir,omitempty"`
}

func (b Bundle) Validate() error {
	if len(b.TerminalArgv) != 0 {
		if len(b.CLIArguments) != 0 || b.WorkflowFile != "" || b.TestScript != "" || len(b.Files) != 0 ||
			len(b.Artifacts) != 0 || b.PackageRuntimeArtifacts || len(b.PackageDependencyDigests) != 0 {
			return errors.New("a scoped terminal command cannot include other delivery content")
		}
		return ValidateReviewedCLIArguments(b.TerminalArgv)
	}
	if len(b.CLIArguments) != 0 {
		if b.WorkflowFile != "" || b.TestScript != "" || len(b.Files) != 0 || len(b.Artifacts) != 0 || b.PackageRuntimeArtifacts || len(b.PackageDependencyDigests) != 0 {
			return errors.New("CLI deliveries cannot include workflows, files or artifacts")
		}
		return ValidateReviewedCLIArguments(b.CLIArguments)
	}
	if !SafeBundlePath(b.WorkflowFile) || len(b.Files) == 0 || len(b.Files) > MaxBundleFiles || len(b.Artifacts) > 32 {
		return errors.New("invalid delivery manifest bounds")
	}
	if len(b.PackageDependencyDigests) != 0 {
		if len(b.PackageDependencyDigests) > MaxBundlePackageDependencies || !b.selectsPackageWorkflow() || b.TestScript != "" {
			return errors.New("invalid package dependency delivery bounds")
		}
		for name, digest := range b.PackageDependencyDigests {
			sum, err := hex.DecodeString(digest)
			if !SafeBundlePath(name) || strings.Contains(name, "/") || len(name) > 128 ||
				err != nil || len(sum) != sha256.Size || digest != strings.ToLower(digest) {
				return errors.New("invalid package dependency identity or digest")
			}
		}
	}
	seen := map[string]bool{}
	total := 0
	foundRuntimeArtifact := false
	for _, file := range b.Files {
		key := strings.ToLower(file.Path)
		runtimeArtifact := b.PackageRuntimeArtifacts && !file.Executable && b.IsPackageRuntimeArtifact(file.Path)
		if (!SafeBundlePath(file.Path) && !runtimeArtifact) || seen[key] {
			return errors.New("unsafe or duplicate delivery file")
		}
		foundRuntimeArtifact = foundRuntimeArtifact || runtimeArtifact
		seen[key] = true
		total += len(file.Data)
		if total > MaxBundleBytes {
			return errors.New("delivery exceeds 8 MiB")
		}
	}
	if b.PackageRuntimeArtifacts && (!foundRuntimeArtifact || b.TestScript != "") {
		return errors.New("compiled runtime artifacts require a package workflow delivery")
	}
	for _, file := range b.Files {
		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			if seen[strings.ToLower(parent)] {
				return errors.New("delivery file conflicts with a directory")
			}
		}
	}
	found := false
	for _, file := range b.Files {
		found = found || file.Path == b.WorkflowFile
	}
	if !found {
		return errors.New("delivery is missing its selected workflow")
	}
	if b.TestScript != "" {
		if !IsWorkflowTestScript(b.WorkflowFile, b.TestScript) {
			return errors.New("delivery requires a workflow-local test entrypoint")
		}
		testFound := false
		for _, file := range b.Files {
			testFound = testFound || file.Path == b.TestScript
		}
		if !testFound {
			return errors.New("delivery is missing its selected test script")
		}
	}
	for _, artifact := range b.Artifacts {
		if !SafeRelative(artifact) || len(artifact) > 512 {
			return errors.New("invalid delivery artifact path")
		}
	}
	return nil
}

func WorkflowTestScripts() [4]string {
	return [4]string{"tests/run.sh", "tests/run.ps1", "tests/run.cmd", "tests/run.bat"}
}

func IsWorkflowTestScript(workflow, script string) bool {
	if !SafeBundlePath(workflow) || !SafeBundlePath(script) || path.Base(workflow) != "config.yml" {
		return false
	}
	for _, name := range WorkflowTestScripts() {
		if script == path.Join(path.Dir(workflow), name) {
			return true
		}
	}
	return false
}

// Reject private/generated paths rather than silently sending a partial tree.
// This is a filename guard, not a secret scanner: authors must review source.
func SafeBundlePath(value string) bool {
	if !SafeRelative(value) || len(value) > 512 {
		return false
	}
	for _, component := range strings.Split(strings.ToLower(value), "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".pem") || strings.HasSuffix(component, ".key") || strings.HasSuffix(component, ".p12") || strings.HasSuffix(component, ".pfx") {
			return false
		}
		switch component {
		case "dockpipe.config.json", "credentials", "credentials.json", "id_rsa", "id_ed25519", "node_modules":
			return false
		}
		for _, character := range component {
			if character < 32 || character > 126 {
				return false
			}
		}
		if strings.HasSuffix(component, " ") || strings.HasSuffix(component, ".") {
			return false
		}
	}
	return true
}

func (b Bundle) Digest() (string, error) {
	if err := b.Validate(); err != nil {
		return "", err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}
