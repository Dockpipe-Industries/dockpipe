package remotecmd

import (
	"errors"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/domain/workflow"

	"gopkg.in/yaml.v3"
)

// previewForwarding checks the captured entrypoint and sender's project references.
// Never invoke a resolver or include provider metadata in the preview.
func previewForwarding(bundle *contract.Bundle,
	workdir string,
	cli *secretenv.Selection) (*secretenv.Selection, error) {
	var entry workflow.VaultFields
	for _, file := range bundle.Files {
		if file.Path == bundle.WorkflowFile {
			if err := yaml.Unmarshal(file.Data, &entry); err != nil {
				return nil, errors.New("cannot read workflow vault selection")
			}
			break
		}
	}

	selection, err := entry.ForwardSelection()
	if err != nil {
		return nil, errors.New("invalid workflow forwarding selection")
	}
	if cli != nil {
		if selection != nil {
			return nil, errors.New("choose forward_secrets or CLI forwarding flags, never both")
		}
		selection = cli
	}
	if selection == nil {
		return nil, nil
	}

	selected := &domain.Workflow{Vault: entry.Vault, ForwardSecrets: selection}
	if err := domain.ValidateWorkflowVaultField(selected); err != nil {
		return nil, err
	}

	config, err := domain.LoadDockpipeProjectConfig(workdir)
	if err != nil || config == nil {
		return nil, errors.New("forward_secrets requires valid project configuration in --workdir")
	}
	environment, exists := config.Secrets.Environments[selection.Environment]
	if !exists {
		return nil, errors.New("forward_secrets environment is not configured")
	}

	for _, name := range selection.Bindings {
		if _, exists := environment.Bindings[name]; !exists {
			return nil, errors.New("forward_secrets binding is not configured")
		}
	}
	return selection, nil
}
