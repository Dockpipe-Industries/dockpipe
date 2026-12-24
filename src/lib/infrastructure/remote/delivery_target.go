package remote

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func workflowOnlyTarget(config contract.WorkerConfig, instance string) contract.FeatureTarget {
	return contract.FeatureTarget{Node: config.Node, Fingerprint: remoteidentity.Fingerprint(config.MachineKey),
		Generation: Hash("workflow-delivery:" + instance)}
}

func advertiseWorkflowGrants(catalog *contract.FeatureCatalog, config contract.WorkerConfig) {
	catalog.WorkflowDelivery = config.Delivery != nil
	catalog.BindingGrants = config.BindingGrants
	if config.LocalBindingOwner != "" {
		catalog.LocalBindingAudience = localBindingAudience(config.BrokerKey, config.MachineKey, config.LocalBindingOwner)
	}
	if len(config.Profiles) > contract.MaxProfiles {
		return
	}
	for name, profile := range config.Profiles {
		catalog.WorkflowProfiles = append(catalog.WorkflowProfiles, name)
		if profile.App != nil {
			catalog.Apps = append(catalog.Apps, contract.RemoteApp{Profile: name, AppPresentation: *profile.App})
		}
	}
	sort.Strings(catalog.WorkflowProfiles)
	sort.Slice(catalog.Apps, func(i, j int) bool {
		return catalog.Apps[i].Profile < catalog.Apps[j].Profile
	})
}

func publishFeatureCatalog(ctx context.Context, client *Client, catalog contract.FeatureCatalog, output any) error {
	err := client.Call(ctx, "/v1/features-next", catalog, output)
	if len(catalog.BindingGrants) != 0 && brokerRejectedCatalog(err) {
		catalog.BindingGrants = nil
		catalog.LocalBindingAudience = ""
		err = client.Call(ctx, "/v1/features-next", catalog, output)
	}
	if len(catalog.Apps) != 0 && brokerRejectedCatalog(err) {
		catalog.Apps = nil
		err = client.Call(ctx, "/v1/features-next", catalog, output)
	}
	if (catalog.WorkflowDelivery || len(catalog.WorkflowProfiles) != 0) && brokerRejectedCatalog(err) {
		// Old strict decoders reject the optional workflow grants. Leave
		// existing features available until the broker supports policy.
		catalog.WorkflowDelivery = false
		catalog.WorkflowProfiles = nil
		return client.Call(ctx, "/v1/features-next", catalog, output)
	}
	return err
}

func brokerRejectedCatalog(err error) bool {
	var status *HTTPError
	return errors.As(err, &status) && status.authenticated && status.StatusCode == http.StatusConflict
}

func publishWorkflowOnly(ctx context.Context, client *Client, target contract.FeatureTarget, config contract.WorkerConfig) {
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target, WorkflowOnly: true}
	advertiseWorkflowGrants(&catalog, config)
	for ctx.Err() == nil {
		request, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := publishFeatureCatalog(request, client, catalog, nil)
		cancel()

		interval := 2 * time.Second
		var status *HTTPError
		if errors.As(err, &status) {
			// A broker that predates workflow-only discovery can still deliver
			// ordinary jobs, so leave the independent worker loop running.
			interval = contract.FeatureCatalogFreshness
		}
		if !pause(ctx, interval) {
			return
		}
	}
}

// validateDeliveryTarget runs under the broker lock at submission and assignment.
// The worker still owns installed apps and delivery grants.
func (broker *Broker) validateDeliveryTarget(submission contract.Submission) error {
	if submission.Target == (contract.FeatureTarget{}) {
		return nil
	}
	if broker.features == nil {
		return errors.New("captured workflow machine is unavailable")
	}
	catalog, exists := broker.features.catalogs[submission.Node]
	enrollment := broker.state.Nodes[submission.Node]
	if !exists || !broker.featureCatalogCurrent(catalog) || catalog.Target != submission.Target ||
		remoteidentity.Fingerprint(enrollment.MachineKey) != submission.Target.Fingerprint {
		return errors.New("captured workflow machine or worker generation changed")
	}
	if submission.BindingGrant != "" && (!catalog.WorkflowDelivery || enrollment.GuestGrant != "" ||
		!slices.Contains(catalog.BindingGrants, submission.BindingGrant)) {
		return errors.New("worker does not grant this binding delivery")
	}
	if submission.Profile != "" && !slices.Contains(catalog.WorkflowProfiles, submission.Profile) {
		return errors.New("captured workflow profile is unavailable on this worker")
	}
	if submission.Root != "" {
		for _, root := range catalog.Roots {
			if root.ID == submission.Root && (submission.BindingGrant == "" || root.Terminal && !root.RestrictedTerminal) {
				return nil
			}
		}
		return errors.New("captured workflow root grant is unavailable")
	}
	return nil
}

// validateWorkerDeliveryTarget rechecks current local grants immediately before
// materialization or execution.
func validateWorkerDeliveryTarget(root string, config contract.WorkerConfig, instance string, submission contract.Submission, requestedBy string) error {
	if submission.Profile != "" {
		profile, approved := config.Profiles[submission.Profile]
		if !approved && submission.Target != (contract.FeatureTarget{}) {
			return errors.New("captured workflow profile is not configured on this worker")
		}
		// A classic owner submission selects a worker-configured profile by
		// name. The broker stamps RequestedBy on delegated jobs, whose CLI
		// profiles must always bind the reviewed argv and worker generation.
		classicOwner := requestedBy == "" && submission.Target == (contract.FeatureTarget{}) && submission.ProfileArgvSHA256 == ""
		if !classicOwner && (len(profile.CLIArguments) != 0 || submission.ProfileArgvSHA256 != "") {
			digest := contract.InstalledCLIArgumentsDigest(profile.CLIArguments)
			if len(profile.CLIArguments) == 0 || digest == "" || submission.ProfileArgvSHA256 != digest || submission.Target == (contract.FeatureTarget{}) {
				return errors.New("installed CLI argv does not match the reviewed arguments")
			}
		}
	}
	if submission.Target == (contract.FeatureTarget{}) {
		return nil
	}
	if instance == "" {
		return errors.New("captured workflow target requires a live paired worker")
	}
	if !config.Features {
		if (submission.BundleHash != "" && config.Delivery == nil) || submission.Root != "" ||
			workflowOnlyTarget(config, instance) != submission.Target {
			return errors.New("captured workflow machine or worker generation changed")
		}
		return nil
	}
	permissions, err := loadFeaturePermissions(root)
	if err != nil {
		return err
	}
	target := contract.FeatureTarget{Node: config.Node, Fingerprint: remoteidentity.Fingerprint(config.MachineKey),
		Generation: Hash(instance + permissionFingerprint(permissions))}
	if target != submission.Target {
		return errors.New("captured workflow machine or worker generation changed")
	}
	if submission.Root != "" {
		for _, grant := range permissions.Roots {
			if grant.ID == submission.Root {
				return nil
			}
		}
		return errors.New("captured workflow root grant is unavailable")
	}
	return nil
}
