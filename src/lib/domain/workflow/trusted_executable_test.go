package workflow

import "testing"

func TestTrustedExecutableShape(t *testing.T) {
	spec := TrustedExecutable{PathEnv: "BIN", SHA256Env: "PIN", Args: []string{"literal $HOME"}}
	valid := Step{Kind: "host", HostBuiltin: "trusted_executable", Executable: &spec}
	if err := ValidateStepHostBuiltin(0, valid); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Step){
		"missing":       func(step *Step) { step.Executable = nil },
		"wrong builtin": func(step *Step) { step.HostBuiltin = "compose_up" },
		"command":       func(step *Step) { step.Command = "echo" },
		"shell":         func(step *Step) { step.Shell = "bash" },
		"script":        func(step *Step) { step.PreScript = "script" },
		"container":     func(step *Step) { step.Kind = "container" },
		"same binding":  func(step *Step) { step.Executable.SHA256Env = "BIN" },
		"invalid env":   func(step *Step) { step.Executable.PathEnv = "$TOOL" },
		"nul":           func(step *Step) { step.Executable.Args = []string{"bad\x00arg"} },
	} {
		step := valid
		copySpec := spec
		step.Executable = &copySpec
		change(&step)
		if err := ValidateStepHostBuiltin(0, step); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
