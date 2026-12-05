package application

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/packagecatalog"
	"dockpipe/src/lib/infrastructure/packageplatform"
)

func cmdPackageRemote(args []string, install bool) error {
	command := "catalog"
	if install {
		command = "install"
	}
	flags := flag.NewFlagSet("package "+command, flag.ContinueOnError)
	remote := flags.String("remote", "", "HTTPS latest, release, or store manifest URL (required)")
	kind := flags.String("kind", "", "package kind: core, workflow, resolver (install only)")
	name := flags.String("name", "", "package name (install only)")
	checksum := flags.String("sha256", "", "expected package archive SHA-256; rejects a changed selection (install only)")
	catalogDigest := ""
	codec := "gzip"
	if install {
		flags.StringVar(&catalogDigest, "expected-catalog-sha256", "", "require the reviewed platform catalog SHA-256")
		flags.StringVar(&codec, "codec", "gzip", "archive codec: gzip, zstd, or a locally registered decoder (install only)")
	}
	includeHidden := false
	if !install {
		flags.BoolVar(&includeHidden, "include-hidden", false, "include packages hidden from discovery")
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *remote == "" {
		return fmt.Errorf("package %s requires --remote <HTTPS manifest URL> and no positional arguments", command)
	}
	if install && (*kind == "" || *name == "") {
		return fmt.Errorf("package install requires --kind and --name")
	}
	if !install && (*kind != "" || *name != "" || *checksum != "") {
		return fmt.Errorf("--kind, --name, and --sha256 are install options")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	client := packagecatalog.NewClient()
	platform, err := packageplatform.Current()
	if err != nil {
		return err
	}
	catalog, err := client.Load(ctx, *remote, platform)
	if err != nil {
		return err
	}
	if !install {
		return json.NewEncoder(os.Stdout).Encode(catalog.Discovery(includeHidden))
	}
	if catalogDigest != "" && catalogDigest != catalog.Fingerprint() {
		return fmt.Errorf("package catalog changed since review; refresh the catalog before installing")
	}
	for _, entry := range catalog.Packages {
		if entry.Kind != *kind || entry.Name != *name {
			continue
		}
		entry, err = packagecatalog.SelectArchive(entry, codec)
		if err != nil {
			return err
		}
		if *checksum != "" && !strings.EqualFold(*checksum, entry.SHA256) {
			return fmt.Errorf("selected package changed in the remote; refresh the catalog before installing")
		}
		root, err := infrastructure.GlobalPackagesRoot()
		if err != nil {
			return err
		}
		installed, err := client.InstallWithDependenciesUsingCodec(ctx, catalog, entry, root, codec)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(struct {
			Path string `json:"path"`
		}{installed})
	}
	return fmt.Errorf("package %s/%s is not in this catalog", *kind, *name)
}
