package remotecmd

import (
	"context"
	"errors"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

// A restricted sender needs only the captured workflow and explicit names.
// Project configuration and provider hooks belong to the desktop in this mode.
func (options forwardingOptions) deliveryPlan(bundle *contract.Bundle, workdir string) (*forwardingPlan, error) {
	if options.brokerScope == "" {
		return planForwarding(bundle, workdir, options.selection)
	}
	if len(bundle.TerminalArgv) != 0 {
		return nil, errors.New("desktop forwarding requires a workflow")
	}

	selection, err := forwardingSelection(bundle, options.selection)
	if err != nil || selection == nil {
		return nil, err
	}

	return &forwardingPlan{selection: *selection}, nil
}

func desktopForwardingPolicy(project, scope string) (remoteio.DesktopForwarding, error) {
	root, err := filepath.EvalSymlinks(project)
	if err != nil || !filepath.IsAbs(root) || !validForwardingDigest(scope) || forwardingDisabled(false) {
		return remoteio.DesktopForwarding{}, errors.New("desktop forwarding is disabled or missing a trusted project and scope")
	}

	review := func(job contract.Submission, selection secretenv.Selection) (*forwardingPlan, error) {
		denied := errors.New("desktop forwarding scope unavailable")
		if forwardingDisabled(false) {
			return nil, denied
		}

		plan, err := projectBindingPlan(root, &selection)
		if err != nil {
			return nil, denied
		}
		if current, err := plan.scope(job); err != nil || current != scope {
			return nil, denied
		}

		return plan, nil
	}

	return remoteio.DesktopForwarding{
		Scope: scope,
		Review: func(job contract.Submission, selection secretenv.Selection) (remoteio.DesktopResolution, error) {
			if _, err := review(job, selection); err != nil {
				return nil, err
			}

			return func(ctx context.Context) (map[string]string, error) {
				plan, err := review(job, selection)
				if err != nil {
					return nil, err
				}

				values, err := plan.resolve(ctx, job, scope)
				if err != nil {
					return nil, err
				}
				if _, err := review(job, selection); err != nil {
					clear(values)
					return nil, err
				}

				return values, nil
			}, nil
		},
	}, nil
}
