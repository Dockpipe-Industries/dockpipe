package clonecmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"dockpipe/src/lib/application/internal/treecopy"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/filepublication"
	"dockpipe/src/lib/infrastructure/packagebuild"
)

func SafeDestinationName(name string) bool {
	return len(name) <= 128 && !strings.Contains(name, "/") && filepath.IsLocal(name) && contract.SafeBundlePath(name)
}

func Review(ctx context.Context, archive, entry, expected string) (string, error) {
	var digest string
	err := withCloneablePackage(ctx, archive, entry, expected, func(_, reviewed string) error {
		digest = reviewed
		return nil
	})
	return digest, err
}

func RunReviewed(args []string) error {
	flags := flag.NewFlagSet("workflow clone-package-reviewed", flag.ContinueOnError)
	archive := flags.String("archive", "", "absolute installed user workflow archive")
	entry := flags.String("entry", "", "workflow config.yml member")
	expected := flags.String("expected-sha256", "", "reviewed archive digest")
	workspace := flags.String("workdir", "", "absolute serving workspace")
	name := flags.String("name", "", "new workflow directory name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	digest, err := hex.DecodeString(*expected)
	if err != nil || len(digest) != 32 || !filepath.IsAbs(*archive) || !filepath.IsAbs(*workspace) ||
		!SafeDestinationName(*name) || flags.NArg() != 0 {
		return errors.New("reviewed package clone requires an exact archive, digest, workspace and new workflow name")
	}
	if !filepublication.SupportsRenameNew() {
		return filepublication.ErrRenameNewUnsupported
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = withCloneablePackage(ctx, *archive, *entry, *expected, func(source, _ string) error {
		return publishWorkflow(ctx, source, *workspace, *name)
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, filepath.ToSlash(filepath.Join(infrastructure.DefaultUserWorkflowsDirRel, *name)))
	return nil
}

func withCloneablePackage(ctx context.Context, archive, entry, expected string, use func(source, digest string) error) error {
	if !infrastructure.ValidReviewedPackageWorkflowEntry(entry) {
		return errors.New("select a contained workflow config.yml entry")
	}
	return infrastructure.WithReviewedUserWorkflowArchive(ctx, archive, expected, func(root, digest string) error {
		config, err := os.Stat(filepath.Join(root, filepath.FromSlash(entry)))
		if err != nil || !config.Mode().IsRegular() {
			return errors.New("the selected archive does not contain that workflow entry")
		}
		manifest, err := infrastructure.ReviewedPackageWorkflowManifest(root, entry)
		if err != nil {
			return err
		}
		name, version, valid := packagebuild.PackageArchiveIdentity(archive, "workflow")
		if !valid || manifest.Kind != "workflow" || packagebuild.SafeTarballToken(manifest.Name) != name ||
			manifest.Version != "" && manifest.Version != version {
			return errors.New("the selected workflow member is outside the named archive package")
		}
		if err := requireClonePermission(manifest.Name, manifest.AllowClone); err != nil {
			return err
		}
		manifestPath := (contract.Bundle{WorkflowFile: entry}).PackageWorkflowManifestPath()
		return use(filepath.Dir(filepath.Join(root, filepath.FromSlash(manifestPath))), digest)
	})
}

func publishWorkflow(ctx context.Context, source, workspace, name string) error {
	if err := infrastructure.ValidateUnlinkedPath(workspace); err != nil {
		return err
	}
	workspaceRoot, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer workspaceRoot.Close()

	const workflows = infrastructure.DefaultUserWorkflowsDirRel
	if err := workspaceRoot.Mkdir(workflows, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	expected, err := workspaceRoot.Lstat(workflows)
	if err != nil {
		return err
	}
	if !expected.IsDir() {
		return errors.New("the workspace workflows entry must be an unlinked directory")
	}
	root, err := workspaceRoot.OpenRoot(workflows)
	if err != nil {
		return err
	}
	defer root.Close()

	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	opened, err := directory.Stat()
	if err != nil || !os.SameFile(expected, opened) {
		return errors.New("the workspace workflows directory changed")
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	temporary := ".dockpipe-clone-" + hex.EncodeToString(nonce[:])
	if err := root.Mkdir(temporary, 0o700); err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = root.RemoveAll(temporary)
		}
	}()
	staged, err := root.OpenRoot(temporary)
	if err != nil {
		return err
	}
	stageErr := stageWorkflow(ctx, source, staged)
	if err := errors.Join(stageErr, staged.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := filepublication.RenameNewAt(directory, temporary, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("destination exists: %s", filepath.ToSlash(filepath.Join(workflows, name)))
		}
		return err
	}
	published = true
	return nil
}

func stageWorkflow(ctx context.Context, source string, staged *os.Root) error {
	if err := treecopy.CopyIntoRoot(ctx, source, staged); err != nil {
		return err
	}
	return staged.Chmod(".", 0o755)
}
