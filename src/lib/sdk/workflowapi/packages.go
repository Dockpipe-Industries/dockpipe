package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/packagecontract"
)

type PackageInventoryRequest struct {
	Offset   int    `json:"offset,omitempty" jsonschema:"Next offset previously returned by the inventory"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum records per page from 1 to 32; defaults to 16"`
	Snapshot string `json:"snapshot,omitempty" jsonschema:"Inventory digest returned on the first page; required after offset zero"`
}

type PackageInventoryPage struct {
	packagecontract.PackageInventory
	Snapshot   string `json:"snapshot"`
	NextOffset int    `json:"next_offset"`
	Done       bool   `json:"done"`
}

func (client *Client) ListInstalledPackages(ctx context.Context, input PackageInventoryRequest) (PackageInventoryPage, error) {
	var result PackageInventoryPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.list", input, &result)
	return result, err
}

type PackageRemovalRequest struct {
	Path string `json:"path" jsonschema:"Absolute path of a removable user-store archive from the package inventory"`
}

type PackageCloneRequest struct {
	Archive       string `json:"archive" jsonschema:"Absolute installed user workflow archive path"`
	Entry         string `json:"entry" jsonschema:"Workflow config.yml member inside the installed archive"`
	ArchiveSHA256 string `json:"archive_sha256,omitempty" jsonschema:"Optional exact digest of the selected archive"`
	Name          string `json:"name" jsonschema:"New directory name inside the serving workspace's workflows directory"`
}

func (client *Client) PreparePackageClone(ctx context.Context, input PackageCloneRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.prepare_clone", input, &result)
	return result, err
}

func (client *Client) PreparePackageRemoval(ctx context.Context, input PackageRemovalRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.prepare_remove", input, &result)
	return result, err
}

type PackageInstallRequest struct {
	Source        string `json:"source" jsonschema:"An operator-configured package source identifier"`
	Kind          string `json:"kind" jsonschema:"Package kind: core, workflow, or resolver"`
	Name          string `json:"name" jsonschema:"Package name in the selected catalog"`
	Version       string `json:"version,omitempty" jsonschema:"Exact version from the selected catalog entry"`
	ArchiveSHA256 string `json:"archive_sha256,omitempty" jsonschema:"Expected SHA-256 for the selected archive codec"`
	Codec         string `json:"codec,omitempty" jsonschema:"Archive encoding; defaults to gzip"`
	CatalogSHA256 string `json:"catalog_sha256,omitempty" jsonschema:"Expected catalog digest from discovery"`
}

func (client *Client) PackageSources(ctx context.Context) ([]string, error) {
	var result []string
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.sources", struct{}{}, &result)
	return result, err
}

func (client *Client) PreparePackageInstall(ctx context.Context, input PackageInstallRequest) (Validation, error) {
	var result Validation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.prepare_install", input, &result)
	return result, err
}

type PackageCatalogRequest struct {
	Source        string `json:"source" jsonschema:"An operator-configured package source identifier"`
	IncludeHidden bool   `json:"include_hidden,omitempty" jsonschema:"Include packages hidden from ordinary discovery"`
	Offset        int    `json:"offset,omitempty" jsonschema:"Next offset returned by the preceding page"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum records per page from 1 to 32; defaults to 16"`
	Snapshot      string `json:"snapshot,omitempty" jsonschema:"Catalog view cursor from the preceding page"`
}

type PackageCatalogPage struct {
	packagecontract.RemoteCatalog
	CatalogSHA256 string `json:"catalog_sha256"`
	Snapshot      string `json:"snapshot"`
	NextOffset    int    `json:"next_offset"`
	Done          bool   `json:"done"`
}

func (client *Client) BrowsePackageCatalog(ctx context.Context, input PackageCatalogRequest) (PackageCatalogPage, error) {
	var result PackageCatalogPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.catalog", input, &result)
	return result, err
}
