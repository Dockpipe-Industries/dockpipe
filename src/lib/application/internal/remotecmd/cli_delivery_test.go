package remotecmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestCLIDeliveryDigestMatchesReviewedBundle(t *testing.T) {
	arguments := []string{"get", "workdir", "--workdir", "/fixture/path with spaces"}
	digest, err := (contract.Bundle{CLIArguments: arguments}).Digest()
	if err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	err = writeCLIDeliveryDigest(append([]string{"--"}, arguments...), &output)
	var grant struct {
		BundleDigest string `json:"bundle_digest"`
	}
	if err != nil || json.Unmarshal(output.Bytes(), &grant) != nil || grant.BundleDigest != digest {
		t.Fatalf("offline CLI digest did not match the prepared bundle: %s, %v", output.String(), err)
	}

	for _, invalid := range [][]string{nil, {"get"}, {"--", "__state"}, {"--", "workflow", "serve"}, {"--", "terminal", "recovery"}} {
		if err := writeCLIDeliveryDigest(invalid, &output); err == nil {
			t.Fatalf("digest accepted an invalid command: %q", invalid)
		}
	}
}

func TestPairingCLIWorkdirRequiresCleanAbsolutePath(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := validatePairingCLIWorkdir(workspace); err != nil {
		t.Fatalf("absolute directory was rejected: %v", err)
	}

	aliased := workspace + string(os.PathSeparator) + "."
	if err := validatePairingCLIWorkdir(aliased); err == nil {
		t.Fatal("noncanonical directory was accepted")
	}
}
