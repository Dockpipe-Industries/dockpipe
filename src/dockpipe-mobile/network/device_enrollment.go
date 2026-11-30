package network

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const deviceEnrollmentSchema = "dockpipe.mobile.enrollment/v1"

// DeviceEnrollment holds a pending phone identity and its separate scoped
// client credential. Persist it in protected storage before requesting pairing
// so retries keep the same identities.
type DeviceEnrollment struct {
	Origin      string                  `json:"origin"`
	Node        string                  `json:"node"`
	BrokerKey   string                  `json:"broker_key"`
	Device      remoteidentity.Identity `json:"device"`
	DeviceToken string                  `json:"device_token"`
	Client      remoteidentity.Identity `json:"client"`
	ClientToken string                  `json:"client_token"`
}

func NewDeviceEnrollment(origin, node, brokerKey string) (*DeviceEnrollment, error) {
	if err := validateDeviceEndpoint(origin, node, brokerKey); err != nil {
		return nil, err
	}

	device, err := remoteidentity.New()
	if err != nil {
		return nil, err
	}
	deviceToken, err := remote.Secret()
	if err != nil {
		return nil, err
	}

	client, err := remoteidentity.New()
	if err != nil {
		return nil, err
	}
	clientToken, err := remote.Secret()
	if err != nil {
		return nil, err
	}

	return &DeviceEnrollment{
		Origin: origin, Node: node, BrokerKey: brokerKey,
		Device: device, DeviceToken: deviceToken, Client: client, ClientToken: clientToken,
	}, nil
}

func validateDeviceEndpoint(origin, node, brokerKey string) error {
	endpoint, err := url.Parse(origin)
	if err != nil || contract.Endpoint(origin) != nil || origin != "https://"+endpoint.Host {
		return errors.New("use the network’s HTTPS broker address")
	}
	if !contract.ValidID(node) || remoteidentity.Fingerprint(brokerKey) == "" {
		return errors.New("use a valid phone name and the broker key supplied by the network owner")
	}

	return nil
}

func (enrollment *DeviceEnrollment) validate() error {
	if err := validateDeviceEndpoint(enrollment.Origin, enrollment.Node, enrollment.BrokerKey); err != nil {
		return err
	}
	if enrollment.Device.Validate() != nil || enrollment.Client.Validate() != nil ||
		enrollment.Device.PublicKey == enrollment.Client.PublicKey ||
		!secret(enrollment.DeviceToken) || !secret(enrollment.ClientToken) ||
		enrollment.DeviceToken == enrollment.ClientToken {
		return errors.New("the saved device enrollment is invalid")
	}

	return nil
}

// Request submits or checks one pairing through the broker's existing
// owner-approved pairing flow. It never approves or grants the device access.
func (enrollment *DeviceEnrollment) Request(ctx context.Context) (contract.PairingStatus, error) {
	client, err := remote.NewClient(enrollment.Origin, "")
	if err != nil {
		return contract.PairingStatus{}, err
	}
	defer client.HTTP.CloseIdleConnections()

	return enrollment.request(ctx, client)
}

func (enrollment *DeviceEnrollment) request(ctx context.Context, client *remote.Client) (contract.PairingStatus, error) {
	if err := enrollment.validate(); err != nil {
		return contract.PairingStatus{}, err
	}

	request := contract.PairingRequest{Node: enrollment.Node, Token: enrollment.DeviceToken,
		Client: &contract.PairingClient{Key: enrollment.Client.PublicKey, TokenHash: remote.Hash(enrollment.ClientToken)},
	}
	if err := remote.SignPairingRequest(&request, enrollment.Device); err != nil {
		return contract.PairingStatus{}, err
	}
	if err := remote.SignPairingClient(&request, enrollment.Client); err != nil {
		return contract.PairingStatus{}, err
	}
	var status contract.PairingStatus
	if err := client.Call(ctx, "/v1/pairing-request", request, &status); err != nil {
		return contract.PairingStatus{}, err
	}
	if err := remote.VerifyPairingStatus(status, enrollment.Device.PublicKey, enrollment.DeviceToken,
		request.Nonce, enrollment.BrokerKey); err != nil {
		return contract.PairingStatus{}, err
	}
	if status.Node != enrollment.Node {
		return contract.PairingStatus{}, errors.New("the pairing response changed the phone identity")
	}

	return status, nil
}

// Activate requests a scoped session with the client identity. The broker
// checks that the phone was paired and that its owner installed a grant. The
// caller must clear the returned enrollment bytes after storing them.
func (enrollment *DeviceEnrollment) Activate(ctx context.Context) (*Session, []Environment, []byte, error) {
	session, environments, saved, recovery, err := enrollment.ActivateWithRecovery(ctx)
	clear(recovery)
	return session, environments, saved, err
}

// ActivateWithRecovery returns a revocation capsule when activation issued an
// exact session whose rollback could not be confirmed. The caller clears both
// returned buffers after use.
func (enrollment *DeviceEnrollment) ActivateWithRecovery(ctx context.Context) (*Session, []Environment, []byte, []byte, error) {
	return enrollment.activate(ctx, remote.NewWorkerClient)
}

func (enrollment *DeviceEnrollment) activate(ctx context.Context,
	newClient func(contract.WorkerConfig) (*remote.Client, error),
) (*Session, []Environment, []byte, []byte, error) {
	if err := enrollment.validate(); err != nil {
		return nil, nil, nil, nil, err
	}

	credential := Invitation{
		Schema: deviceEnrollmentSchema, Endpoint: enrollment.Origin, BrokerKey: enrollment.BrokerKey,
		Token: enrollment.ClientToken, Identity: enrollment.Client,
	}
	data, err := json.Marshal(credential)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	session, environments, err := signInWithPolicy(ctx, enrollment.Origin, data, newClient, false)
	if err != nil {
		defer clear(data)
		recovery, err := pairingRecoveryFromError(data, err)
		return nil, nil, nil, recovery, err
	}

	return session, environments, data, nil, nil
}
