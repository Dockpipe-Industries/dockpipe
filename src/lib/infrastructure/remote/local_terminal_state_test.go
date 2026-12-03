//go:build linux || darwin

package remote

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestLocalTerminalStateRetainsRecoveryIdentityAcrossListeners(t *testing.T) {
	options := LocalTerminal{Workspace: t.TempDir(), StateRoot: filepath.Join(t.TempDir(), "terminal-state")}
	first, release, err := openLocalTerminalState(options)
	if err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(release)
	defer release()
	if err := PrivateDirectory(first.workerRoot); err != nil {
		t.Fatal(err)
	}
	if _, unlock, err := openLocalTerminalState(options); err == nil {
		unlock()
		t.Fatal("a second listener could open the live terminal state")
	}

	ref := containerTerminalTestReference()
	ref.Target.Fingerprint = remoteidentity.Fingerprint(first.identity.PublicKey)
	receipt := containerTerminalReceipt{Schema: containerTerminalReceiptSchema, Reference: ref, Resource: containerTerminalTestReceipt()}
	if err := saveContainerTerminalReceipt(first.workerRoot, receipt); err != nil {
		t.Fatal(err)
	}
	release()

	second, release, err := openLocalTerminalState(options)
	if err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(release)
	defer release()
	if second.workerRoot != first.workerRoot || second.identity.PublicKey != first.identity.PublicKey {
		t.Fatal("worker root or identity changed across restart")
	}
	catalog := contract.FeatureCatalog{
		Schema: contract.FeatureVersion, Target: ref.Target, DockerRead: true, DockerExec: true, TerminalEpoch: Hash("new epoch"),
	}
	catalog.Target.Generation = Hash("restarted worker generation")
	recovered, err := ContainerTerminalRecoveryCatalog(second.workerRoot, catalog)
	release()
	if err != nil || len(recovered.ContainerTerminals) != 1 || recovered.ContainerTerminals[0].Reference != ref {
		t.Fatalf("restarted worker lost the original recovery reference: %+v, %v", recovered.ContainerTerminals, err)
	}

	unrelated := options
	unrelated.Workspace = t.TempDir()
	if _, unlock, err := openLocalTerminalState(unrelated); err == nil {
		unlock()
		t.Fatal("a different workspace could reuse the terminal worker identity")
	}
	if err := os.Remove(filepath.Join(options.StateRoot, "listener.json")); err != nil {
		t.Fatal(err)
	}
	if _, unlock, err := openLocalTerminalState(options); err == nil {
		unlock()
		t.Fatal("a new identity silently replaced an existing recovery store")
	}
}

func TestEmbeddedContainerTerminalRequiresDurableStateAndBlocksUncertainExec(t *testing.T) {
	resource := containerTerminalTestReceipt()
	options := LocalTerminal{Environment: []string{}, Containers: []string{resource.Container}}
	if err := options.validate(t.Context()); err == nil {
		t.Fatal("embedded Docker exec was accepted without a durable worker")
	}
	options.StateRoot = t.TempDir()
	if err := options.validate(t.Context()); err != nil {
		t.Fatal(err)
	}
	options.Containers = []string{resource.Container, resource.Container}
	if err := options.validate(t.Context()); err == nil {
		t.Fatal("duplicate container grants were accepted")
	}

	root := privateTestDirectory(t)
	ref := containerTerminalTestReference()
	if err := saveContainerTerminalReceipt(root,
		containerTerminalReceipt{Schema: containerTerminalReceiptSchema, Reference: ref, Resource: resource}); err != nil {
		t.Fatal(err)
	}
	service := terminalWorkerService{root: root, containerEnvironment: []string{}, records: map[string]*terminalWorkerRecord{}}
	target := ref.Target
	target.Generation = Hash("restarted terminal worker")
	current := contract.TerminalOpen{ID: Hash("new intent"), Target: target, Container: resource.Container}
	if err := service.containerCapacity(current); err == nil {
		t.Fatal("embedded worker admitted another shell into a container with an unresolved prior-generation receipt")
	}
	current.Container = Hash("unaffected container")
	if err := service.containerCapacity(current); err != nil {
		t.Fatalf("unresolved receipt affected a different container: %v", err)
	}
}
