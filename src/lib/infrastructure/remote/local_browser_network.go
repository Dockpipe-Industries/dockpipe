package remote

import (
	"context"
	"errors"
	"net"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
)

func writeLocalBrowserNetwork(root string, network LocalBrowserNetwork) error {
	if !contract.ValidBrowserRenderer(network.Renderer) || contract.ValidateNetworkAddress(network.Destination) != nil {
		return errors.New("local browser requires an exact renderer and destination")
	}
	permission := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true, BrowserRenderer: network.Renderer}
	host, _, _ := net.SplitHostPort(network.Destination)
	if net.ParseIP(host).IsLoopback() {
		permission.LoopbackDestination = network.Destination
	}
	if err := PrivateDirectory(root); err != nil {
		return err
	}
	return WritePrivate(filepath.Join(root, "network.json"), permission)
}

func localBrowserReady(ctx context.Context, client *Client, network *LocalBrowserNetwork) bool {
	if network == nil {
		return true
	}
	catalog, err := client.BrowserNetworkCatalog(ctx)
	if err != nil {
		return false
	}
	for _, entry := range catalog {
		if entry.Enabled && entry.BrowserRenderer == network.Renderer {
			return true
		}
	}
	return false
}
