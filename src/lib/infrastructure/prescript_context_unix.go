//go:build !windows

package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	ownedprocess "dockpipe/src/lib/infrastructure/process"
)

func hostExecutionSignalContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}

func runContextHostScriptProcess(ctx context.Context, path string, command *exec.Cmd, env []string) error {
	return runHostScriptProcessObserved(path, command, env, runHostScriptWithContextSignals, func(actual *exec.Cmd) error {
		return actual.Cancel()
	}, false, ctx.Err)
}

// Cancellation becomes a signal request consumed by the existing waiter. Only
// that waiter may signal a held Linux group; exec's watcher never signals an
// unprotected numeric group ID after the root may have been reaped.
func runHostScriptWithContextSignals(command *exec.Cmd, observer ownedprocess.HostStartedObserver) error {
	return runHostScriptWithContextSignalsUsing(command, observer, waitContextHostScriptSignals)
}

// A private Linux group retains its leader through captured EOF. Other host
// topologies preserve normal execution, but cancellation aborts private readers
// and reports that descendant/output closure could not be established.
func runContextCapturedHostScriptProcess(ctx context.Context, path string, command *exec.Cmd, env []string, streams hostScriptProcessIO) error {
	run := func(actual *exec.Cmd, observer ownedprocess.HostStartedObserver, joinOutput, abortOutput func()) error {
		privateGroup := sourceHostUsesPrivateGroup(actual)
		wait := waitContextHostScriptSignals
		if privateGroup {
			wait = func(command *exec.Cmd, signals <-chan os.Signal) error {
				return waitContextSourceHostScriptSignals(command, signals, joinOutput, abortOutput)
			}
		}

		stop := make(chan struct{})
		joined := make(chan struct{})
		go func() {
			defer close(joined)
			select {
			case <-ctx.Done():
				if privateGroup {
					// Give the signaled group a bounded interval to close its
					// streams before aborting readers held by other processes.
					timer := time.NewTimer(time.Second)
					defer timer.Stop()
					select {
					case <-stop:
						return
					case <-timer.C:
					}
				}
				abortOutput()
			case <-stop:
			}
		}()
		outcome := runHostScriptWithContextSignalsUsing(actual, observer, wait)
		close(stop)
		<-joined
		if !privateGroup && ctx.Err() != nil {
			return errors.Join(outcome, fmt.Errorf("source cancellation did not establish descendant/output closure for this host topology"))
		}

		return outcome
	}
	return runHostScriptProcessObservedOutput(path, command, env, run, func(actual *exec.Cmd) error {
		return actual.Cancel()
	}, true, ctx.Err, streams)
}

func runHostScriptWithContextSignalsUsing(command *exec.Cmd, observer ownedprocess.HostStartedObserver, wait func(*exec.Cmd, <-chan os.Signal) error) error {
	cancellation := make(chan struct{})
	requestCancellation := sync.OnceFunc(func() { close(cancellation) })
	command.Cancel = func() error {
		requestCancellation()
		return nil
	}

	received := make(chan os.Signal, 8)
	signal.Notify(received, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGQUIT)
	defer signal.Stop(received)
	forward := make(chan os.Signal, 8)
	stop := make(chan struct{})
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		cancelled := cancellation
		for {
			var next os.Signal
			select {
			case <-stop:
				return
			case next = <-received:
			case <-cancelled:
				next = syscall.SIGKILL
				cancelled = nil
			}

			select {
			case forward <- next:
			case <-stop:
				return
			}
		}
	}()
	defer func() {
		close(stop)
		<-joined
	}()

	if err := command.Start(); err != nil {
		return errors.Join(err, observer(command)(err))
	}
	finish := observer(command)
	err := wait(command, forward)
	return errors.Join(err, finish(err))
}
