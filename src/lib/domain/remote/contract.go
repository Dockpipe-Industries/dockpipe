// Package remote defines a single-node workflow delivery contract. It does not
// select nodes, schedule graphs, provision environments, or define edge vendors.
package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const Version = "dockpipe.remote/v1"

// Allow base64 artifacts and worst-case JSON escaping of the bounded log.
const MaxBody = 20 << 20
const MaxLog = 1 << 20
const MaxArtifacts = 8 << 20

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func ValidID(value string) bool { return identifier.MatchString(value) }

// Endpoint requires authenticated HTTPS outside explicit numeric loopback.
func Endpoint(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("remote endpoint must be an HTTPS origin without credentials, query, or path")
	}
	if u.Scheme == "https" {
		return nil
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme == "http" && ip != nil && ip.IsLoopback() {
		return nil
	}
	return errors.New("remote endpoint requires HTTPS; HTTP is allowed only on numeric loopback")
}

type Submission struct {
	BindingGrant string `json:"binding_grant,omitempty"`
	// Target pins a captured profile or bundle to a worker generation. Root
	// optionally narrows bundle delivery to an advertised machine root.
	// Legacy node-only callers retain the separately authorized delivery contract.
	Target            FeatureTarget `json:"target,omitzero"`
	Root              string        `json:"root,omitempty"`
	ID                string        `json:"id"`
	Node              string        `json:"node"`
	Profile           string        `json:"profile,omitempty"`
	BundleHash        string        `json:"bundle_hash,omitempty"`
	ProfileArgvSHA256 string        `json:"profile_argv_sha256,omitempty"`
}

func (s Submission) Validate() error {
	if s.BindingGrant != "" && (!featureDigest(s.BindingGrant) || s.BundleHash == "" || s.Target.Validate() != nil) {
		return errors.New("binding delivery requires a captured worker and bundle")
	}

	if s.Target != (FeatureTarget{}) {
		if err := s.Target.Validate(); err != nil || s.Target.Node != s.Node {
			return errors.New("captured workflow target must match the exact machine")
		}
		if s.Root != "" && (s.BundleHash == "" || !ValidID(s.Root)) {
			return errors.New("captured workflow root requires a delivery bundle and a bounded grant identifier")
		}
	} else if s.Root != "" {
		return errors.New("captured workflow root requires a machine target")
	}
	if !ValidID(s.ID) || !ValidID(s.Node) {
		return errors.New("job and node must be bounded identifiers")
	}
	if s.ProfileArgvSHA256 != "" && (s.Profile == "" || s.Target == (FeatureTarget{}) ||
		s.BundleHash != "" || !featureDigest(s.ProfileArgvSHA256)) {
		return errors.New("an argv digest requires an exact installed CLI profile and worker")
	}
	if s.BundleHash != "" {
		decoded, err := hex.DecodeString(s.BundleHash)
		if err != nil || len(decoded) != 32 || strings.ToLower(s.BundleHash) != s.BundleHash || s.Profile != "" {
			return errors.New("delivery must select a SHA256 bundle instead of a profile")
		}
	} else if !ValidID(s.Profile) {
		return errors.New("select a worker profile or a workflow delivery")
	}
	return nil
}

// Profile selects a preinstalled workflow using worker-local authority.
// Bundle submissions instead require a separate DeliveryPermission.
type Profile struct {
	App            *AppPresentation `json:"app,omitempty"`
	Workdir        string           `json:"workdir"`
	Workflow       string           `json:"workflow,omitempty"`
	WorkflowFile   string           `json:"workflow_file,omitempty"`
	CLIArguments   []string         `json:"cli_arguments,omitempty"`
	TimeoutSeconds int              `json:"timeout_seconds"`
	Artifacts      []string         `json:"artifacts,omitempty"`

	// Staging sets this for native package execution on embedded workers.
	StagedPackage bool `json:"-"`
}

// InstalledCLIArgumentsDigest binds the order and byte representation of argv.
// No command environment, shell expansion or worker-local path is implied.
// It returns an empty digest if an argument cannot round-trip through JSON.
func InstalledCLIArgumentsDigest(arguments []string) string {
	for _, argument := range arguments {
		if !utf8.ValidString(argument) {
			return ""
		}
	}

	data, _ := json.Marshal(arguments)
	digest := sha256.Sum256(append([]byte("dockpipe-installed-cli-argv/v1\x00"), data...))
	return hex.EncodeToString(digest[:])
}

type Invitation struct {
	Schema    string    `json:"schema"`
	Endpoint  string    `json:"endpoint"`
	Node      string    `json:"node"`
	Secret    string    `json:"secret"`
	ExpiresAt time.Time `json:"expires_at"`
}

type WorkerConfig struct {
	// BindingGrants are explicitly supplied for this worker process only.
	LocalBindingOwner string              `json:"-"`
	BindingGrants     []string            `json:"-"`
	GuestGrant        string              `json:"guest_grant,omitempty"`
	Features          bool                `json:"features,omitempty"`
	MachineKey        string              `json:"machine_key,omitempty"`
	MachinePrivateKey []byte              `json:"machine_private_key,omitempty"`
	BrokerKey         string              `json:"broker_key,omitempty"`
	Schema            string              `json:"schema"`
	Endpoint          string              `json:"endpoint"`
	Node              string              `json:"node"`
	Token             string              `json:"token"`
	Profiles          map[string]Profile  `json:"profiles"`
	Delivery          *DeliveryPermission `json:"delivery,omitempty"`
}

// EdgeConfig is written by a resolver after its provider-specific setup. Core
// only supervises the declared process and verifies the published endpoint.
// Credentials must be file references in argv, never inline values.
type EdgeConfig struct {
	Schema     string   `json:"schema"`
	Endpoint   string   `json:"endpoint"`
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
}
