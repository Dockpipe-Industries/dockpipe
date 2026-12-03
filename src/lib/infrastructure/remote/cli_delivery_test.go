package remote

import (
	"reflect"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestReviewedCLIDeliveryRequiresWorkerWorkdir(t *testing.T) {
	bundle := contract.Bundle{CLIArguments: []string{"get", "workdir"}}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	target := contract.FeatureTarget{Node: "worker", Fingerprint: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64)}
	submission := contract.Submission{ID: "cli-delivery", Node: target.Node, Target: target, BundleHash: digest}
	permission := contract.DeliveryPermission{TimeoutSeconds: 10}
	if _, err := deliveredCLIProfile(submission, bundle, permission); err == nil {
		t.Fatal("ordinary workflow delivery authorized submitted CLI arguments")
	}

	permission.CLIWorkdir = t.TempDir()
	profile, err := deliveredCLIProfile(submission, bundle, permission)
	if err != nil || profile.Workdir != permission.CLIWorkdir || !reflect.DeepEqual(profile.CLIArguments, bundle.CLIArguments) {
		t.Fatalf("approved CLI delivery changed workdir or argv: %+v, %v", profile, err)
	}
	profile.CLIArguments[0] = "different"
	if bundle.CLIArguments[0] != "get" {
		t.Fatal("profile shared mutable arguments with the signed bundle")
	}

	bundle.CLIArguments[1] = "version"
	if _, err := deliveredCLIProfile(submission, bundle, permission); err == nil {
		t.Fatal("worker accepted CLI delivery with a different digest")
	}
}
