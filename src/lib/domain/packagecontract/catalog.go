package packagecontract

type CatalogWorkflow struct {
	WorkflowID        string                 `json:"workflow_id"`
	DisplayName       string                 `json:"display_name,omitempty"`
	Description       string                 `json:"description,omitempty"`
	Category          string                 `json:"category,omitempty"`
	IconPath          string                 `json:"icon_path,omitempty"`
	ConfigPath        string                 `json:"config_path,omitempty"`
	Vars              map[string]string      `json:"vars,omitempty"`
	Inputs            []CatalogWorkflowInput `json:"inputs,omitempty"`
	View              *CatalogWorkflowView   `json:"view,omitempty"`
	Types             []string               `json:"types,omitempty"`
	Source            string                 `json:"source,omitempty"`
	SourceKind        string                 `json:"source_kind,omitempty"`
	SourcePath        string                 `json:"source_path,omitempty"`
	SourceName        string                 `json:"source_name,omitempty"`
	Cloneable         bool                   `json:"cloneable,omitempty"`
	Supported         *bool                  `json:"supported,omitempty"`
	UnsupportedReason string                 `json:"unsupported_reason,omitempty"`
	Warnings          []string               `json:"warnings,omitempty"`
}

type CatalogWorkflowInput struct {
	FieldName    string                 `json:"field_name"`
	EnvName      string                 `json:"env_name"`
	Type         string                 `json:"type,omitempty"`
	ElementType  string                 `json:"element_type,omitempty"`
	Description  string                 `json:"description,omitempty"`
	DefaultValue string                 `json:"default_value,omitempty"`
	Attributes   map[string]string      `json:"attributes,omitempty"`
	Children     []CatalogWorkflowInput `json:"children,omitempty"`
}

type CatalogWorkflowView struct {
	Entry *CatalogWorkflowViewEntry `json:"entry,omitempty"`
	Pages []CatalogWorkflowViewPage `json:"pages,omitempty"`
}

type CatalogWorkflowViewEntry struct {
	Type        string                           `json:"type,omitempty"`
	Field       string                           `json:"field,omitempty"`
	Title       string                           `json:"title,omitempty"`
	Description string                           `json:"description,omitempty"`
	Options     []CatalogWorkflowViewEntryOption `json:"options,omitempty"`
}

type CatalogWorkflowViewEntryOption struct {
	Value string   `json:"value,omitempty"`
	Label string   `json:"label,omitempty"`
	Next  string   `json:"next,omitempty"`
	Pages []string `json:"pages,omitempty"`
}

type CatalogWorkflowViewPage struct {
	ID          string                       `json:"id,omitempty"`
	Title       string                       `json:"title,omitempty"`
	Description string                       `json:"description,omitempty"`
	Sections    []CatalogWorkflowViewSection `json:"sections,omitempty"`
}

type CatalogWorkflowViewSection struct {
	ID          string   `json:"id,omitempty"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Fields      []string `json:"fields,omitempty"`
}

// Catalog is the shared CLI, desktop and REST discovery document.
type Catalog struct {
	ResolverDetails []ResolverMetadata `json:"resolver_details"`
	Workflows       []CatalogWorkflow  `json:"workflows"`
	Resolvers       []string           `json:"resolvers"`
	Strategies      []string           `json:"strategies"`
	Runtimes        []string           `json:"runtimes"`
}

// ResolverMetadata is a public catalog projection. Profile values and credentials
// are never included. RemoteSetup describes the generic setup contract, not a vendor.
type ResolverMetadata struct {
	Name                string          `json:"name"`
	Title               string          `json:"title,omitempty"`
	Version             string          `json:"version,omitempty"`
	Description         string          `json:"description,omitempty"`
	Capability          string          `json:"capability,omitempty"`
	RemoteSetup         string          `json:"remote_setup,omitempty"`
	DependencyChanges   bool            `json:"dependency_changes,omitempty"`
	DependencyInventory bool            `json:"dependency_inventory,omitempty"`
	Surface             *PackageSurface `json:"surface,omitempty"`
	ProcessSnapshot     bool            `json:"process_snapshot,omitempty"`
}
