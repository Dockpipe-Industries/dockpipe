package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/osauth"
	"dockpipe/src/lib/infrastructure/process"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

const usage = `dockpipe remote <command> [options]
	unlock                                         Authenticate with the OS to unlock remote features
	lock                                           Immediately lock new operator remote actions
	security-status                                Show the global remote policy and capabilities
	security-policy [--idle-seconds <60..43200>]     Update global remote auto-lock policy
	                [--absolute-seconds <60..43200>]
	                [--lock-on-screen-lock=true] [--lock-on-sleep=true]
  setup   --resolver <name> [--hostname <hostname>]  Package-owned remote setup
  edge-activate --request <json> --dry-run|--approve <id>  Supervised local edge activation
  tunnel-health                                  Inspect the supervised connector, signed endpoint and live workers
  tunnel-recover --dry-run|--approve <id>        Preview or approve one exact connector recovery
  edge-status --id <activation-id>                  Inspect activation and recovery health
  info [--services]                              Show configuration and optionally inspect local services
  init    [--listen 127.0.0.1:47831]               Initialize a private broker
  serve                                          Run broker and configured edge
          [--forward-project <absolute-directory> --forward-scope <sender-scope>]
          [--forward-local] [--forward-enroll | --forward-approver network | --forward-approver <scoped-client-fingerprint> [--forward-biometric <key-fingerprint>]] [--forward-pam] [--allow-network-approvals]
  forward-identity                               Show the scoped client fingerprint
  serve --approval-host <registered-node> (--forward-enroll | --forward-approver network | --forward-approver <device> --forward-biometric <key>)
          [--forward-pam | --trusted-phone-auth [--host-prompt both|on-demand]]
  review-local                                   Decide one pending alternative authentication request locally
  request-approval --permission <operation>      Request a local host check through the foreground broker
  approval-inbox                                 Check for a pending decision without opening it
  forward-review                                 Inspect a pending workflow decision from the enrolled device
  forward-approve | forward-deny --review-digest <digest>
  backup --output <new-file> [--state <directory>]  Export encrypted local broker state while stopped
  backup-restore --input <file> --destination <new-directory>
                                                 Restore local broker state to a new directory
  security-key-register --attestation-roots <pem>  Register a physical pairing key locally (broker stopped)
  pairing-open                                   Accept pairing requests for 15 minutes
  pairings                                       Show pending verification codes
  approve --code <code>                          Verify hardware key and approve the worker code
  deny    --code <code>                          Reject a pairing request
  pairing-close                                  Close pairing and deny pending requests
  client-init [--state <directory>]              Prepare a local scoped identity and print its registration details.
                                                 The broker owner grants access separately. An address-only move preserves
                                                 the identity for the same source and broker key. Re-pairing with a different
                                                 source or broker key generates a new registration.
  group-list                                     List blue/green targets and their online members
  group-save --request <json|->                   Save two exact paired identities under a group name
  group-resolve --group <name> [--group-member <node>]
                                                 Resolve a currently online paired identity for a new action
  nodes                                          List enrolled machines (not live presence)
  access-choices                                 List worker-advertised access choices for the network owner
  access-policy                                  Read the active access policy from the local broker
  pair    --endpoint <https-origin> --node <name> [--allow-delivery] [--allow-features]
          [--cli-delivery-workdir <directory>]    Request approval without transferring files
  cli-delivery-digest -- <dockpipe arguments>    Calculate the exact CLI bundle grant without sending it
  invite  --node <name> --out <private-file>       Disabled; use hardware-key pairing
  pair    --invite <file> --allow-delivery        Trust this broker to send workflows
          [--profiles <json-file>]                Or approve installed profiles
  worker [--allow-binding-grant <sha256> ...]     Run the outbound worker with optional process-local binding grants
          [--local-bindings-for <desktop-uid-or-sid>]  Dedicated loopback workflow worker
  job-log --id <job>                             Read the bounded live workflow log preview
  monitoring --system --docker                    Opt in locally on a paired worker
             --disable                           Stop sharing machine snapshots
  observe --node <name>                          Read the latest authorized machine snapshot
  desktop-config [--request <json|->]           Inspect or replace independent worker desktop grants
  desktop-catalog                               List native provider readiness and desktop identity
  desktop-prepare --request <json|->             Prepare exact native desktop reference locally
  desktop-open|desktop-status|desktop-pulse|desktop-signal|desktop-close --request <json|->
                                                Bounded native desktop control; never carries media/input
  desktop --stdio --request <intent-file>        Private viewer signaling bridge
  desktop-worker --stdio                        Private native provider signaling bridge
  desktop-readiness [--state <directory>]        Verify this worker's grants and live provider at its paired broker
  desktop-cleanup --stdio --request <private-file> Exact revoked desktop cleanup with native proof
  desktop-relay --stdio --request <private-file> Opaque binary relay for an existing desktop session
  desktop-administrator-approval|desktop-administrator-grant|desktop-administrator-service --request <json|->
  desktop-administrator-relay --stdio --request <private-file> Dedicated administrator input relay
  network-config [--request <private-file>]       Inspect or replace independent TCP network grants
  network-catalog                                List live paired TCP network targets
  network-users list|keys|set|bind|remove          Manage named network membership and client bindings
  network-trust --request <private-file>           Read exact authenticated public TLS anchors
  network-proxy --stdio --request <private-file>   Authenticated loopback HTTP/CONNECT proxy
  network-worker --stdio                         Paired worker TCP service
  browser-host --chromium <absolute-path>         Serve isolated browser sessions on this Linux worker
  features                                       List authorized live feature catalogs
  feature-prepare --request <json-file|->         Validate one intent locally and emit its metadata reference
  feature-call --request <json-file|->            Submit one fixed feature intent and await its result
  feature-status --request <json-file|->          Inspect the captured feature operation without replay
  feature-cancel --request <json-file|->          Request cancellation of the captured operation
  feature-reconcile --request <json-file|->       Revoke a mutation and verify its native cleanup evidence
          [--recovery verify|retire-container]    Retirement requires independent worker recovery permission
          [--expected-container <full-id>]        Required exact reviewed resource for container retirement
  features-config [--request <json-file|-> | --terminal-home]
                                                 Inspect or configure worker-local feature permissions
  enable-local-worker --node <name>              Enable a paired local worker without adding resource grants
  terminal --request <intent-file>              Private interactive terminal NDJSON transport
  terminal-status --request <reference-file>    Inspect the captured terminal session
  terminal-close --request <reference-file>     Request closure of the captured terminal session
  batch-preview --request <file>                  Review a finite workflow plan and its digest
  batch-approve --request <file> --approve <sha256> Authorize the exact plan with fresh OS authentication
  batch-revoke --id <batch-id>                    Stop pending batch work
  submit --batch <batch-id> --auth never         Submit a pinned workflow through a dedicated client
  submit  --node <name> --profile <name> --id <id> Submit once; same ID is idempotent
  submit  --node <name> --workflow-file <path> --id <id>  Deliver local sources
  submit  --node <name> --terminal-command <absolute-path> [--terminal-arg <arg> ...] --id <id>
          --expected-root <grant>                Run one scoped terminal command with selected bindings
          [--secret-environment <name> --forward-binding <key> ...]  Select named project bindings
          --dry-run --expected-fingerprint <sha256> [--expected-generation <sha256>]
                                                 Preview worker binding grant and, with generation, sender scope
          --expected-fingerprint <sha256> --expected-generation <sha256>
          --approve-forward <sender-scope> [--lease <duration>] | --reuse-forward | --broker-forward <sender-scope>
                                                 Authorize this forwarding scope or use an approved local lease
  revoke-forward                                 Revoke all forwarding leases in the local broker
  submit  --group <name> [--group-member <node>] --workflow-file <path> --id <id>
          [--include <path>] [--dependency <package-dir>] [--artifact <path>] [--workdir <directory>]
                                                 Resolve the worker at submission; add --dry-run to preview without sending
  submit  --group <name> [--group-member <node>] --workflow-file <path> --id <id>
          --node <preview-node> --expected-fingerprint <preview-sha256> --expected-generation <preview-sha256>
          --expected-digest <preview-sha256>      Submit the reviewed snapshot to the exact worker from the preview
                                                 Repeat the preview's file and workdir options
  jobs                                           List job states
  result  --id <id> [--out <new-private-directory>] Inspect/download a result
  job-interruption-inspect --id <id> --node <name>  Review one retained unknown result
  job-interruption-acknowledge --id <id> --node <name> --review-token <sha256>
                                                 Release one inspected assignment hold
  cancel  --id <id>                               Request cancellation
  revoke  --id <node>                             Revoke a worker
  guest-status --node <name>                      Explain guest authorization and enrollment deadline
  guest-grant --request <file>                     Enroll via a host (optional persistent_node for one worker)
  guest-grant-revoke --id <grant>                   End all worker authority granted for the run
  guest-prepare --request <file>                   Generate a guest identity and print its public claim
  guest-enroll --request <file>                    Enroll the prepared guest using the authorized host identity
  guest-release --id <grant>                       End the host's guest grant during teardown
  remove  --id <node>                             Remove a saved worker enrollment
  service --role broker|worker                    Install a user service; --replace updates and restarts it
  service --role broker|worker --enable           Enable a disabled user service and start it
  service --role broker|worker --uninstall        Stop and remove a user service, keeping saved settings and pairing
  service --role worker --update                  Update an existing standard worker registration
  broker-boot --state <directory>                Print a native boot definition for the current broker owner
  broker-service --state <directory>             Run the Windows boot broker under Service Control Manager
  worker-service --state <directory>             Run the Windows boot worker under Service Control Manager
Remote commands use --state <directory> unless specified otherwise. Workers support Linux, macOS, and Windows.
Locked operator actions re-authenticate before sending. Use --auth never for unattended
or background commands; denial never retries an HTTP request or changes worker execution.
Hardware-key commands use native FIDO2: --interaction terminal (default) or gui.
The GUI uses private stdin/stdout interaction; PINs must never be passed as arguments.
Profiles are local JSON: {"bench":{"workdir":"/absolute/checkout","workflow":"bench",
"timeout_seconds":3600,"artifacts":["results/bench.json"]}}.
Secrets stay in private state/pairing files. Do not paste pairing files into chat or logs.
`

func Run(args []string, checkDependencies func(string) error) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(usage)
		return nil
	}
	command := args[0]
	if command == "broker-hello" {
		if len(args) != 2 {
			return errors.New("the broker console helper requires a private rendezvous")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return remoteio.RunConsoleHelper(ctx, args[1])
	}
	if command == "cli-delivery-digest" {
		return writeCLIDeliveryDigest(args[1:], os.Stdout)
	}
	if command == "backup" || command == "backup-restore" {
		return runBrokerBackup(command, args[1:], os.Stdin, os.Stdout, os.Stderr)
	}
	if command == "network-users" {
		return networkUsers(args[1:], os.Stdout)
	}
	if command == "browser-host" {
		return runBrowserHost(args[1:])
	}
	if command == "client-init" {
		return scopedClientSetup(args[1:])
	}
	flags := flag.NewFlagSet("remote "+command, flag.ContinueOnError)
	activationRequest := flags.String("request", "", "exact edge activation or typed feature JSON request; - reads feature stdin")
	terminalHome := flags.Bool("terminal-home", false, "grant Terminal on this paired worker, starting in the current account's home folder")
	desktopStdio := flags.Bool("stdio", false, "private bridge stdin/stdout transport and lifetime")
	prepareTerminal := flags.Bool("prepare", false, "require canonical prepared-reference acknowledgment before host terminal opening")
	activationApproval := flags.String("approve", "", "exact activation approval")
	recoveryChoice := flags.String("recovery", "verify", "feature recovery strategy: verify or retire-container (explicitly removes the exact container, without volumes/images)")
	expectedContainer := flags.String("expected-container", "", "exact reviewed full container ID for explicit retirement")
	state := flags.String("state", "", "private state directory")
	authentication := flags.String("auth", "auto", "OS re-authentication for locked operator actions: auto or never")
	attestationRoots := flags.String("attestation-roots", "", "verified hardware-key manufacturer CA PEM bundle (first key only)")
	interaction := flags.String("interaction", "terminal", "native hardware-key interaction: terminal or gui")
	listen := flags.String("listen", "127.0.0.1:47831", "loopback origin address")
	resolver := flags.String("resolver", "", "remote access resolver profile")
	hostname := flags.String("hostname", "", "public edge hostname")
	group := flags.String("group", "", "blue/green target")
	groupMember := flags.String("group-member", "", "explicit online worker in the blue/green target")
	node := flags.String("node", "", "worker name")
	profile := flags.String("profile", "", "worker-approved workflow profile")
	id := flags.String("id", "", "stable job ID or node for revoke/remove")
	reviewToken := flags.String("review-token", "", "exact job interruption token from operator inspection")
	out := flags.String("out", "", "private output destination")
	endpoint := flags.String("endpoint", "", "broker HTTPS origin for online pairing")
	code := flags.String("code", "", "verification code displayed on the worker")
	pairingGrants := flags.String("pairing-grants", "", "JSON machine and feature selections to approve with the pairing")
	invite := flags.String("invite", "", "pairing file")
	profiles := flags.String("profiles", "", "locally approved profiles file")
	allowDelivery := flags.Bool("allow-delivery", false, "approve execution of operator-supplied code as this user")
	cliDeliveryWorkdir := flags.String("cli-delivery-workdir", "", "worker-owned absolute directory for separately granted CLI delivery")
	allowFeatures := flags.Bool("allow-features", false, "opt in to separately configured managed features without granting workflow delivery")
	monitorSystem := flags.Bool("system", false, "share system resources and process identities with this worker's broker")
	monitorDocker := flags.Bool("docker", false, "share read-only Docker inventory with this worker's broker")
	disableMonitoring := flags.Bool("disable", false, "disable worker monitoring")
	timeout := flags.Int("timeout", 3600, "worker-local delivery timeout in seconds")
	workflow := flags.String("workflow-file", "", "local workflow to deliver with its source directory")
	terminalCommand := flags.String("terminal-command", "", "absolute executable for a scoped remote command")
	var terminalArgs stringList
	flags.Var(&terminalArgs, "terminal-arg", "one argument to pass verbatim to the scoped command (repeatable)")
	workdir := flags.String("workdir", ".", "source project directory")
	expectedDigest := flags.String("expected-digest", "", "require the exact previously previewed bundle digest")
	expectedFingerprint := flags.String("expected-fingerprint", "", "require the captured paired machine fingerprint for remote delivery")
	expectedGeneration := flags.String("expected-generation", "", "require the captured worker generation for remote delivery")
	batchID := flags.String("batch", "", "require an exact approved workflow batch")
	expectedRoot := flags.String("expected-root", "", "retain the captured root grant identity for remote delivery")
	dryRun := flags.Bool("dry-run", false, "preview delivery files and digest without submitting")
	localOwner := flags.String("local-bindings-for", "", "dedicated loopback worker for the desktop operator UID or SID")
	forwardLocal := flags.Bool("forward-local", false, "require a dedicated local worker under another OS account")
	forwardEnroll := flags.Bool("forward-enroll", false, "confirm a paired biometric approver on this foreground terminal")
	forwardBiometric := flags.String("forward-biometric", "", "require the enrolled per-use biometric signing key fingerprint")
	pushConfig := flags.String("approval-push", "", "absolute path to private provider configuration")
	allowNetwork := flags.Bool("allow-network-approvals", false, "also allow explicitly granted network clients alongside QR enrollment")
	hostPrompt := flags.String("host-prompt", "", "native prompt for trusted phone authentication on this host: both (default) or on-demand")
	trustedPhone := flags.Bool("trusted-phone-auth", false, "allow pinned biometric or local OS verification for dedicated application authentication requests")
	approvalHost := flags.String("approval-host", "", "registered host for local permission checks")
	permission := flags.String("permission", "", "host permission operation")
	forwardApprover := flags.String("forward-approver", "", "require a signed decision from a scoped client fingerprint or network approval delegates")
	requireForwardPAM := flags.Bool("forward-pam", false, "also require the Linux dockpipe-forward PAM service")
	reviewDigest := flags.String("review-digest", "", "exact reviewed device decision digest")
	forwardProject := flags.String("forward-project", "", "trusted desktop project directory for one reviewed workflow")
	forwardScope := flags.String("forward-scope", "", "reviewed sender scope for desktop resolution")
	var forwarding forwardingOptions
	flags.StringVar(&forwarding.brokerScope, "broker-forward", "", "request one desktop resolution of a reviewed workflow scope")
	flags.StringVar(&forwarding.approval, "approve-forward", "", "approve the reviewed sender scope for this forwarding operation")
	flags.DurationVar(&forwarding.lease, "lease", 0, "allow forwarding scope reuse for a fixed duration of 1s to 1h")
	flags.BoolVar(&forwarding.reuse, "reuse-forward", false, "require an existing approved local lease for this forwarding scope")
	flags.BoolVar(&forwarding.skipVault, "no-vault", false, "refuse delivery that requests secret forwarding")
	flags.BoolVar(&forwarding.skipVault, "no-op-inject", false, "alias for --no-vault")
	var environments, bindings, workerGrants stringList
	flags.Var(&environments, "secret-environment", "project secret environment for scoped delivery")
	flags.Var(&bindings, "forward-binding", "explicit project binding name (repeatable)")
	flags.Var(&workerGrants, "allow-binding-grant", "reviewed binding grant digest for this worker process (repeatable)")
	var includes, dependencies, artifacts stringList
	flags.Var(&includes, "include", "additional source path inside workdir (repeatable)")
	flags.Var(&dependencies, "dependency", "unpacked package directory to deliver (repeatable)")
	flags.Var(&artifacts, "artifact", "exact result file relative to delivered workdir (repeatable)")
	services := flags.Bool("services", false, "inspect local service registrations across state directories")
	enable := flags.Bool("enable", false, "enable and start the selected disabled user service")
	registration := flags.String("registration", "", "expected service name from remote info --services")
	manager := flags.String("manager", "", "expected native manager from remote info --services")
	uninstall := flags.Bool("uninstall", false, "stop and remove the selected user service without deleting saved settings or pairing")
	replaceService := flags.Bool("replace", false, "replace the user-service definition and restart it")
	updateService := flags.Bool("update", false, "update an existing standard worker registration")
	role := flags.String("role", "", "broker or worker service")
	idleSeconds := flags.Int("idle-seconds", 300, "global remote inactivity timeout in seconds (60..43200)")
	absoluteSeconds := flags.Int("absolute-seconds", 3600, "global remote absolute session lifetime in seconds (60..43200)")
	lockOnScreenLock := flags.Bool("lock-on-screen-lock", true, "lock remote access when the OS session locks")
	lockOnSleep := flags.Bool("lock-on-sleep", true, "lock remote access after sleep/resume")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	desktopWorkerService := command == "service-worker-desktop"
	if *desktopStdio && command != "desktop" && command != "desktop-worker" && command != "desktop-relay" && command != "desktop-administrator-relay" && command != "desktop-cleanup" && command != "network-proxy" && command != "network-worker" && !desktopWorkerService {
		return errors.New("--stdio requires a private bridge or desktop service")
	}
	if (command == "network-proxy" || command == "network-worker") && !*desktopStdio {
		return errors.New("network bridges require --stdio private lifetime transport")
	}
	if (command == "desktop" || command == "desktop-worker" || command == "desktop-relay" || command == "desktop-administrator-relay" || command == "desktop-cleanup") && !*desktopStdio {
		return errors.New("desktop bridges require --stdio private signaling transport")
	}
	if *services && command != "info" {
		return errors.New("--services is supported only by remote info")
	}
	if *enable && (command != "service" || *uninstall || *replaceService || *updateService) {
		return errors.New("--enable requires remote service and cannot be combined with other service actions")
	}
	if (*registration != "" || *manager != "") && ((!*uninstall && !*enable) || *registration == "" || *manager == "" || *state == "") {
		return errors.New("use --registration and --manager together with --state and --enable or --uninstall")
	}
	if *uninstall && (command != "service" || *replaceService || *updateService) {
		return errors.New("--uninstall requires remote service and cannot be combined with --replace or --update")
	}
	if *replaceService && command != "service" {
		return errors.New("--replace is supported only by remote service")
	}
	if *updateService && (command != "service" || *role != "worker" || *replaceService) {
		return errors.New("--update requires remote service --role worker and cannot be combined with --replace")
	}
	if *prepareTerminal && command != "terminal" {
		return errors.New("--prepare is supported only by remote terminal")
	}
	if *terminalHome && (command != "features-config" || *activationRequest != "") {
		return errors.New("--terminal-home requires features-config without --request")
	}
	if (*recoveryChoice != "verify" && *recoveryChoice != "retire-container") || *recoveryChoice != "verify" && command != "feature-reconcile" {
		return errors.New("--recovery requires feature-reconcile and verify or retire-container")
	}
	if (*expectedContainer != "" || *recoveryChoice == "retire-container") && (command != "feature-reconcile" || *recoveryChoice != "retire-container" || len(*expectedContainer) != 64 || strings.Trim(*expectedContainer, "0123456789abcdef") != "") {
		return errors.New("container retirement requires --expected-container with its exact reviewed full ID")
	}
	if *authentication != "auto" && *authentication != "never" {
		return errors.New("--auth must be auto or never")
	}

	var batchRequested bool
	var biometricRequested, enrollmentRequested bool
	var approverRequested, decisionRequested, localOwnerRequested bool
	var terminalRequested, approvalRequested, desktopRequested, brokerRequested bool
	securityChanges := map[string]bool{}
	flags.Visit(func(flag *flag.Flag) {
		switch flag.Name {
		case "batch":
			batchRequested = true
		case "idle-seconds", "absolute-seconds", "lock-on-screen-lock", "lock-on-sleep":
			securityChanges[flag.Name] = true
		case "terminal-command":
			terminalRequested = true
		case "local-bindings-for":
			localOwnerRequested = true
		case "review-digest":
			decisionRequested = true
		case "forward-biometric":
			biometricRequested = true
			approverRequested = true
			desktopRequested = true
		case "forward-enroll":
			enrollmentRequested = true
			desktopRequested = true
		case "forward-approver", "forward-pam":
			approverRequested = true
			desktopRequested = true
		case "forward-project", "forward-scope", "forward-local":
			desktopRequested = true
		case "broker-forward":
			brokerRequested = true
		case "approve-forward":
			approvalRequested = true
		case "lease":
			forwarding.leaseRequested = true
		}
	})
	if (command == "forward-approve" || command == "forward-deny") != decisionRequested || decisionRequested && !validForwardingDigest(*reviewDigest) {
		return errors.New("forward-approve and forward-deny require --review-digest")
	}
	if biometricRequested && !validForwardingDigest(*forwardBiometric) {
		return errors.New("--forward-biometric requires a pinned device key fingerprint")
	}
	if enrollmentRequested && (!*forwardEnroll || *forwardApprover != "" || biometricRequested) {
		return errors.New("--forward-enroll requires interactive enrollment without existing pins")
	}
	if *pushConfig != "" && (command != "serve" || !filepath.IsAbs(*pushConfig) || !*forwardEnroll && *forwardApprover == "") {
		return errors.New("--approval-push requires foreground serve with an approver and an absolute configuration path")
	}
	if *allowNetwork && !*forwardEnroll {
		return errors.New("--allow-network-approvals requires --forward-enroll")
	}
	if *forwardApprover == "network" && biometricRequested {
		return errors.New("network delegation cannot replace a pinned biometric approver")
	}
	if approverRequested && !*forwardEnroll && *forwardApprover != "network" && !validForwardingDigest(*forwardApprover) {
		return errors.New("--forward-approver requires the enrolled scoped client fingerprint")
	}
	if (command == "request-approval") != (*permission != "") {
		return errors.New("request-approval requires --permission")
	}
	if *hostPrompt != "" && (!*trustedPhone || *hostPrompt != "both" && *hostPrompt != "on-demand") {
		return errors.New("--host-prompt requires --trusted-phone-auth and either both or on-demand")
	}
	if *trustedPhone && (*approvalHost == "" || *requireForwardPAM || *allowNetwork || !*forwardEnroll && !biometricRequested) {
		return errors.New("--trusted-phone-auth requires --approval-host and --forward-enroll or both pins, without network delegation or --forward-pam")
	}
	if *approvalHost != "" {
		if command != "serve" || !contract.ValidID(*approvalHost) || *forwardProject != "" || *forwardScope != "" ||
			*forwardLocal || !*forwardEnroll && *forwardApprover == "" {
			return errors.New("--approval-host requires a standalone foreground serve with an approval policy")
		}
	} else if desktopRequested && (command != "serve" || !filepath.IsAbs(*forwardProject) || !validForwardingDigest(*forwardScope) || forwardingDisabled(false)) {
		return errors.New("desktop forwarding requires remote serve with --forward-project (absolute), --forward-scope (sender_scope) and enabled vault injection")
	}
	if brokerRequested && (*workflow == "" || forwarding.brokerScope == "") {
		return errors.New("--broker-forward requires --workflow-file and a reviewed sender_scope")
	}

	if approvalRequested && forwarding.approval == "" {
		return errors.New("--approve-forward requires the reviewed sender_scope digest")
	}

	deliveryRequested := *workflow != "" || *terminalCommand != ""
	var terminalArgv []string
	if terminalRequested || len(terminalArgs) != 0 {
		if command != "submit" || !absoluteTerminalCommand(*terminalCommand) || *workflow != "" || *profile != "" || len(includes)+len(dependencies)+len(artifacts) != 0 {
			return errors.New("an absolute --terminal-command requires remote submit without a workflow, profile, includes, dependencies or artifacts")
		}
		if *expectedRoot == "" {
			return errors.New("--terminal-command requires --expected-root")
		}
		terminalArgv = append([]string{*terminalCommand}, terminalArgs...)
	}

	if len(environments) != 0 || len(bindings) != 0 {
		if command != "submit" || !deliveryRequested {
			return errors.New("forwarding requires remote submit with --workflow-file or --terminal-command")
		}
		if len(environments) != 1 {
			return errors.New("forwarding requires exactly one --secret-environment")
		}
		forwarding.selection = &secretenv.Selection{Environment: environments[0], Bindings: bindings}
	}
	if len(terminalArgv) != 0 && forwarding.selection == nil {
		return errors.New("--terminal-command requires --secret-environment and at least one --forward-binding")
	}
	if localOwnerRequested && (*localOwner == "" || command != "worker" || len(workerGrants) == 0) {
		return errors.New("--local-bindings-for requires worker with --allow-binding-grant")
	}
	if len(workerGrants) != 0 {
		if command != "worker" {
			return errors.New("--allow-binding-grant requires remote worker")
		}
		if err := validateWorkerBindingGrants(workerGrants); err != nil {
			return err
		}
	}

	if forwarding.hasAuthorization() {
		if command != "submit" || !deliveryRequested || *dryRun {
			return errors.New("forwarding authorization flags require a remote delivery submission without --dry-run")
		}
		if err := forwarding.validateAuthorization(); err != nil {
			return err
		}
	}
	if forwarding.skipVault && (command != "submit" || !deliveryRequested) {
		return errors.New("--no-vault requires a remote delivery submission")
	}
	if len(securityChanges) != 0 && command != "security-policy" {
		return errors.New("remote lock policy flags are supported only by remote security-policy")
	}
	if (*monitorSystem || *monitorDocker || *disableMonitoring) && command != "monitoring" {
		return errors.New("--system, --docker and --disable are supported only by remote monitoring")
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected remote positional arguments")
	}
	groupSelection := contract.GroupSelection{Group: *group, GroupMember: *groupMember}
	if command == "group-resolve" {
		if *group == "" || groupSelection.ValidateSelection() != nil || *node != "" || *workflow != "" {
			return errors.New("group-resolve requires --group and accepts an optional --group-member")
		}
	} else if *group != "" || *groupMember != "" {
		if command != "submit" || *workflow == "" || groupSelection.ValidateSelection() != nil {
			return errors.New("blue/green selection requires --group and --workflow-file on remote submit")
		}
		if (*node != "" || *expectedDigest != "") && (*expectedFingerprint == "" || *expectedGeneration == "") {
			return errors.New("reviewed group delivery requires the preview's exact --node, --expected-fingerprint and --expected-generation")
		}
	}
	var capturedTarget contract.FeatureTarget
	if *expectedFingerprint != "" || *expectedGeneration != "" || *expectedRoot != "" {
		capturedTarget = contract.FeatureTarget{Node: *node, Fingerprint: *expectedFingerprint, Generation: *expectedGeneration}
		if command != "submit" || !deliveryRequested || (*expectedRoot != "" && !contract.ValidID(*expectedRoot)) {
			return errors.New("captured target flags require remote delivery and an exact valid machine identity")
		}
		if *dryRun && *expectedGeneration == "" && contract.ValidID(*node) && validForwardingDigest(*expectedFingerprint) {
			forwarding.previewFingerprint = *expectedFingerprint
			capturedTarget = contract.FeatureTarget{}
		} else if capturedTarget.Validate() != nil {
			return errors.New("captured target flags require remote delivery and an exact valid machine identity")
		}
	}
	if *expectedDigest != "" && command != "submit" && !desktopWorkerService {
		return errors.New("--expected-digest is supported only by submit")
	}
	if batchRequested && (command != "submit" || !validForwardingDigest(*batchID) || *workflow == "" ||
		*authentication != "never" || !validForwardingDigest(*expectedDigest) || capturedTarget.Validate() != nil ||
		*dryRun || groupSelection != (contract.GroupSelection{}) || len(dependencies)+len(artifacts) != 0) {
		return errors.New("--batch requires a plain pinned workflow, --expected-digest and --auth never")
	}
	if command == "batch-approve" && *authentication == "never" {
		return errors.New("batch approval requires fresh authentication")
	}
	if *activationApproval != "" && command != "batch-approve" && command != "edge-activate" && command != "tunnel-recover" {
		return errors.New("--approve requires edge-activate or tunnel-recover")
	}
	if *reviewToken != "" && command != "job-interruption-acknowledge" {
		return errors.New("--review-token requires job-interruption-acknowledge")
	}
	if *activationRequest != "" && command != "batch-preview" && command != "batch-approve" && command != "group-save" && command != "edge-activate" && command != "feature-prepare" && command != "feature-call" && command != "feature-status" && command != "feature-cancel" && command != "feature-reconcile" && command != "features-config" && command != "terminal" && command != "terminal-status" && command != "terminal-close" && !desktopRequestCommand(command) && command != "network-config" && command != "network-proxy" && command != "network-trust" && !guestRequestCommand(command) && !desktopWorkerService {
		return errors.New("--request requires edge-activate or an explicit feature request command")
	}
	if *dryRun && command != "submit" && command != "edge-activate" && command != "tunnel-recover" {
		return errors.New("--dry-run requires submit, edge-activate or tunnel-recover")
	}
	if (*workflow != "" || len(includes)+len(dependencies)+len(artifacts) != 0) && command != "submit" {
		return errors.New("workflow delivery options are supported only by remote submit")
	}
	if *endpoint != "" && command != "pair" {
		return errors.New("--endpoint is supported only by remote pair")
	}
	if *code != "" && command != "approve" && command != "deny" {
		return errors.New("--code is supported only by remote approve or deny")
	}
	if *allowDelivery && command != "pair" {
		return errors.New("--allow-delivery must be approved on the worker with remote pair")
	}
	if *cliDeliveryWorkdir != "" && (command != "pair" || *endpoint == "" || !*allowDelivery) {
		return errors.New("--cli-delivery-workdir requires online remote pair with --allow-delivery")
	}
	var delivery *contract.DeliveryPermission
	if *allowDelivery {
		delivery = &contract.DeliveryPermission{TimeoutSeconds: *timeout, CLIWorkdir: *cliDeliveryWorkdir}
	}
	if *cliDeliveryWorkdir != "" {
		if err := validatePairingCLIWorkdir(*cliDeliveryWorkdir); err != nil {
			return err
		}
	}
	if *allowFeatures && (command != "pair" || *endpoint == "") {
		return errors.New("--allow-features requires online remote pair with --endpoint")
	}
	if *attestationRoots != "" && command != "security-key-register" {
		return errors.New("--attestation-roots is supported only by remote security-key-register")
	}
	if *interaction != "terminal" && *interaction != "gui" {
		return errors.New("--interaction must be terminal or gui")
	}
	if *interaction != "terminal" && command != "approve" && command != "security-key-register" && command != "unlock" {
		return errors.New("--interaction is supported only by remote approve, security-key-register or unlock")
	}
	if command == "desktop-prepare" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return prepareDesktop(ctx, *activationRequest, os.Stdout)
	}
	if command == "feature-prepare" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return prepareFeature(ctx, *activationRequest, os.Stdout)
	}
	if command == "broker-service" && !filepath.IsAbs(*state) {
		return errors.New("remote broker-service requires an explicit absolute broker state directory")
	}
	if command == "worker-service" && !filepath.IsAbs(*state) {
		return errors.New("remote worker-service requires an explicit absolute worker state directory")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Local authentication uses the account's canonical IPC endpoint and
	// needs no project or state directory. PAM may provide no HOME.
	switch command {
	case "review-local":
		return reviewLocal(ctx)
	case "request-approval":
		if *permission == "pam-user" {
			if err := validateUserPAM(); err != nil {
				return err
			}
		}
		_, err := remoteio.CallSecurity(ctx, remoteio.SecurityRequest{Action: "host-approval", Permission: *permission})
		return err
	}

	root, err := stateRoot(*state)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, hardwareInteractionModeKey{}, *interaction)
	ctx = context.WithValue(ctx, remoteAuthenticationKey{}, *authentication == "auto")
	// Setup hands the terminal to dependency installers and provider authentication.
	// An outer spinner would overwrite their prompts even when nested operations are quiet.
	options := infrastructure.OperationOptions{Spinner: command != "setup" && command != "pair" && command != "approve" && command != "security-key-register" && command != "unlock" && command != "security-policy" && command != "terminal" && command != "desktop" && command != "desktop-worker" && command != "desktop-relay" && command != "desktop-administrator-relay" && command != "desktop-cleanup" && command != "network-proxy" && command != "network-worker"}
	if *authentication == "auto" || desktopWorkerService || command == "worker-service" || command == "broker-service" {
		options.Spinner = false
	}
	return infrastructure.RunOperationWithOptions(os.Stderr, "remote."+command, "Remote "+command, nil, options, func() error {
		switch command {
		case "approval-inbox", "forward-identity", "forward-review", "forward-approve", "forward-deny":
			return bindingReviewCommand(ctx, root, command, *reviewDigest)
		case "guest-status":
			return guestStatus(ctx, root, *node)
		case "guest-grant", "guest-grant-revoke", "guest-prepare", "guest-enroll", "guest-release":
			return guestCommand(ctx, root, command, *activationRequest, *id)
		case "network-config", "network-catalog", "network-proxy", "network-worker", "network-trust":
			return networkCommand(ctx, root, command, *activationRequest)
		case "desktop":
			return desktopViewer(ctx, root, *activationRequest)
		case "desktop-administrator-relay":
			return desktopAdministratorRelayBridge(ctx, root, *activationRequest)
		case "desktop-administrator-approval", "desktop-administrator-grant", "desktop-administrator-service":
			return desktopAdministratorCommand(ctx, root, command, *activationRequest)
		case "desktop-relay":
			return desktopRelayBridge(ctx, root, *activationRequest)
		case "desktop-cleanup":
			return desktopCleanupBridge(ctx, root, *activationRequest)
		case "desktop-worker":
			return desktopWorkerBridge(ctx, root)
		case "desktop-readiness":
			status, err := remoteio.InspectDesktopReadiness(ctx, root)
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(status)
		case "desktop-config", "desktop-catalog", "desktop-open", "desktop-status", "desktop-pulse", "desktop-signal", "desktop-close":
			return desktopCommand(ctx, root, command, *activationRequest)
		case "tunnel-health", "tunnel-recover":
			return tunnelCommand(ctx, root, command, *activationApproval, *dryRun)
		case "edge-activate":
			return activateEdge(ctx, root, *activationRequest, *activationApproval, *dryRun)
		case "edge-status":
			return edgeStatus(ctx, root, *id)
		case "unlock-app":
			return authenticateAppUser(ctx)
		case "unlock", "lock", "security-status", "security-policy":
			return remoteSecurity(ctx, root, command, securityChanges, *idleSeconds, *absoluteSeconds, *lockOnScreenLock, *lockOnSleep)
		case "revoke-forward":
			return revokeForwarding(ctx, root)
		case "security-key-register":
			return registerPairingKey(ctx, root, *attestationRoots)
		case "monitoring":
			return configureMonitoring(root, *monitorSystem, *monitorDocker, *disableMonitoring)
		case "observe":
			return observeRemote(ctx, root, *node)
		case "group-list", "group-save":
			return connectionGroups(ctx, root, command, *activationRequest)
		case "group-resolve":
			return resolveConnectionGroup(ctx, root, groupSelection)
		case "features", "access-choices":
			return featureCatalog(ctx, root, command == "access-choices")
		case "access-policy":
			return readActiveAccessPolicy(ctx, root)
		case "feature-call":
			return callFeature(ctx, root, *activationRequest)
		case "feature-status", "feature-cancel":
			return inspectFeature(ctx, root, *activationRequest, command == "feature-cancel")
		case "feature-reconcile":
			return reconcileFeature(ctx, root, *activationRequest, *recoveryChoice, *expectedContainer)
		case "enable-local-worker":
			return enableLocalWorker(ctx, root, *node)
		case "features-config":
			if *terminalHome {
				return configureWorkerFeatures(ctx, root, "", true)
			}
			return configureFeatures(ctx, root, *activationRequest)
		case "terminal":
			return remoteTerminal(ctx, root, *activationRequest, *prepareTerminal)
		case "terminal-status", "terminal-close":
			return inspectTerminal(ctx, root, *activationRequest, command == "terminal-close")
		case "info":
			info, configErr := describeRemote(root)
			if *services {
				inventory, err := inventoryServices(ctx, info)
				if err != nil {
					return err
				}
				if configErr != nil {
					inventory.Warnings = append(inventory.Warnings, "Saved connection settings could not be read. Check remote info for details.")
				}
				return json.NewEncoder(os.Stdout).Encode(inventory)
			}
			if configErr != nil {
				return configErr
			}
			return json.NewEncoder(os.Stdout).Encode(info)
		case "init":
			_, err := initialize(root, *listen)
			return err
		case "setup":
			return setup(ctx, root, *listen, *resolver, *hostname, *workdir, checkDependencies)
		case "serve":
			if desktopRequested {
				policy := remoteio.DesktopForwarding{ApprovalHost: *approvalHost}
				var err error
				if *approvalHost == "" {
					policy, err = desktopForwardingPolicy(*forwardProject, *forwardScope)
					if err != nil {
						return err
					}
				}

				policy.TrustedPhoneAuth = *trustedPhone
				policy.LocalPromptOnDemand = *hostPrompt == "on-demand"
				policy.Local = *forwardLocal
				policy.PushConfig = *pushConfig
				policy.AllowNetwork = *allowNetwork
				policy.Enroll = *forwardEnroll
				policy.Approver = *forwardApprover
				policy.BiometricKey = *forwardBiometric
				if *requireForwardPAM {
					policy.StepUp, err = osauth.ForwardingPAM()
					if err != nil {
						return err
					}
				}
				return serveBroker(ctx, root, func() {}, &policy)
			}

			return serve(ctx, root)
		case "pairing-open", "pairing-close", "pairings", "approve", "deny":
			if *pairingGrants != "" {
				if command != "approve" {
					return errors.New("pairing grants can only be supplied when approving a pairing")
				}
				var grants []contract.PairingGrant
				if len(*pairingGrants) > contract.MaxPairingGrantsBody || remoteio.Decode([]byte(*pairingGrants), &grants) != nil {
					return errors.New("invalid pairing permission selection")
				}
				return approveWithHardwareKeyAndGrants(ctx, root, *code, grants)
			}
			return pairingOperator(ctx, root, command, *code)
		case "pair":
			if *endpoint != "" {
				if *invite != "" || *profiles != "" {
					return errors.New("online pairing cannot be combined with invitation or profiles files")
				}
				return pairOnlineWithFeatures(ctx, root, *endpoint, *node, delivery, *allowFeatures)
			}
			return pairWithDelivery(ctx, root, *invite, *profiles, delivery)
		case "worker":
			var config contract.WorkerConfig
			if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &config); err != nil {
				return err
			}
			config.BindingGrants = workerGrants
			executable, err := process.Executable()
			if err != nil {
				return err
			}
			if localOwnerRequested {
				config.LocalBindingOwner = *localOwner
				return remoteio.RunWorkflowWorker(ctx, root, executable, config)
			}
			return remoteio.RunWorker(ctx, root, executable, config)
		case "broker-boot":
			return printBrokerBoot(root, os.Stdout)
		case "broker-service":
			return runBootBrokerService(root)
		case "worker-service":
			return runBootWorkerService(root)
		case "service-worker-desktop":
			return superviseDesktopWorker(ctx, root, *activationRequest, *expectedDigest, *desktopStdio)
		case "service":
			if *uninstall || *enable {
				return manageRegistration(ctx, root, *role, *registration, *manager, *enable)
			}
			if *updateService {
				return installRemoteService(ctx, root, "worker", updateStandardWorker)
			}
			return installServiceWithReplacement(ctx, root, *role, *replaceService)
		case "batch-preview", "batch-approve", "batch-revoke":
			return workflowBatchCommand(ctx, root, command, *activationRequest, *activationApproval, *id)
		case "submit":
			if deliveryRequested {
				if *profile != "" {
					return errors.New("choose --workflow-file or --profile, not both")
				}
				return submitCapturedDelivery(ctx, root, *node, *id, *workdir, *workflow, terminalArgv, includes, dependencies, artifacts, *dryRun, *expectedDigest, capturedTarget, *expectedRoot, groupSelection, forwarding, *batchID)
			}
			if *dryRun || *expectedDigest != "" || len(includes)+len(dependencies)+len(artifacts) != 0 {
				return errors.New("delivery options require --workflow-file")
			}
			return operator(ctx, root, command, *node, *profile, *id, *out)
		case "invite", "nodes", "jobs", "result", "job-log", "cancel", "revoke", "remove":
			return operator(ctx, root, command, *node, *profile, *id, *out)
		case "job-interruption-inspect", "job-interruption-acknowledge":
			request := contract.JobInterruptionRequest{ID: *id, Node: *node, ReviewToken: *reviewToken}
			return reviewJobInterruption(ctx, root, request, command == "job-interruption-acknowledge")
		default:
			return fmt.Errorf("unknown remote command %q\n%s", command, usage)
		}
	})
}

func operator(ctx context.Context, root, command, node, profile, id, output string) error {
	client, err := operatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	switch command {
	case "invite":
		if output == "" {
			return errors.New("--out is required; pairing secrets are never printed")
		}
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			return errors.New("invitation output already exists or is inaccessible")
		}
		if err := remoteio.PrivateDirectory(filepath.Dir(output)); err != nil {
			return err
		}
		var invitation contract.Invitation
		if err := client.Call(ctx, "/v1/invite", map[string]string{"node": node}, &invitation); err != nil {
			return err
		}
		info, err := describeRemote(root)
		if err != nil {
			return err
		}
		if info.Broker == nil {
			return errors.New("broker connection is not configured")
		}
		invitation.Endpoint = info.Broker.Endpoint
		if err := remoteio.WritePrivate(output, invitation); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Invitation saved to %s (expires in 15 minutes). Transfer it privately to %s. There, run: dockpipe remote pair --invite <private-file> --allow-delivery.\n", output, node)
		return nil
	case "submit":
		request := contract.Submission{ID: id, Node: node, Profile: profile}
		if err := request.Validate(); err != nil {
			return err
		}
		var job contract.Job
		if err := client.Call(ctx, "/v1/submit", request, &job); err != nil {
			return err
		}
		job.Result = nil
		return json.NewEncoder(os.Stdout).Encode(job)
	case "result":
		var job contract.Job
		if err := client.Call(ctx, "/v1/job", map[string]string{"id": id}, &job); err != nil {
			return err
		}
		if output != "" {
			return saveResult(output, job)
		}
		job.Result = nil
		return json.NewEncoder(os.Stdout).Encode(job)
	case "job-log":
		if !contract.ValidID(id) {
			return errors.New("live log preview requires an exact --id")
		}
		var preview contract.LiveLogView
		if err := client.Call(ctx, "/v1/job-log", map[string]string{"id": id}, &preview); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(preview)
	case "cancel":
		var job contract.Job
		if err := client.Call(ctx, "/v1/cancel", map[string]string{"id": id}, &job); err != nil {
			return err
		}
		job.Result = nil
		return json.NewEncoder(os.Stdout).Encode(job)
	default:
		var response json.RawMessage
		if err := client.Call(ctx, "/v1/"+command, map[string]string{"id": id}, &response); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(response)
	}
}

func pairWithDelivery(ctx context.Context, root, invitePath, profilesPath string, delivery *contract.DeliveryPermission) error {
	if err := remoteio.PrivateDirectory(root); err != nil {
		return err
	}
	unlock, err := remoteio.LockWorker(root)
	if err != nil {
		return err
	}
	defer unlock()
	var invitation contract.Invitation
	if err := remoteio.ReadPrivate(invitePath, &invitation); err != nil {
		return err
	}
	if invitation.Schema != contract.Version || !contract.ValidID(invitation.Node) {
		return errors.New("invalid invitation")
	}
	if err := contract.Endpoint(invitation.Endpoint); err != nil {
		return err
	}
	profiles := map[string]contract.Profile{}
	if profilesPath != "" {
		data, err := os.ReadFile(profilesPath)
		if err != nil {
			return err
		}
		if len(data) > 64<<10 {
			return errors.New("profiles file exceeds 64 KiB")
		}
		if err := remoteio.Decode(data, &profiles); err != nil {
			return err
		}
	}
	if err := remoteio.ValidateWorkerAuthority(contract.WorkerConfig{Profiles: profiles, Delivery: delivery}); err != nil {
		return fmt.Errorf("approve --allow-delivery or provide --profiles: %w", err)
	}
	configPath := filepath.Join(root, "worker.json")
	config := contract.WorkerConfig{}
	if err := remoteio.ReadPrivate(configPath, &config); os.IsNotExist(err) {
		token, err := remoteio.Secret()
		if err != nil {
			return err
		}
		config = contract.WorkerConfig{Schema: contract.Version, Endpoint: invitation.Endpoint, Node: invitation.Node, Token: token, Profiles: profiles, Delivery: delivery}
		if err := remoteio.WritePrivate(configPath, config); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if config.Endpoint != invitation.Endpoint || config.Node != invitation.Node {
		return errors.New("worker is already bound to another invitation")
	}
	if !reflect.DeepEqual(config.Profiles, profiles) || !reflect.DeepEqual(config.Delivery, delivery) {
		return errors.New("worker authority differs from the saved pairing; inspect the local worker configuration before changing authority")
	}
	client, err := remoteio.NewClient(config.Endpoint, "")
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	if err := client.Call(ctx, "/v1/pair", map[string]string{"node": config.Node, "secret": invitation.Secret, "token": config.Token}, nil); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Paired worker %s. Next: dockpipe remote worker --state %q (foreground), or dockpipe remote service --role worker --state %q.\n", config.Node, root, root)
	if delivery != nil {
		fmt.Fprintln(os.Stderr, "Delivery enabled: this broker may execute supplied workflows with your user permissions. It is not a sandbox.")
	}
	return nil
}

func saveResult(output string, job contract.Job) error {
	if job.Result == nil {
		return errors.New("job has no result yet")
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("result output must be a new directory")
	}
	if err := remoteio.PrivateDirectory(output); err != nil {
		return err
	}
	if err := remoteio.WritePrivate(filepath.Join(output, "result.json"), job); err != nil {
		return err
	}
	for name, data := range job.Result.Artifacts {
		if !remoteio.SafeRelative(name) {
			return errors.New("invalid result artifact path")
		}
		path := filepath.Join(output, "artifacts", filepath.FromSlash(name))
		if err := remoteio.PrivateDirectory(filepath.Dir(path)); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(output, "workflow.log"), []byte(job.Result.Log), 0o600)
}
