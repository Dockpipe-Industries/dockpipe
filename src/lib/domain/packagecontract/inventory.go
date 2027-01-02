package packagecontract

// InstalledPackage describes an available local package, not a promise that it
// wins every workflow's resolution precedence.
type InstalledPackage struct {
	CatalogType string   `json:"catalog_type,omitempty"`
	Categories  []string `json:"categories,omitempty"`
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`
	Version     string   `json:"version"`
	Kind        string   `json:"kind"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path"`
	Source      string   `json:"source"`
	Standalone  bool     `json:"standalone,omitempty"`
	Removable   bool     `json:"removable"`
	SizeBytes   int64    `json:"size_bytes,omitempty"`
}

type PackageInventory struct {
	Packages    []InstalledPackage `json:"packages"`
	Warnings    []string           `json:"warnings"`
	InstallRoot string             `json:"install_root"`
}
