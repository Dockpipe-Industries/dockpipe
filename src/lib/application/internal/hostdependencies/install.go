package hostdependencies

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"dockpipe/src/lib/application/internal/operationids"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
)

func (service Service) installMissing(missing []missingHostDependency, approveSystemChanges bool) error {
	installed := false
	for _, missingDep := range missing {
		dep := missingDep.Dep
		// One approved installer can supply several commands.
		if installed && !isWindowsRequirement(dep) {
			if _, err := service.lookupDependency(missingDep, hostDependencyCommand(dep)); err == nil {
				continue
			}
		}

		installCmd := InstallCommandForCurrentPlatform(dep)
		if strings.TrimSpace(installCmd) == "" {
			logDependencyResult("dependency.host.install", infrastructure.OperationStatusDone, operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
				"platform":    CurrentPlatform(),
				"result":      "skip",
				"skip_reason": "no_installer",
			}), "")
			if isWindowsRequirement(dep) {
				return missingHostDependenciesError([]missingHostDependency{missingDep})
			}
			continue
		}
		if !PlatformsSupportCurrent(missingDep.Platforms) {
			logDependencyResult("dependency.host.install", infrastructure.OperationStatusDone, operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
				"platform":    CurrentPlatform(),
				"result":      "skip",
				"skip_reason": "unsupported_platform",
			}), "")
			continue
		}
		approved, err := service.approveInstall(dep, installCmd, approveSystemChanges)
		if err != nil {
			return err
		}
		if !approved {
			if isWindowsRequirement(dep) {
				return missingHostDependenciesError([]missingHostDependency{missingDep})
			}
			continue
		}
		ids := operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
			"platform": CurrentPlatform(),
		})
		// The installer inherits the terminal and may prompt without a trailing newline.
		// Background progress output would obscure those prompts, including passwords.
		err = infrastructure.RunOperationWithOptions(os.Stderr, "dependency.host.install", "Installing host dependency…", ids, infrastructure.OperationOptions{Spinner: false}, func() error {
			fmt.Fprintln(os.Stderr, "[dockpipe] Running dependency installer. Follow its prompts below; password input may be hidden.")
			if err := service.adapters.RunInstaller(installCmd); err != nil {
				ids["result"] = "failed"
				return err
			}
			ids["result"] = "installed"
			return nil
		})
		if err != nil {
			return fmt.Errorf("install dependency %s: %w", hostDependencyID(dep), err)
		}
		installed = true

		if isWindowsRequirement(dep) {
			if _, err := service.lookupDependency(missingDep, hostDependencyCommand(dep)); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("required Windows feature %s is still unavailable; restart Windows if requested by setup, then rerun", hostDependencyCommand(dep))
				}
				return err
			}
		}
	}
	return nil
}

func (service Service) approveInstall(dep domain.HostDependency, installCmd string, approveSystemChanges bool) (bool, error) {
	if approveSystemChanges {
		logDependencyResult("dependency.host.approval", infrastructure.OperationStatusDone, operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
			"approval":        "approved",
			"approval_source": "flag",
			"platform":        CurrentPlatform(),
		}), "")
		return true, nil
	}
	if envBool(os.Getenv("DOCKPIPE_APPROVE_PROMPTS")) {
		logDependencyResult("dependency.host.approval", infrastructure.OperationStatusDone, operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
			"approval":        "approved",
			"approval_source": "env",
			"platform":        CurrentPlatform(),
		}), "")
		return true, nil
	}
	if !service.adapters.TerminalAvailable() {
		logDependencyResult("dependency.host.approval", infrastructure.OperationStatusDone, operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
			"approval":        "declined",
			"approval_source": "non_interactive",
			"platform":        CurrentPlatform(),
		}), "")
		return false, nil
	}
	fmt.Fprintf(os.Stderr, "[dockpipe] Missing dependency %s (%s).\n", hostDependencyID(dep), hostDependencyCommand(dep))
	fmt.Fprintf(os.Stderr, "[dockpipe] Installer from workflow/package metadata:\n  %s\n", installCmd)
	fmt.Fprintf(os.Stderr, "Run this installer now? [y/N]: ")
	br := bufio.NewReader(os.Stdin)
	line, _ := br.ReadString('\n')
	line = strings.TrimSpace(strings.ToLower(line))
	approved := line == "y" || line == "yes"
	approval := "declined"
	if approved {
		approval = "approved"
	}
	logDependencyResult("dependency.host.approval", infrastructure.OperationStatusDone, operationids.Merge(hostDependencyResultIDs(dep), map[string]string{
		"approval":        approval,
		"approval_source": "prompt",
		"platform":        CurrentPlatform(),
	}), "")
	return approved, nil
}

func envBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
