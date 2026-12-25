package remotecmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/domain/workflow"
	"dockpipe/src/lib/infrastructure"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	secretio "dockpipe/src/lib/infrastructure/secretenv"
)

type forwardingOptions struct {
	selection          *secretenv.Selection
	brokerScope        string
	approval           string
	lease              time.Duration
	leaseRequested     bool
	reuse              bool
	skipVault          bool
	previewFingerprint string
}

func (options forwardingOptions) hasAuthorization() bool {
	return options.brokerScope != "" || options.approval != "" || options.reuse || options.leaseRequested
}

func (options forwardingOptions) validateAuthorization() error {
	if options.brokerScope != "" && (!validForwardingDigest(options.brokerScope) || options.reuse || options.approval != "" || options.leaseRequested) {
		return errors.New("--broker-forward requires a reviewed sender_scope without --reuse-forward, --approve-forward or --lease")
	}

	if options.reuse && (options.approval != "" || options.leaseRequested) {
		return errors.New("--reuse-forward cannot be combined with --approve-forward or --lease")
	}
	if options.approval != "" && !validForwardingDigest(options.approval) {
		return errors.New("--approve-forward requires the reviewed sender_scope digest")
	}
	if options.leaseRequested && (options.approval == "" || options.lease < time.Second ||
		options.lease > time.Hour || options.lease%time.Second != 0) {
		return errors.New("--lease requires --approve-forward and a whole-second duration from 1s to 1h")
	}
	return nil
}

type forwardingPlan struct {
	requestedLeaseSeconds int
	selection             secretenv.Selection
	project               string
	resolver              string
	request               secretenv.Request
}

// planForwarding captures the selected references from one sender-side project configuration.
// The plan is local only. It must never be included in previews, requests or bundles.
func planForwarding(bundle *contract.Bundle,
	workdir string,
	cli *secretenv.Selection) (*forwardingPlan, error) {
	selection, err := forwardingSelection(bundle, cli)
	if err != nil || selection == nil {
		return nil, err
	}

	return projectBindingPlan(workdir, selection)
}

func forwardingSelection(bundle *contract.Bundle, cli *secretenv.Selection) (*secretenv.Selection, error) {
	entry := &workflow.Workflow{}
	if len(bundle.TerminalArgv) == 0 {
		// Bundle validation already rejects duplicate case-folded paths.
		// Preserve the original spelling for the worker's native filesystem.
		sources := make(map[string][]byte, len(bundle.Files))
		for _, file := range bundle.Files {
			sources[strings.ToLower(file.Path)] = file.Data
		}

		// Only inspect placement here. The worker expands every occurrence
		// at execution time, including repeated imports of the same source.
		inspected := make(map[string]bool)
		readImport := func(path string) ([]byte, error) {
			name := strings.ToLower(filepath.ToSlash(path))
			data, exists := sources[name]
			if !exists {
				return nil, errors.New("workflow import absent from delivery")
			}
			if inspected[name] {
				return []byte("{}"), nil
			}

			inspected[name] = true
			return data, nil
		}

		source := sources[strings.ToLower(bundle.WorkflowFile)]
		parsed, err := workflow.ParseWorkflowFromDisk(source, filepath.Dir(bundle.WorkflowFile), readImport)
		if err != nil {
			return nil, errors.New("cannot read captured workflow or imports; forward_secrets is only allowed on the entry workflow")
		}
		entry = parsed
	}

	selection := entry.ForwardSecrets
	if cli != nil {
		if selection != nil {
			return nil, errors.New("choose forward_secrets or CLI forwarding flags, never both")
		}
		selection = cli
	}
	if selection == nil {
		return nil, nil
	}

	if len(bundle.TerminalArgv) == 0 {
		selected := &domain.Workflow{Vault: entry.Vault, ForwardSecrets: selection}
		if err := domain.ValidateWorkflowVaultField(selected); err != nil {
			return nil, err
		}
	} else if err := selection.Validate(); err != nil {
		return nil, err
	}

	return selection, nil
}

func projectBindingPlan(workdir string, selection *secretenv.Selection) (*forwardingPlan, error) {
	project, err := filepath.Abs(workdir)
	if err != nil {
		return nil, errors.New("forwarding requires an absolute sender project path")
	}
	project, err = filepath.EvalSymlinks(project)
	if err != nil {
		return nil, errors.New("forwarding requires an available sender project")
	}

	config, err := domain.LoadDockpipeProjectConfig(project)
	if err != nil || config == nil {
		return nil, errors.New("forward_secrets requires valid project configuration in --workdir")
	}
	environment, exists := config.Secrets.Environments[selection.Environment]
	if !exists {
		return nil, errors.New("forward_secrets environment is not configured")
	}

	bindings := make(map[string]string, len(selection.Bindings))
	for _, name := range selection.Bindings {
		reference, exists := environment.Bindings[name]
		if !exists {
			return nil, errors.New("forward_secrets binding is not configured")
		}
		bindings[name] = reference
	}
	request := secretenv.Request{Schema: secretenv.Schema, Parameters: environment.Parameters, Bindings: bindings}
	if err := secretenv.ValidateBindings(bindings); err != nil {
		return nil, err
	}

	return &forwardingPlan{
		selection: *selection, project: project, resolver: environment.Resolver, request: request,
		requestedLeaseSeconds: environment.RequestedLeaseSeconds,
	}, nil
}

type forwardingSource struct {
	Path   string
	SHA256 string
}

// scope binds the full target and reviewed delivery to the resolved local provider source.
// Binding order and the unique job ID do not change an otherwise identical approval.
func (plan forwardingPlan) scope(submission contract.Submission) (string, error) {
	profilePath, err := infrastructure.ResolveResolverFilePath(plan.project, plan.resolver)
	if err != nil {
		return "", errors.New("cannot locate the selected secret resolver profile")
	}
	profile, err := inspectForwardingSource(profilePath)
	if err != nil {
		return "", err
	}
	fields, err := infrastructure.LoadResolverFile(profilePath)
	if err != nil {
		return "", errors.New("cannot read the selected secret resolver profile")
	}
	resolve, err := infrastructure.ResolveResolverHook(profilePath, fields["DOCKPIPE_SECRET_ENVIRONMENT_RESOLVE"])
	if err != nil {
		return "", errors.New("cannot locate the selected secret resolver hook")
	}
	hook, err := inspectForwardingSource(resolve)
	if err != nil {
		return "", err
	}

	var login *forwardingSource
	if declared := fields["DOCKPIPE_SECRET_ENVIRONMENT_AUTHENTICATE"]; declared != "" {
		authenticate, err := infrastructure.ResolveResolverHook(profilePath, declared)
		if err != nil {
			return "", errors.New("cannot locate the selected secret resolver authentication hook")
		}
		source, err := inspectForwardingSource(authenticate)
		if err != nil {
			return "", err
		}
		login = &source
	}

	submission.ID = ""
	input := struct {
		Project     string
		Environment string
		Resolver    string
		Request     secretenv.Request
		Profile     forwardingSource
		Resolve     forwardingSource
		Login       *forwardingSource
		Submission  contract.Submission
	}{
		Project: plan.project, Environment: plan.selection.Environment, Resolver: plan.resolver,
		Request: plan.request, Profile: profile, Resolve: hook, Login: login, Submission: submission,
	}
	data, err := json.Marshal(input)
	if err != nil {
		return "", errors.New("cannot encode the sender forwarding scope")
	}
	return remoteio.Hash("dockpipe-forwarding-sender-scope/v1\x00" + string(data)), nil
}

// inspectForwardingSource bounds each reviewed file by the remote source-file budget.
func inspectForwardingSource(path string) (forwardingSource, error) {
	notReadable := errors.New("secret resolver source must be a readable regular file within the source limit")
	path, err := filepath.Abs(path)
	if err != nil {
		return forwardingSource{}, notReadable
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return forwardingSource{}, notReadable
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > contract.MaxBundleBytes {
		return forwardingSource{}, notReadable
	}

	file, err := os.Open(path)
	if err != nil {
		return forwardingSource{}, notReadable
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return forwardingSource{}, notReadable
	}
	digest := sha256.New()
	written, err := io.Copy(digest, io.LimitReader(file, contract.MaxBundleBytes+1))
	if err != nil || written > contract.MaxBundleBytes {
		return forwardingSource{}, notReadable
	}
	return forwardingSource{Path: path, SHA256: hex.EncodeToString(digest.Sum(nil))}, nil
}

// resolve checks the reviewed provider source again around the existing resolver invocation.
func (plan forwardingPlan) resolve(ctx context.Context, submission contract.Submission, scope string) (map[string]string, error) {
	changed := errors.New("secret resolver source changed since review; preview forwarding again")
	if current, err := plan.scope(submission); err != nil || current != scope {
		return nil, changed
	}
	values, err := secretio.Resolve(ctx, plan.project, plan.resolver, plan.request)
	if err != nil {
		return nil, err
	}
	if current, err := plan.scope(submission); err != nil || current != scope {
		clear(values)
		return nil, changed
	}
	return values, nil
}

func (plan forwardingPlan) authorize(ctx context.Context,
	client *remoteio.Client,
	submission contract.Submission,
	scope string,
	options forwardingOptions) error {
	if options.brokerScope != "" {
		return remoteio.RequestDesktopForwarding(ctx, client, submission, plan.selection, scope)
	}

	if !options.reuse {
		closeAgent, err := startTerminalSecurityAgent(ctx)
		if err != nil {
			return err
		}
		defer closeAgent()
	}
	return remoteio.AuthorizeForwarding(ctx, client, submission, plan.selection, scope, options.lease, options.reuse,
		func(ctx context.Context) (map[string]string, error) {
			return plan.resolve(ctx, submission, scope)
		})
}

func forwardingOperatorClient(root string) (*remoteio.Client, error) {
	scoped, err := usesScopedOperator(root)
	if err != nil {
		return nil, err
	}
	if scoped {
		return nil, errors.New("secret forwarding requires the authenticated local broker operator")
	}
	return localOperatorClient(root)
}

func forwardingDisabled(explicit bool) bool {
	if explicit || os.Getenv("DOCKPIPE_REMOTE_WORKER") == "1" {
		return true
	}
	value, configured := os.LookupEnv("DOCKPIPE_VAULT_INJECT")
	if !configured {
		value = os.Getenv("DOCKPIPE_OP_INJECT")
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "false", "no", "off":
		return true
	default:
		return false
	}
}

func validForwardingDigest(value string) bool {
	return len(value) == sha256.Size*2 && strings.Trim(value, "0123456789abcdef") == ""
}

func validateWorkerBindingGrants(grants []string) error {
	if len(grants) > contract.MaxProfiles {
		return errors.New("too many worker binding grants")
	}
	seen := make(map[string]bool, len(grants))
	for _, grant := range grants {
		if !validForwardingDigest(grant) || seen[grant] {
			return errors.New("--allow-binding-grant requires unique SHA256 digests from a forwarding preview")
		}
		seen[grant] = true
	}
	return nil
}

// absoluteTerminalCommand recognizes absolute path spellings on supported worker
// platforms. The worker checks the executable using its native filepath rules.
func absoluteTerminalCommand(executable string) bool {
	if strings.HasPrefix(executable, "/") || strings.HasPrefix(executable, `\\`) {
		return true
	}
	if len(executable) < 3 || executable[1] != ':' || !strings.ContainsRune(`/\`, rune(executable[2])) {
		return false
	}
	drive := executable[0]
	return 'a' <= drive && drive <= 'z' || 'A' <= drive && drive <= 'Z'
}

func revokeForwarding(ctx context.Context, root string) error {
	scoped, err := usesScopedOperator(root)
	if err != nil {
		return err
	}
	if scoped {
		return errors.New("forwarding leases belong to the authenticated local broker operator")
	}
	_, err = remoteio.CallSecurity(ctx, remoteio.SecurityRequest{Action: "revoke-forward"})
	return err
}
