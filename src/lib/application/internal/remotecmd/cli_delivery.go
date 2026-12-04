package remotecmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
)

func writeCLIDeliveryDigest(args []string, output io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(output, "Usage: dockpipe remote cli-delivery-digest -- <dockpipe arguments>")
		return err
	}
	if len(args) < 2 || args[0] != "--" {
		return errors.New("supply the exact reviewed Dockpipe arguments after --")
	}

	bundle := contract.Bundle{CLIArguments: args[1:]}
	digest, err := bundle.Digest()
	if err != nil {
		return err
	}

	return json.NewEncoder(output).Encode(struct {
		BundleDigest string `json:"bundle_digest"`
	}{BundleDigest: digest})
}

func validatePairingCLIWorkdir(workdir string) error {
	if !filepath.IsAbs(workdir) || filepath.Clean(workdir) != workdir || infrastructure.ValidateUnlinkedPath(workdir) != nil {
		return errors.New("--cli-delivery-workdir requires a clean absolute directory without symlinks")
	}

	info, err := os.Stat(workdir)
	if err != nil || !info.IsDir() {
		return errors.New("--cli-delivery-workdir must identify an existing directory on this worker")
	}

	return nil
}
