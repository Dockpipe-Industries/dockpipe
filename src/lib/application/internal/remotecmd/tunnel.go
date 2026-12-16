package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	contract "dockpipe/src/lib/domain/remote"
)

func tunnelCommand(ctx context.Context, root, command, approval string, preview bool) error {
	if command == "tunnel-recover" {
		if preview && approval != "" {
			return errors.New("choose tunnel recovery dry-run or exact approval")
		}
		if !preview && !contract.ValidEdgeDigest(approval) {
			return errors.New("tunnel-recover requires --dry-run or --approve with the exact preview ID")
		}
	}

	client, err := localOperatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	if command == "tunnel-health" {
		var health contract.TunnelHealth
		if err := client.Call(ctx, contract.TunnelHealthPath, struct{}{}, &health); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(health)
	}

	if preview {
		var plan contract.TunnelRecoveryPlan
		if err := client.Call(ctx, contract.TunnelPlanPath, struct{}{}, &plan); err != nil {
			return err
		}
		if !contract.ValidEdgeDigest(plan.ID) || plan.Summary == "" {
			return errors.New("broker returned an incomplete tunnel recovery preview")
		}
		return json.NewEncoder(os.Stdout).Encode(plan)
	}

	request := contract.TunnelRecoveryApproval{ID: approval}
	return executeEdgeActivation(ctx, client, contract.TunnelRecoverPath, request, approval, false)
}
