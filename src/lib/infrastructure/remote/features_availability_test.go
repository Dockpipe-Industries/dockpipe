package remote

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFeatureWorkerResultConflict(t *testing.T) {
	t.Run("lost read", func(t *testing.T) {
		testFeatureResultConflict(t, "read", false)
	})
	t.Run("redelivered read", func(t *testing.T) {
		testFeatureResultConflict(t, "read", true)
	})
	t.Run("lost mutation", func(t *testing.T) {
		testFeatureResultConflict(t, "create", false)
	})
}

func testFeatureResultConflict(t *testing.T, action string, redeliver bool) {
	t.Helper()
	broker, admin, worker, config, root, permissions, catalog := featureFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if action == "read" {
		if err := os.WriteFile(filepath.Join(permissions.Roots[0].Path, "fixture.txt"), []byte("available"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	instance := "test-worker"
	catalog.Target.Generation = Hash(instance + permissionFingerprint(permissions))
	if err := worker.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	first := fileFeatureRequest(t, catalog, action)
	if _, err := admin.SubmitFeature(ctx, first); err != nil {
		t.Fatal(err)
	}

	// A broker restart loses volatile reads while a result is in flight.
	transport := worker.HTTP.Transport
	lost := make(chan struct{})
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/features-result" {
			return transport.RoundTrip(request)
		}
		select {
		case <-lost:
			return transport.RoundTrip(request)
		default:
		}

		broker.mutex.Lock()
		operation := broker.features.state.Operations[first.ID]
		delete(broker.features.state.Operations, first.ID)
		if !redeliver {
			delete(broker.features.admissions, first.ID)
		}
		broker.mutex.Unlock()

		response, err := transport.RoundTrip(request)
		if redeliver {
			broker.mutex.Lock()
			broker.features.state.Operations[first.ID] = operation
			broker.mutex.Unlock()
		}
		close(lost)
		return response, err
	})

	done := make(chan struct{})
	var workerErr error
	go func() {
		defer close(done)
		workerErr = runFeatureWorkerWithInstance(ctx, root, config, worker, instance)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	select {
	case <-lost:
	case <-done:
		t.Fatalf("worker stopped before publishing result: %v", workerErr)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if action == "create" {
		<-done
		if !IsAuthenticatedRejection(workerErr) {
			t.Fatalf("worker did not stop on mutation conflict: %v", workerErr)
		}

		journal, err := readFeatureJournal(root)
		if err != nil {
			t.Fatal(err)
		}
		if record := journal.Records[first.ID]; record.Result == nil || record.Result.Status != "success" {
			t.Fatal("lost durable mutation result")
		}
		return
	}

	second := fileFeatureRequest(t, catalog, "read")
	if _, err := admin.SubmitFeature(ctx, second); err != nil {
		t.Fatal(err)
	}

	for {
		select {
		case <-done:
			t.Fatalf("lost read stopped worker: %v", workerErr)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
			operation, err := admin.FeatureStatus(ctx, second)
			if err != nil {
				t.Fatal(err)
			}

			if operation.Result != nil {
				if operation.Status != "success" {
					t.Fatalf("second read returned %s", operation.Status)
				}
				if redeliver {
					previous, err := admin.FeatureStatus(ctx, first)
					if err != nil || previous.Status != "failure" {
						t.Fatalf("rejected read did not fail on redelivery: %s, %v", previous.Status, err)
					}
				}
				return
			}
		}
	}
}
