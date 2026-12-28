package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
)

func LoadNetworkPermissions(root string) (contract.NetworkPermissions, error) {
	var permissions contract.NetworkPermissions
	if err := readPrivateBounded(filepath.Join(root, "network.json"), &permissions, 4096); err != nil {
		return permissions, err
	}
	return permissions, permissions.Validate()
}

// SaveNetworkPermissions checks local prerequisites before replacing the grant.
// Only the running worker may collect native anchors and advertise readiness.
func SaveNetworkPermissions(ctx context.Context, root string, permission contract.NetworkPermissions) error {
	if err := permission.Validate(); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if permission.ShareTLSTrust {
		if err := checkNetworkTrustSource(root, osauth.New); err != nil {
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return WritePrivate(filepath.Join(root, "network.json"), permission)
}

func checkNetworkTrustSource(root string, newPlatform func() (osauth.Platform, error)) error {
	_, err := loadNetworkTrustAnchors(root)
	if err == nil {
		return nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return errors.New("TLS sharing requires a valid, readable private network-trust.json. Check the selected public CA roots")
	}

	platform, err := newPlatform()
	if err != nil {
		return errors.New("cannot check the worker's native TLS trust provider")
	}

	if _, supported := platform.(networkTLSAnchorSource); !supported {
		return errors.New("this worker has no native TLS trust provider. Supply a private network-trust.json with approved public CA roots before enabling TLS sharing")
	}

	return nil
}
