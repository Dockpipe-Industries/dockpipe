// Package telemetry observes executions without owning their supervision.
package telemetry

import (
	"context"

	contract "dockpipe/src/lib/domain/telemetry"
)

const (
	Schema           = contract.Schema
	MaxExecutions    = contract.MaxExecutions
	MaxProcesses     = contract.MaxProcesses
	MaxSnapshotBytes = contract.MaxSnapshotBytes
)

type ProcessIdentity = contract.ProcessIdentity
type Process = contract.Process
type Resource = contract.Resource
type ContainerMetrics = contract.ContainerMetrics
type Execution = contract.Execution
type Snapshot = contract.Snapshot

// Collector implementations report unsupported or inaccessible data explicitly.
// Metrics are optional; nil is never converted into a measured zero.
type Collector interface {
	Inspect(context.Context, int) (Process, error)
	Discover(context.Context) ([]Process, bool, error)
}

func SameProcess(left, right ProcessIdentity) bool {
	return left.PID > 0 && left.PID == right.PID && left.StartToken != "" && left.StartToken == right.StartToken
}
