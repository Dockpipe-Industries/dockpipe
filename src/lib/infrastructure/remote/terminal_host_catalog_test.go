package remote

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func TestHostRecoveryCatalogBacklog(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := hostTerminalTestReceipt(t)
	target := receipt.Reference.Target
	target.Generation = strings.Repeat("e", 64)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target, WorkflowDelivery: true}

	// Reproduce nine verified closures and one orphan from an older generation.
	const count = contract.MaxTerminalSessions + 2
	for i := 1; i <= count; i++ {
		receipt.Reference.ID = fmt.Sprintf("%064x", i)
		receipt.Uncertain = false
		receipt.CleanupVerified = i != count
		if err := saveHostTerminalReceipt(root, receipt); err != nil {
			t.Fatal(err)
		}
	}

	published, err := HostTerminalRecoveryCatalog(root, catalog)
	if err != nil {
		t.Fatal(err)
	}

	if len(published.HostTerminals) != contract.MaxTerminalSessions || !published.WorkflowDelivery {
		t.Fatal("recovery backlog changed workflow delivery or exceeded the publication budget")
	}

	if published.HostTerminals[0].Reference != receipt.Reference {
		t.Fatal("unverified cleanup must take priority over verified closures")
	}

	stored, err := hostTerminalReceipts(root)
	if err != nil || len(stored) != count {
		t.Fatalf("publication must preserve all receipts, got %d, error %v", len(stored), err)
	}
}

func TestHostRecoveryCatalogSharesBudgetAndDrainsAfterAcknowledgment(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := hostTerminalTestReceipt(t)
	receipt.Uncertain = false
	receipt.CleanupVerified = true
	target := receipt.Reference.Target
	target.Generation = strings.Repeat("e", 64)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target}

	container := contract.ContainerTerminalReference{
		Reference: containerTerminalTestReference(),
		Container: strings.Repeat("f", 64),
		Phase:     "running",
	}
	catalog.ContainerTerminals = []contract.ContainerTerminalReference{container}

	for i := 2 * contract.MaxTerminalSessions; i > 0; i-- {
		receipt.Reference.ID = fmt.Sprintf("%064x", i)
		if err := saveHostTerminalReceipt(root, receipt); err != nil {
			t.Fatal(err)
		}
	}

	remaining := 2 * contract.MaxTerminalSessions
	for remaining > 0 {
		published, err := HostTerminalRecoveryCatalog(root, catalog)
		if err != nil {
			t.Fatal(err)
		}

		if len(published.ContainerTerminals) != 1 || published.ContainerTerminals[0] != container {
			t.Fatal("container recovery entry was displaced")
		}

		if len(published.HostTerminals) != min(remaining, contract.MaxTerminalSessions-1) {
			t.Fatal("wrong number of verified receipts advertised")
		}

		for _, entry := range published.HostTerminals {
			expected := 2*contract.MaxTerminalSessions - remaining + 1
			if entry.Reference.ID != fmt.Sprintf("%064x", expected) {
				t.Fatalf("unexpected recovery order at entry %d", expected)
			}

			// Simulate the existing exact-reference acknowledgement path.
			if err := removeHostTerminalReceipt(root, entry.Reference); err != nil {
				t.Fatal(err)
			}
			remaining--
		}
	}
}

func TestHostRecoveryCatalogChecksIdentityBeyondFirstBatch(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := hostTerminalTestReceipt(t)
	receipt.Uncertain = false
	receipt.CleanupVerified = true
	target := receipt.Reference.Target
	target.Generation = strings.Repeat("e", 64)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target}

	for i := 1; i <= contract.MaxTerminalSessions+1; i++ {
		receipt.Reference.ID = fmt.Sprintf("%064x", i)
		if i > contract.MaxTerminalSessions {
			receipt.Reference.Target.Node = "other-worker"
		}

		if err := saveHostTerminalReceipt(root, receipt); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := HostTerminalRecoveryCatalog(root, catalog); err == nil {
		t.Fatal("foreign receipt was silently deferred")
	}
}

func TestHostRecoveryCatalogRejectsUnresolvedOverflow(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := hostTerminalTestReceipt(t)
	target := receipt.Reference.Target
	target.Generation = strings.Repeat("e", 64)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target}
	catalog.ContainerTerminals = []contract.ContainerTerminalReference{{
		Reference: containerTerminalTestReference(),
		Container: strings.Repeat("f", 64),
		Phase:     "running",
	}}

	// An inconsistent snapshot must never silently truncate an orphan.
	for i := 1; i <= contract.MaxTerminalSessions; i++ {
		receipt.Reference.ID = fmt.Sprintf("%064x", i)
		if err := saveHostTerminalReceipt(root, receipt); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := HostTerminalRecoveryCatalog(root, catalog); err == nil {
		t.Fatal("unresolved overflow should fail validation")
	}
}

func TestHostRecoveryCatalogRestoresWorkflowDiscovery(t *testing.T) {
	_, admin, worker, config, root, _, initial := featureFixture(t)
	config.Delivery = &contract.DeliveryPermission{TimeoutSeconds: 30}

	receipt := hostTerminalTestReceipt(t)
	receipt.Reference.Target = initial.Target
	receipt.Uncertain = false
	for i := 1; i <= contract.MaxTerminalSessions+2; i++ {
		receipt.Reference.ID = fmt.Sprintf("%064x", i)
		receipt.CleanupVerified = i != 1
		if err := saveHostTerminalReceipt(root, receipt); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- RunFeatureWorker(ctx, root, config, worker)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case err := <-done:
			t.Fatalf("feature worker stopped before publishing workflow delivery: %v", err)
		case <-ctx.Done():
			t.Fatal("broker did not receive the replacement worker catalog")
		case <-ticker.C:
			catalogs, err := admin.AccessChoiceCatalog(ctx)
			if err != nil {
				t.Fatal(err)
			}

			for _, published := range catalogs {
				if published.Target.Node != config.Node || published.Target == initial.Target {
					continue
				}

				if !published.WorkflowDelivery || len(published.HostTerminals) != contract.MaxTerminalSessions {
					t.Fatal("broker did not receive both workflow delivery and bounded recovery metadata")
				}
				return
			}
		}
	}
}

func TestContainerTerminalCatalogChecksIdentityBeforeCleanup(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := containerTerminalReceipt{
		Schema:     containerTerminalReceiptSchema,
		Reference:  containerTerminalTestReference(),
		Resource:   containerTerminalTestReceipt(),
		Reconciled: true,
	}
	if err := saveContainerTerminalReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}

	target := receipt.Reference.Target
	target.Generation = strings.Repeat("9", 64)
	target.Fingerprint = strings.Repeat("8", 64)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target}

	if _, err := ContainerTerminalRecoveryCatalog(root, catalog); err == nil {
		t.Fatal("accepted a foreign reconciled receipt")
	}

	if _, err := os.Stat(containerTerminalReceiptPath(root, receipt.Reference.ID)); err != nil {
		t.Fatalf("foreign receipt was not preserved: %v", err)
	}
}

func TestHostRecoveryCatalogCurrentGenerationAtCapacity(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := hostTerminalTestReceipt(t)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: receipt.Reference.Target}

	// A healthy current session stays private. A reconciled receipt remains
	// discoverable until acknowledged, but must yield to uncertain sessions.
	receipt.Uncertain = false
	if err := saveHostTerminalReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}

	receipt.Reference.ID = strings.Repeat("1", 64)
	receipt.Reconciled = true
	if err := saveHostTerminalReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}

	receipt.Reference.ID = strings.Repeat("2", 64)
	receipt.Reconciled = false
	receipt.Uncertain = true
	if err := saveHostTerminalReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}

	published, err := HostTerminalRecoveryCatalog(root, catalog)
	if err != nil {
		t.Fatal(err)
	}

	if len(published.HostTerminals) != 2 || published.HostTerminals[0].Reference != receipt.Reference {
		t.Fatal("current generation must publish uncertain then reconciled sessions only")
	}

	for i := 1; i < contract.MaxTerminalSessions; i++ {
		reference := containerTerminalTestReference()
		reference.ID = fmt.Sprintf("%064x", i)
		catalog.ContainerTerminals = append(catalog.ContainerTerminals, contract.ContainerTerminalReference{
			Reference: reference,
			Container: strings.Repeat("f", 64),
			Phase:     "running",
		})
	}

	published, err = HostTerminalRecoveryCatalog(root, catalog)
	if err != nil {
		t.Fatal(err)
	}

	if len(published.HostTerminals) != 1 || published.HostTerminals[0].Reference != receipt.Reference {
		t.Fatal("reconciled receipt displaced an uncertain session")
	}
}

func TestContainerTerminalCatalogCountsRetainedReceiptsAfterCleanup(t *testing.T) {
	root := privateTestDirectory(t)
	receipt := containerTerminalReceipt{
		Schema:     containerTerminalReceiptSchema,
		Reference:  containerTerminalTestReference(),
		Resource:   containerTerminalTestReceipt(),
		Reconciled: true,
	}
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: receipt.Reference.Target}

	// Reconciled sessions in the current generation occupy storage until
	// acknowledged, but do not consume live recovery slots.
	for i := 1; i <= 2*contract.MaxTerminalSessions; i++ {
		receipt.Reference.ID = fmt.Sprintf("%064x", i)
		if err := saveContainerTerminalReceipt(root, receipt); err != nil {
			t.Fatal(err)
		}
	}

	receipt.Reference.ID = strings.Repeat("f", 64)
	receipt.Reconciled = false
	receipt.Resource.Phase = "closed"
	receipt.Resource.Completed = true
	if err := saveContainerTerminalReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}

	if _, err := ContainerTerminalRecoveryCatalog(root, catalog); err == nil {
		t.Fatal("accepted excess receipt without client stop proof")
	}

	receipt.ClientStopped = true
	if err := saveContainerTerminalReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}

	foreign := catalog
	foreign.Target.Fingerprint = strings.Repeat("9", 64)
	if _, err := ContainerTerminalRecoveryCatalog(root, foreign); err == nil {
		t.Fatal("accepted foreign receipts at capacity")
	}

	path := containerTerminalReceiptPath(root, receipt.Reference.ID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("removed completed receipt before verifying ownership: %v", err)
	}

	if _, err := ContainerTerminalRecoveryCatalog(root, catalog); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("completed receipt was not pruned: %v", err)
	}

	retained, err := containerTerminalReceipts(root)
	if err != nil || len(retained) != 2*contract.MaxTerminalSessions {
		t.Fatalf("expected full retained store, got %d receipts, error %v", len(retained), err)
	}
}
