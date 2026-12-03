package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func pairOnlineWithFeatures(ctx context.Context, root, endpoint, node string, allowDelivery, allowFeatures bool, timeout int) error {
	return pairOnlineAwaitingApproval(ctx, root, endpoint, node, allowDelivery, allowFeatures, timeout,
		func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
				return nil
			}
		})
}

func pairOnlineAwaitingApproval(ctx context.Context, root, endpoint, node string, allowDelivery, allowFeatures bool, timeout int, waitForApproval func(context.Context) error) error {
	if err := contract.Endpoint(endpoint); err != nil {
		return err
	}
	if !contract.ValidID(node) {
		return errors.New("online pairing requires a valid --node")
	}
	var permission *contract.DeliveryPermission
	if allowDelivery {
		permission = &contract.DeliveryPermission{TimeoutSeconds: timeout}
	}
	config := contract.WorkerConfig{Schema: contract.Version, Endpoint: endpoint, Node: node,
		Profiles: map[string]contract.Profile{}, Delivery: permission, Features: allowFeatures}
	receivesWork := allowDelivery || allowFeatures
	if receivesWork {
		if err := remoteio.ValidateWorkerAuthority(config); err != nil {
			return err
		}
	}
	if err := remoteio.PrivateDirectory(root); err != nil {
		return err
	}
	unlock, err := remoteio.LockWorker(root)
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(root, "worker.json")
	var saved contract.WorkerConfig
	if err := remoteio.ReadPrivate(path, &saved); err == nil {
		if saved.Schema != config.Schema || saved.Endpoint != endpoint || saved.Node != node ||
			saved.Features != allowFeatures || !reflect.DeepEqual(saved.Delivery, permission) || len(saved.Profiles) != 0 {
			return errors.New("saved worker identity or authority differs; inspect it before changing pairing")
		}
		config = saved
	} else if !os.IsNotExist(err) {
		return err
	} else {
		identity, identityErr := remoteidentity.New()
		if identityErr != nil {
			return identityErr
		}
		config.MachineKey, config.MachinePrivateKey = identity.PublicKey, identity.PrivateKey
		config.Token, err = remoteio.Secret()
		if err != nil {
			return err
		}
		// Persist before sending. Cancellation and lost responses retain the same
		// identity on retry, and never issue a second worker credential.
		if err := remoteio.WritePrivate(path, config); err != nil {
			return err
		}
	}
	client, err := remoteio.NewClient(endpoint, "")
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	lastCode := ""
	rotated := false
	for {
		var status contract.PairingStatus
		identity := remoteidentity.Identity{PublicKey: config.MachineKey, PrivateKey: config.MachinePrivateKey}
		if err := identity.Validate(); err != nil {
			return errors.New("saved pairing needs a machine identity; preserve it and use a separate state directory for fresh pairing")
		}
		request := contract.PairingRequest{Node: node, Token: config.Token}
		if err := remoteio.SignPairingRequest(&request, identity); err != nil {
			return err
		}
		if err := client.Call(ctx, "/v1/pairing-request", request, &status); err != nil {
			return fmt.Errorf("pairing request failed; open pairing on the broker and retry with the same options: %w", err)
		}
		if err := remoteio.VerifyPairingStatus(status, config.MachineKey, config.Token, request.Nonce, config.BrokerKey); err != nil {
			return err
		}
		if config.BrokerKey == "" {
			config.BrokerKey = status.BrokerKey
			if err := remoteio.WritePrivate(path, config); err != nil {
				return err
			}
		}
		if status.Node != node {
			return errors.New("pairing response changed node identity")
		}
		if status.Code != lastCode || status.Status != "pending" {
			if err := json.NewEncoder(os.Stdout).Encode(status); err != nil {
				return err
			}
			lastCode = status.Code
			if status.Status == "pending" {
				fmt.Fprintf(os.Stderr, "Worker machine: %s\nBroker machine: %s\nVerification code: %s\nOn your broker, compare this code and approve it in Machines or run: dockpipe remote approve --code %s\n", remoteidentity.Fingerprint(config.MachineKey), remoteidentity.Fingerprint(config.BrokerKey), status.Code, status.Code)
			}
		}
		switch status.Status {
		case "revoked":
			if rotated {
				return errors.New("replacement worker credential was revoked; pairing stopped")
			}
			// Only an explicit pairing operation rotates a revoked identity. The
			// worker service never re-enrolls itself or restores access automatically.
			config.Token, err = remoteio.Secret()
			if err != nil {
				return err
			}
			if err := remoteio.WritePrivate(path, config); err != nil {
				return err
			}
			rotated = true
			lastCode = ""
			fmt.Fprintln(os.Stderr, "Previous access was removed. Requesting fresh approval with a new credential.")
			continue
		case "approved":
			if receivesWork {
				fmt.Fprintln(os.Stderr, "Paired. Start the background worker with: dockpipe remote service --role worker. If you specified --state, use the same directory.")
			} else {
				fmt.Fprintln(os.Stderr, "Connected to the network. Set up scoped access in Settings → Security or run dockpipe remote client-init.")
			}

			return nil
		case "denied":
			return errors.New("pairing denied by broker")
		case "pending":
			if !time.Now().Before(status.ExpiresAt) {
				return errors.New("pairing expired")
			}
		default:
			return errors.New("invalid pairing status")
		}
		if lastCode != "" {
			if err := waitForApproval(ctx); err != nil {
				return err
			}
		}
	}
}

func pairingOperator(ctx context.Context, root, command, code string) error {
	if command == "approve" {
		return approveWithHardwareKey(ctx, root, code)
	}
	client, err := operatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	var result json.RawMessage
	if err := client.Call(ctx, "/v1/"+command, map[string]string{"code": code}, &result); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
