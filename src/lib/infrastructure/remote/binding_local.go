package remote

import (
	"errors"
	"net"
	"net/url"
	"runtime"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
)

// A trusted, independently enrolled worker can opt into a dedicated local
// role. It must only contact the loopback broker and run in a different OS
// account. The broker derives the expected audience from its own IPC owner.
func localBindingAudience(brokerKey, workerKey, owner string) string {
	return Hash(strings.Join([]string{"dockpipe.local-binding/v1", runtime.GOOS, brokerKey, workerKey, owner}, "\x00"))
}

func localBindingWorker(config contract.WorkerConfig, owner securityOwner) (string, error) {
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || contract.Endpoint(config.Endpoint) != nil ||
		!net.ParseIP(endpoint.Hostname()).IsLoopback() || config.LocalBindingOwner == "" ||
		owner.id == "" || strings.EqualFold(owner.id, config.LocalBindingOwner) ||
		owner.id == "0" || owner.id == "S-1-5-18" || config.LocalBindingOwner == "0" ||
		config.LocalBindingOwner == "S-1-5-18" || config.Features || len(config.Profiles) != 0 ||
		config.GuestGrant != "" || config.Delivery == nil || len(config.BindingGrants) == 0 {
		return "", errors.New("local binding delivery requires a dedicated loopback worker under a separate non-system account")
	}

	return localBindingAudience(config.BrokerKey, config.MachineKey, config.LocalBindingOwner), nil
}

func (b *Broker) localBindingTarget(job contract.Submission) bool {
	if b.security == nil || b.features == nil || job.Root != "" || job.BindingGrant == "" || b.validateDeliveryTarget(job) != nil {
		return false
	}

	catalog := b.features.catalogs[job.Node]
	owner := b.security.owner.id
	return owner != "" && owner != "0" && owner != "S-1-5-18" && catalog.WorkflowOnly &&
		catalog.LocalBindingAudience == localBindingAudience(b.state.Identity.PublicKey, b.state.Nodes[job.Node].MachineKey, owner)
}
