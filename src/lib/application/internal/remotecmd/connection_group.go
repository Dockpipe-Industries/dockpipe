package remotecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
)

func connectionGroups(ctx context.Context, root, command, input string) error {
	ctx, cancel := context.WithTimeout(ctx, featureCommandTimeout)
	defer cancel()

	if command == "group-list" {
		groups, err := listConnectionGroups(ctx, root)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(groups)
	}

	data, err := readFeatureInput(ctx, input)
	if err != nil {
		return err
	}
	var group contract.ConnectionGroup
	if err := decodeFeatureInput(data, &group); err != nil {
		return err
	}
	saved, err := saveConnectionGroup(ctx, root, group)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(saved)
}

func saveConnectionGroup(ctx context.Context, root string, group contract.ConnectionGroup) (contract.ConnectionGroupView, error) {
	var saved contract.ConnectionGroupView
	if err := group.Validate(); err != nil {
		return saved, err
	}
	client, err := operatorClient(root)
	if err != nil {
		return saved, err
	}
	defer client.HTTP.CloseIdleConnections()

	err = client.Call(ctx, "/v1/group-save", group, &saved)
	return saved, err
}

func listConnectionGroups(ctx context.Context, root string) ([]contract.ConnectionGroupView, error) {
	client, err := operatorClient(root)
	if err != nil {
		return nil, err
	}
	defer client.HTTP.CloseIdleConnections()

	var groups []contract.ConnectionGroupView
	err = client.Call(ctx, "/v1/group-list", struct{}{}, &groups)
	return groups, err
}

// ApplyConnectionGroup registers an Environment definition with the current broker.
func ApplyConnectionGroup(ctx context.Context, group contract.ConnectionGroup) (contract.ConnectionGroupView, error) {
	root, err := stateRoot("")
	if err != nil {
		return contract.ConnectionGroupView{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, remoteAuthenticationKey{}, true), featureCommandTimeout)
	defer cancel()

	return saveConnectionGroup(ctx, root, group)
}

// ConnectionGroupStatus checks whether a definition matches the current broker.
func ConnectionGroupStatus(ctx context.Context, group contract.ConnectionGroup) (contract.ConnectionGroupView, error) {
	root, err := stateRoot("")
	if err != nil {
		return contract.ConnectionGroupView{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, featureCommandTimeout)
	defer cancel()

	groups, err := listConnectionGroups(ctx, root)
	if err != nil {
		return contract.ConnectionGroupView{}, err
	}
	for _, saved := range groups {
		if saved.Name != group.Name {
			continue
		}
		if !slices.Equal(saved.Members, group.Members) {
			return contract.ConnectionGroupView{}, fmt.Errorf("blue/green target %q differs from this definition; apply the definition to update it", group.Name)
		}
		return saved, nil
	}
	return contract.ConnectionGroupView{}, fmt.Errorf("blue/green target %q is not registered; apply its environment definition", group.Name)
}

func previewGroup(ctx context.Context, root string, preview contract.GroupPreview) (contract.FeatureTarget, error) {
	var target contract.FeatureTarget
	client, err := operatorClient(root)
	if err != nil {
		return target, err
	}
	defer client.HTTP.CloseIdleConnections()

	err = client.Call(ctx, "/v1/group-preview", preview, &target)
	if err != nil {
		return target, err
	}
	return target, target.Validate()
}

func resolveConnectionGroup(ctx context.Context, root string, selection contract.GroupSelection) error {
	ctx, cancel := context.WithTimeout(ctx, featureCommandTimeout)
	defer cancel()

	target, err := previewGroup(ctx, root, contract.GroupPreview{GroupSelection: selection})
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(target)
}
