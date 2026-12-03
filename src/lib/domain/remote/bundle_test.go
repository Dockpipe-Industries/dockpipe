package remote

import "testing"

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
