package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

type remoteAuthenticationKey struct{}

func reauthenticateRemote(ctx context.Context) error {
	allowed, _ := ctx.Value(remoteAuthenticationKey{}).(bool)
	if !allowed {
		return remoteio.ErrOperatorLocked
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Remote access is locked. Authenticate with the operating system to continue.")
	closeAgent, err := startTerminalSecurityAgent(ctx)
	if err != nil {
		return err
	}
	defer closeAgent()
	_, err = remoteio.CallSecurity(ctx, remoteio.SecurityRequest{Action: "unlock"})
	return err
}

func remoteSecurity(ctx context.Context, root, command string, changes map[string]bool, idle, absolute int, screenLock, sleep bool) error {
	scoped, err := usesScopedOperator(root)
	if err != nil {
		return err
	}
	if scoped {
		return runScopedSecurity(ctx, root, command)
	}
	action := "status"
	switch command {
	case "unlock":
		action = "unlock"
	case "lock":
		action = "lock"
	case "security-policy":
		action = "policy"
	}
	request := remoteio.SecurityRequest{Action: action}
	if action == "policy" {
		current, err := remoteio.CallSecurity(ctx, remoteio.SecurityRequest{Action: "status"})
		if err != nil {
			return err
		}
		if current.Status == nil {
			return errors.New("remote security authority returned no policy")
		}
		policy := current.Status.RemoteSecurityPolicy
		if changes["idle-seconds"] {
			policy.IdleSeconds = idle
		}
		if changes["absolute-seconds"] {
			policy.AbsoluteSeconds = absolute
		}
		if changes["lock-on-screen-lock"] {
			policy.LockOnScreenLock = screenLock
		}
		if changes["lock-on-sleep"] {
			policy.LockOnSleep = sleep
		}
		if err := policy.Validate(); err != nil {
			return err
		}
		request.Policy = &policy
	}
	if action == "unlock" || action == "policy" {
		closeAgent, err := startTerminalSecurityAgent(ctx)
		if err != nil {
			return err
		}
		defer closeAgent()
	}
	response, err := remoteio.CallSecurity(ctx, request)
	if err != nil {
		if command != "security-status" {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(remoteio.SecurityStatus{
			RemoteSecurityPolicy: contract.DefaultRemoteSecurityPolicy(), Locked: true,
			CanConfigureScoped: canConfigureScoped(root),
			Detail:             err.Error(),
		})
	}
	if response.Status == nil {
		return errors.New("remote security authority returned no status")
	}
	if action == "status" && !response.Status.AuthorityAvailable {
		response.Status.CanConfigureScoped = canConfigureScoped(root)
	}
	return json.NewEncoder(os.Stdout).Encode(response.Status)
}
