package workflow

import (
	"fmt"
	"regexp"
	"strings"
)

// TrustedExecutable selects an operator-provisioned binary and its independent
// digest. Args are literal OS arguments, never a shell program.
type TrustedExecutable struct {
	PathEnv   string   `yaml:"path_env"`
	SHA256Env string   `yaml:"sha256_env"`
	Args      []string `yaml:"args,omitempty"`
}

var executableBinding = regexp.MustCompile("^[A-Z_][A-Z0-9_]{0,127}$")

func validateTrustedExecutable(index int, step Step) error {
	spec := step.Executable
	if step.EffectiveHostBuiltin() != StepHostBuiltinTrustedExecutable {
		if spec != nil {
			return fmt.Errorf("step %d: executable requires host_builtin: trusted_executable", index+1)
		}
		return nil
	}

	if spec == nil || !executableBinding.MatchString(spec.PathEnv) || !executableBinding.MatchString(spec.SHA256Env) || spec.PathEnv == spec.SHA256Env {
		return fmt.Errorf("step %d: executable requires distinct path_env and sha256_env bindings", index+1)
	}
	if step.Cmd != "" || step.Command != "" || step.Shell != "" || step.Action != "" || step.Act != "" || step.Package != "" || step.WorkflowName != "" {
		return fmt.Errorf("step %d: trusted_executable must be the only host action", index+1)
	}
	if len(spec.Args) > 128 {
		return fmt.Errorf("step %d: maximum 128 executable arguments", index+1)
	}
	for _, value := range spec.Args {
		if len(value) > 4096 || strings.ContainsRune(value, 0) {
			return fmt.Errorf("step %d: invalid executable argument", index+1)
		}
	}
	return nil
}
