package packagecontract

type PackageSurface struct {
	PackageRoot   string                 `json:"package_root,omitempty"`
	Schema        int                    `json:"schema"`
	ID            string                 `json:"id"`
	Title         string                 `json:"title"`
	Snapshot      string                 `json:"snapshot"`
	Actions       []PackageSurfaceAction `json:"actions"`
	NativeDisplay *PackageNativeDisplay  `json:"native_display,omitempty"`
}

// PackageNativeDisplay declares immutable installed libraries. Runtime resources
// supply public connection references only; they cannot select executable code.
type PackageNativeDisplay struct {
	Interface   int               `json:"interface"`
	Libraries   map[string]string `json:"libraries"`
	PackageRoot string            `json:"package_root,omitempty"`
}

type PackageSurfaceEnvironmentBinding struct {
	Asset   string `json:"asset,omitempty"`
	Inherit string `json:"inherit,omitempty"`
}

type PackageSurfaceAction struct {
	FileExtensions    []string                                               `json:"file_extensions,omitempty"`
	LaunchEnvironment map[string]map[string]PackageSurfaceEnvironmentBinding `json:"launch_environment,omitempty"`
	ID                string                                                 `json:"id"`
	Title             string                                                 `json:"title"`
	Scope             string                                                 `json:"scope"`
	Workflow          string                                                 `json:"workflow,omitempty"`
	WorkflowID        string                                                 `json:"workflow_id,omitempty"`
}
