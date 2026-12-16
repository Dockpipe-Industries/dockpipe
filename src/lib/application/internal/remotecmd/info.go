package remotecmd

import (
	"errors"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

type connectionInfo struct {
	BrokerActive bool                             `json:"broker_active,omitempty"`
	Mode         string                           `json:"mode"`
	Endpoint     string                           `json:"endpoint"`
	Resolver     *infrastructure.ResolverMetadata `json:"resolver,omitempty"`
	Service      *serviceInfo                     `json:"service,omitempty"`
}

type workerInfo struct {
	Endpoint string       `json:"endpoint"`
	Node     string       `json:"node"`
	Service  *serviceInfo `json:"service,omitempty"`
}

type remoteInfo struct {
	StateDirectory string          `json:"state_directory"`
	Broker         *connectionInfo `json:"broker,omitempty"`
	Worker         *workerInfo     `json:"worker,omitempty"`
	ScopedEndpoint string          `json:"scoped_endpoint,omitempty"`
}

// describeRemote reads configuration and samples the local broker lock. It emits no
// tokens, profile values, edge arguments, or provider-owned private state.
func describeRemote(root string) (remoteInfo, error) {
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return remoteInfo{}, err
	}
	result := remoteInfo{StateDirectory: absoluteRoot}

	var scoped scopedOperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "scoped-operator.json"), &scoped); err == nil {
		if err := contract.Endpoint(scoped.Endpoint); err != nil {
			return result, err
		}
		result.ScopedEndpoint = scoped.Endpoint
	} else if !os.IsNotExist(err) {
		return result, err
	}

	connection, err := readConnection(root)
	if err != nil {
		return result, err
	}
	if connection != nil && connection.Mode == "hosted" {
		result.Broker = &connectionInfo{Mode: "hosted", Endpoint: connection.Endpoint, Resolver: &connection.Resolver}
	} else {
		var operator OperatorConfig
		if err := remoteio.ReadPrivate(filepath.Join(root, "operator.json"), &operator); err == nil {
			if operator.Schema != contract.Version {
				return result, errors.New("unsupported operator configuration")
			}
			if err := contract.Endpoint(operator.Endpoint); err != nil {
				return result, err
			}
			result.Broker = &connectionInfo{Mode: "local", Endpoint: operator.Endpoint, Service: describeService(root, "broker"), BrokerActive: remoteio.BrokerLockHeld(root)}
			if connection != nil && connection.Endpoint == operator.Endpoint {
				var edge contract.EdgeConfig
				if err := remoteio.ReadPrivate(filepath.Join(root, "edge.json"), &edge); err != nil && !os.IsNotExist(err) {
					return result, err
				} else if err == nil && connection.EdgeDigest == edgeDigest(edge) {
					result.Broker.Resolver = &connection.Resolver
				}
			}
		} else if !os.IsNotExist(err) {
			return result, err
		}
	}
	var worker contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &worker); err == nil {
		if worker.Schema != contract.Version {
			return result, errors.New("unsupported worker configuration")
		}
		if err := contract.Endpoint(worker.Endpoint); err != nil {
			return result, err
		}
		result.Worker = &workerInfo{Endpoint: worker.Endpoint, Node: worker.Node, Service: describeService(root, "worker")}
	} else if !os.IsNotExist(err) {
		return result, err
	}
	return result, nil
}
