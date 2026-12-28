package remote

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
)

func TestNetworkTrustSourceChecksCapabilityWithoutExport(t *testing.T) {
	root := privateTestDirectory(t)
	unsupported := func() (osauth.Platform, error) {
		return &securityFixturePlatform{}, nil
	}

	if err := checkNetworkTrustSource(root, unsupported); err == nil || !strings.Contains(err.Error(), "network-trust.json") {
		t.Fatalf("missing provider diagnostic: %v", err)
	}

	provider := &networkTrustPlatformFixture{securityFixturePlatform: &securityFixturePlatform{}}
	native := func() (osauth.Platform, error) {
		return provider, nil
	}

	if err := checkNetworkTrustSource(root, native); err != nil || provider.calls != 0 {
		t.Fatalf("capability check failed or exported anchors: %v", err)
	}
}

func TestNetworkPermissionsPreserveGrantOnTrustFailure(t *testing.T) {
	root := privateTestDirectory(t)
	ctx := context.Background()
	initial := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true, LoopbackDestination: "127.0.0.1:8080"}
	requested := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true, ShareTLSTrust: true}
	if err := SaveNetworkPermissions(ctx, root, initial); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(root, "network-trust.json")
	if err := WritePrivate(path, map[string]string{"schema": "invalid"}); err != nil {
		t.Fatal(err)
	}

	if err := SaveNetworkPermissions(ctx, root, requested); err == nil {
		t.Fatal("invalid explicit material accepted")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	revoked := contract.NetworkPermissions{Schema: contract.NetworkVersion}
	if err := SaveNetworkPermissions(cancelled, root, revoked); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}

	if saved, err := LoadNetworkPermissions(root); err != nil || saved != initial {
		t.Fatal("failed replacement changed the original grant")
	}

	if err := SaveNetworkPermissions(ctx, root, revoked); err != nil {
		t.Fatalf("invalid material blocked revocation: %v", err)
	}

	material := map[string]any{
		"schema":       contract.NetworkTrustMaterialVersion,
		"certificates": networkTrustCertificates(t, 1, 0),
	}
	if err := WritePrivate(path, material); err != nil {
		t.Fatal(err)
	}

	if err := SaveNetworkPermissions(ctx, root, requested); err != nil {
		t.Fatal(err)
	}

	if saved, err := LoadNetworkPermissions(root); err != nil || saved != requested {
		t.Fatal("explicit grant did not round trip")
	}
}
