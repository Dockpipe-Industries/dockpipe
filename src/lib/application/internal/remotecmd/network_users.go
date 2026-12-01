package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

const networkUsersUsage = `dockpipe remote network-users list [--state DIRECTORY] [--auth auto|never]
dockpipe remote network-users keys
dockpipe remote network-users set --issuer ISSUER --subject SUBJECT --role admin|member [--credential FINGERPRINT]
dockpipe remote network-users bind --issuer ISSUER --subject SUBJECT --client-key KEY
dockpipe remote network-users remove --issuer ISSUER --subject SUBJECT`

func networkUsers(args []string, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(output, networkUsersUsage+"\n")
		return err
	}

	flags := flag.NewFlagSet("remote network-users "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	state := flags.String("state", "", "private state directory")
	authentication := flags.String("auth", "auto", "OS re-authentication: auto or never")
	issuer := flags.String("issuer", "", "identity provider issuer")
	subject := flags.String("subject", "", "user's stable subject with this provider")
	role := flags.String("role", "", "network role: admin or member")
	credential := flags.String("credential", "", "registered hardware-key credential fingerprint")
	clientKey := flags.String("client-key", "", "public key printed by remote client-init")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || (*authentication != "auto" && *authentication != "never") {
		return errors.New("unexpected arguments or invalid --auth mode")
	}

	identity := contract.NetworkUserIdentity{Issuer: *issuer, Subject: *subject}
	var path string
	var request any
	switch args[0] {
	case "list", "keys":
		if *issuer != "" || *subject != "" || *role != "" || *credential != "" || *clientKey != "" {
			return errors.New("network-users list takes no identity or role")
		}
		path, request = contract.NetworkUsersPath, struct{}{}
		if args[0] == "keys" {
			path = contract.NetworkUserKeysPath
		}
	case "set":
		if *clientKey != "" {
			return errors.New("network-users set takes no client key")
		}
		membership := contract.NetworkMembership{NetworkUserIdentity: identity,
			Role: contract.NetworkUserRole(*role), CredentialFingerprint: *credential}
		if err := membership.Validate(); err != nil {
			return err
		}
		path, request = contract.NetworkUserSetPath, membership
	case "bind":
		if *role != "" || *credential != "" {
			return errors.New("network-users bind takes no role or hardware credential")
		}
		binding := contract.NetworkUserBinding{NetworkUserIdentity: identity, ClientKey: *clientKey}
		if err := binding.Validate(); err != nil {
			return err
		}
		path, request = contract.NetworkUserBindPath, binding
	case "remove":
		if *role != "" || *credential != "" || *clientKey != "" {
			return errors.New("network-users remove takes no role")
		}
		if err := identity.Validate(); err != nil {
			return err
		}
		path, request = contract.NetworkUserRemovePath, identity
	default:
		return errors.New("network-users requires list, keys, set, bind, or remove")
	}

	root, err := stateRoot(*state)
	if err != nil {
		return err
	}
	client, err := operatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx = context.WithValue(ctx, remoteAuthenticationKey{}, *authentication == "auto")
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()

	var response json.RawMessage
	if path == contract.NetworkUsersPath || path == contract.NetworkUserKeysPath {
		if err := client.Call(ctx, path, request, &response); err != nil {
			return err
		}
	} else {
		payload, err := json.Marshal(request)
		if err != nil {
			return err
		}
		change := contract.NetworkUserChange{Path: path, Request: payload}
		var challenge contract.NetworkKeyChallenge
		begin := func() (hardwareCeremonyOptions, error) {
			if err := client.Call(ctx, contract.NetworkUserChangeBeginPath, change, &challenge); err != nil {
				return hardwareCeremonyOptions{}, err
			}
			details := fmt.Sprintf("Account: %s (%s)\nOperation: %s", identity.Subject, identity.Issuer, args[0])
			switch args[0] {
			case "set":
				details += fmt.Sprintf("\nRole: %s", *role)
				if *credential != "" {
					details += "\nHardware credential: " + *credential
				}
			case "bind":
				details += "\nClient public key: " + *clientKey
			case "remove":
				details += "\nThis ends every session for the account."
			}
			return hardwareCeremonyOptions{Title: "Approve network user change", Details: details, Kind: "get", Options: challenge.Options}, nil
		}
		finish := func(assertion []byte) (bool, error) {
			proof := contract.NetworkKeyAssertion{ChallengeID: challenge.ID, Response: json.RawMessage(assertion)}
			return false, client.Call(ctx, contract.NetworkUserChangeFinishPath, proof, &response)
		}
		if err := runHardwareCeremony(ctx, begin, finish); err != nil {
			return err
		}
	}

	return json.NewEncoder(output).Encode(response)
}
