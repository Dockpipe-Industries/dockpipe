package application

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/domain/packagecontract"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/engineversion"
	"dockpipe/src/lib/infrastructure/packagebuild"
	"gopkg.in/yaml.v3"
)

func cmdPackageLaunch(args []string) error {
	flags := flag.NewFlagSet("package launch", flag.ContinueOnError)
	selected := flags.String("expected-archive", "", "refuse a different resolved archive")
	watch := flags.Bool("watch-stdin", false, "forward desktop input and stop the launched process when stdin closes")
	describe := flags.Bool("describe", false, "show the package entry points without launching")
	config := flags.String("config", "", "operator-selected configuration file")
	allow := flags.String("allow", "", "comma-separated grants for this invocation")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}

		return err
	}

	name := flags.Arg(0)
	valid := flags.NArg() == 2 && *config != ""
	if *describe {
		valid = flags.NArg() == 1
	}

	if !valid || !packagecontract.ValidStandaloneName(name) {
		return fmt.Errorf("usage: package launch --config FILE --allow PERMISSIONS NAME ENTRY")
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	archive, err := infrastructure.FindLatestWorkflowTarball(cwd, name)
	if err != nil {
		return err
	}

	if archive == "" {
		return fmt.Errorf("no installed workflow archive for %q", name)
	}

	if *selected != "" {
		if err := verifySelectedArchive(name, archive, *selected); err != nil {
			return err
		}
	}

	if *describe {
		manifest, err := standaloneManifest(archive, name)
		if err != nil {
			return err
		}

		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"name":    name,
			"version": manifest.Version,
			"entries": manifest.Standalone.Entries,
		})
	}

	return launchStandalone(archive, name, flags.Arg(1), *config, strings.Split(*allow, ","), *watch)
}

// Recheck the archive selected by the desktop after resolving launcher precedence.
func verifySelectedArchive(name, archive, selected string) error {
	resolved, err := filepath.EvalSymlinks(archive)
	if err != nil {
		return err
	}

	expected, err := filepath.EvalSymlinks(selected)
	if err != nil {
		return err
	}

	if resolved != expected {
		return fmt.Errorf("another archive takes precedence for %q", name)
	}

	return nil
}

func standaloneManifest(archive, name string) (*domain.PackageManifest, error) {
	prefix := "workflows/" + name + "/"
	metadata, err := packagebuild.ReadFileFromTarGz(archive, prefix+infrastructure.PackageManifestFilename)
	if err != nil {
		return nil, err
	}

	var manifest domain.PackageManifest
	if err := yaml.Unmarshal(metadata, &manifest); err != nil {
		return nil, err
	}

	domain.NormalizePackageManifestYAMLAliases(&manifest)
	if err := domain.CheckPackageEngineVersion(manifest.Name, manifest.MinDockpipeVersion, engineversion.Current()); err != nil {
		return nil, err
	}

	if err := domain.ValidatePackageManifest(&manifest); err != nil {
		return nil, err
	}

	spec := manifest.Standalone
	if manifest.Name != name || spec == nil {
		return nil, fmt.Errorf("archive does not declare standalone package %q", name)
	}

	for key, entry := range spec.Entries {
		entry.Surface = entry.Surface.Resolved()
		spec.Entries[key] = entry
	}

	return &manifest, nil
}

func launchStandalone(archive string,
	name string,
	entryName string,
	config string,
	grants []string,
	watch bool) error {
	manifest, err := standaloneManifest(archive, name)
	if err != nil {
		return err
	}

	prefix := "workflows/" + name + "/"
	spec := manifest.Standalone
	entry, ok := spec.Entries[entryName]
	if !ok {
		return fmt.Errorf("unknown standalone entry %q", entryName)
	}

	for _, permission := range entry.Permissions {
		if !slices.Contains(grants, permission) {
			return fmt.Errorf("entry %q requires --allow %s", entryName, strings.Join(entry.Permissions, ","))
		}
	}

	absolute, err := filepath.Abs(config)
	if err != nil {
		return err
	}

	info, err := os.Stat(absolute)
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() {
		return fmt.Errorf("config must be a regular file")
	}

	binary, err := packagebuild.ReadFileFromTarGz(archive, prefix+spec.Executable)
	if err != nil {
		return err
	}

	if err := packagebuild.VerifyStandalone(bytes.NewReader(binary), spec.SHA256); err != nil {
		return err
	}

	directory, err := os.MkdirTemp("", "dockpipe-launch-*")
	if err != nil {
		return err
	}

	defer os.RemoveAll(directory)
	executable := filepath.Join(directory, filepath.Base(spec.Executable))
	if err := os.WriteFile(executable, binary, 0700); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	command := exec.CommandContext(ctx, executable, append(entry.Args, absolute)...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if watch {
		return runWatchedApplication(command, os.Stdin, cancel)
	}

	command.Stdin = os.Stdin

	return command.Run()
}

// Leave time to reap the application before the desktop kills the launcher after two seconds.
const applicationWriteTimeout = time.Second

// runWatchedApplication relays interactive requests while the desktop owns the
// session. EOF cancels the command even if the application is busy and no longer
// reading input. Wait reaps the child before the caller removes its executable.
// Only the one-shot CLI owns stdin. Never wait for a pending terminal read when
// the application exits first.
func runWatchedApplication(command *exec.Cmd, input io.Reader, cancel context.CancelFunc) error {
	writer, err := command.StdinPipe()
	if err != nil {
		return err
	}

	if err := command.Start(); err != nil {
		return err
	}

	go func() {
		defer cancel()
		relayApplicationInput(writer, input, cancel, applicationWriteTimeout)
	}()

	return command.Wait()
}

// Bound each write, not the lifetime of the session. A blocked write would
// otherwise prevent the relay from noticing that the desktop has closed stdin.
func relayApplicationInput(writer io.Writer, input io.Reader, cancel context.CancelFunc, writeTimeout time.Duration) {
	buffer := make([]byte, 32*1024)
	for {
		count, readErr := input.Read(buffer)
		if count > 0 {
			deadline := time.AfterFunc(writeTimeout, cancel)
			written, writeErr := writer.Write(buffer[:count])
			if !deadline.Stop() || writeErr != nil || written != count {
				return
			}
		}

		if readErr != nil {
			return
		}
	}
}
