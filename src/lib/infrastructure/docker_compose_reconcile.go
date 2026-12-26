package infrastructure

import (
	"errors"

	"dockpipe/src/lib/model/managedenvironment"
)

func ComposeServiceID(services []managedenvironment.ComposeService, name string) (string, error) {
	var id string
	for _, service := range services {
		if service.Service != name {
			continue
		}
		if id != "" {
			return "", errors.New("cannot reconcile a scaled service")
		}
		id = service.ID
	}
	if id == "" {
		return "", errors.New("no existing Compose service matches the selection")
	}
	return id, nil
}
