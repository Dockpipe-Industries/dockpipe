package application

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"dockpipe/src/lib/infrastructure"
)

func cmdPackageUninstall(args []string) error {
	flags := flag.NewFlagSet("package uninstall", flag.ContinueOnError)
	path := flags.String("path", "", "absolute optional-package archive path from package list --format json")
	expectedDigest := flags.String("expected-sha256", "", "require the reviewed archive SHA-256")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *path == "" || flags.NArg() != 0 {
		return fmt.Errorf("package uninstall requires --path <user package archive> and no positional arguments")
	}
	reviewed := false
	flags.Visit(func(option *flag.Flag) {
		if option.Name == "expected-sha256" {
			reviewed = true
		}
	})
	var err error
	if !reviewed {
		err = infrastructure.UninstallUserPackage(*path)
	} else {
		err = infrastructure.UninstallReviewedUserPackage(*path, *expectedDigest)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Path string `json:"path"`
	}{*path})
}
