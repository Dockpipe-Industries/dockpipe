package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	packagemodel "dockpipe/src/lib/model/package"
)

func TestBundleRejectsUnsafePathsAndBounds(t *testing.T) {
	for _, name := range []string{"../escape", "/absolute", "a/../b", "a\\b", "a/.env", ".ssh/id_rsa", "cert.pem", "credentials.json", "dockpipe.config.json", "x\x00y", "a/ending.", "a/é"} {
		t.Run(name, func(t *testing.T) {
			bundle := Bundle{WorkflowFile: "config.yml", Files: []BundleFile{{Path: "config.yml"}, {Path: name}}}
			if bundle.Validate() == nil {
				t.Fatalf("accepted unsafe path %q", name)
			}
		})
	}
	for _, files := range [][]BundleFile{
		{{Path: "config.yml"}, {Path: "CONFIG.yml"}},
		{{Path: "config.yml"}, {Path: "a"}, {Path: "a/b"}},
		{{Path: "config.yml", Data: make([]byte, MaxBundleBytes+1)}},
		{{Path: "missing.yml"}},
	} {
		if (Bundle{WorkflowFile: "config.yml", Files: files}).Validate() == nil {
			t.Fatal("invalid bundle accepted")
		}
	}
}

func TestDeliveryIdentityIncludesSourcesAndArtifactSelection(t *testing.T) {
	bundle := Bundle{WorkflowFile: "config.yml", Files: []BundleFile{{Path: "config.yml", Data: []byte("first")}}}
	first, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	bundle.Files[0].Data = []byte("second")
	second, _ := bundle.Digest()
	bundle.Artifacts = []string{"result.json"}
	third, _ := bundle.Digest()
	if first == second || second == third {
		t.Fatal("delivery identity omitted source or artifact selection")
	}
	request := Submission{ID: "job", Node: "node", BundleHash: first}
	if request.Validate() != nil {
		t.Fatal("valid delivery rejected")
	}
	request.Profile = "local"
	if request.Validate() == nil {
		t.Fatal("ambiguous authority accepted")
	}
}

func TestBundleTestEntrypointIsBoundToSelectedWorkflow(t *testing.T) {
	bundle := Bundle{WorkflowFile: "smoke/config.yml", Files: []BundleFile{
		{Path: "smoke/config.yml"}, {Path: "smoke/tests/run.sh"}, {Path: "other/tests/run.sh"},
	}}
	workflowDigest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	bundle.TestScript = "smoke/tests/run.sh"
	testDigest, err := bundle.Digest()
	if err != nil || testDigest == workflowDigest {
		t.Fatalf("test entrypoint did not change the delivery identity: %v", err)
	}

	for _, invalid := range []string{"other/tests/run.sh", "smoke/tests/run.ps1", "smoke/config.yml", "../tests/run.sh"} {
		bundle.TestScript = invalid
		if err := bundle.Validate(); err == nil {
			t.Fatalf("accepted invalid test entrypoint %q", invalid)
		}
	}
}

func TestBundleCompiledPackageMetadataScope(t *testing.T) {
	const entry = "workflows/demo/config.yml"
	const metadata = "workflows/demo/.dockpipe/"
	bundle := Bundle{
		WorkflowFile: entry,
		Files: []BundleFile{
			{Path: entry},
			{Path: metadata + "runtime.effective.json", Data: []byte("compiled policy")},
			{Path: metadata + "image-artifact.json"},
			{Path: metadata + "steps/sample_step.runtime.effective.json"},
			{Path: metadata + "steps/sample_step.image-artifact.json"},
		},
	}
	if err := bundle.Validate(); err == nil {
		t.Fatal("ordinary bundle accepted private runtime metadata")
	}

	bundle.PackageRuntimeArtifacts = true
	original, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	bundle.Files[1].Data = []byte("replacement policy")
	changed, err := bundle.Digest()
	if err != nil || changed == original {
		t.Fatalf("compiled metadata did not change the signed digest: %v", err)
	}

	for _, file := range []BundleFile{
		{Path: metadata + "credentials.json"},
		{Path: metadata + "runtime.effective.json", Executable: true},
		{Path: metadata + "steps/.env"},
		{Path: metadata + "steps/Sample.runtime.effective.json"},
		{Path: metadata + "steps/nested/sample.runtime.effective.json"},
		{Path: "workflows/other/.dockpipe/runtime.effective.json"},
	} {
		invalid := Bundle{
			WorkflowFile: entry, PackageRuntimeArtifacts: true,
			Files: []BundleFile{{Path: entry}, file},
		}
		if err := invalid.Validate(); err == nil {
			t.Fatalf("compiled bundle accepted an out-of-scope member: %+v", file)
		}
	}
}

func TestBundleOrdinaryDeliveryDigestIsWireCompatible(t *testing.T) {
	bundle := Bundle{WorkflowFile: "config.yml", Files: []BundleFile{{Path: "config.yml", Data: []byte("first")}}}
	before := sha256.Sum256([]byte(`{"workflow_file":"config.yml","files":[{"path":"config.yml","data":"Zmlyc3Q="}]}`))
	digest, err := bundle.Digest()
	if err != nil || digest != hex.EncodeToString(before[:]) {
		t.Fatalf("ordinary bundle digest changed: %q, %v", digest, err)
	}
}

func TestPackageDependencyClosureRejectsMismatchedManifestName(t *testing.T) {
	main := &packagemodel.PackageManifest{Name: "workflow", RequiresResolvers: []string{"db"}}
	delivered := map[string]*packagemodel.PackageManifest{
		"db": {Name: "other", Kind: "resolver"},
	}
	if err := ValidatePackageDependencyClosure(main, delivered); err == nil {
		t.Fatal("accepted an archive whose manifest did not name the requested dependency")
	}

	delivered["db"].Name = "db"
	if err := ValidatePackageDependencyClosure(main, delivered); err != nil {
		t.Fatal(err)
	}
}
