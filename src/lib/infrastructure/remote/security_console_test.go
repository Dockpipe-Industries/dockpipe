package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestConsolePromptScope(t *testing.T) {
	for _, action := range []string{"unlock", "policy", "forward", "host-approval", "local-approve"} {
		request := SecurityRequest{Action: action}
		if !request.allowsConsolePrompt() {
			t.Errorf("missing console prompt for %s", action)
		}
	}

	approval := SecurityRequest{Action: "sign", Path: "/v1/batch-approve"}
	if !approval.allowsConsolePrompt() {
		t.Fatal("batch approval signature requires a console prompt")
	}

	for _, request := range []SecurityRequest{
		{Action: "sign"},
		{Action: "sign", Path: "/v1/batch-approve/"},
		{Action: "sign", Path: "/v1/batch-revoke"},
		{Action: "sign", Path: "/v1/submit"},
		{Action: "status", Path: "/v1/batch-approve"},
	} {
		if request.allowsConsolePrompt() {
			t.Errorf("unexpected prompt for %s %s", request.Action, request.Path)
		}
	}
}

func TestConsoleBridgeRequiresRegisteredServiceAndActiveDesktop(t *testing.T) {
	for _, test := range []struct {
		name                                      string
		service, desktop, active, registered, pid uint32
		allowed                                   bool
	}{
		{"SCM to console", 0, 3, 3, 450, 450, true},
		{"wrong broker", 0, 3, 3, 450, 451, false},
		{"missing broker", 0, 3, 3, 0, 0, false},
		{"background client", 0, 0, 0, 450, 450, false},
		{"desktop to another desktop", 2, 3, 3, 450, 450, false},
		{"inactive console", 0, 3, 5, 450, 450, false},
		{"console disconnected", 0, ^uint32(0), ^uint32(0), 450, 450, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if validConsolePair(test.service, test.desktop, test.active, test.registered, test.pid) != test.allowed {
				t.Fatal("unexpected cross-session IPC decision")
			}
		})
	}
}

func TestConsolePipeRequiresFreshSuccessfulPrompt(t *testing.T) {
	for _, test := range []string{"verified", "denied", "reflection", "truncated", "disconnect", "cancel"} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			server, helper := net.Pipe()
			defer server.Close()
			defer helper.Close()
			result := make(chan error, 1)
			go func() {
				defer helper.Close()
				switch test {
				case "reflection", "truncated":
					var challenge [32]byte
					if _, err := io.ReadFull(helper, challenge[:]); err != nil {
						result <- err
						return
					}
					n := len(challenge)
					if test == "truncated" {
						n--
					}
					_, err := helper.Write(challenge[:n])
					result <- err
				case "disconnect":
					result <- nil
				default:
					result <- confirmConsolePrompt(ctx, helper, func(promptCtx context.Context) error {
						switch test {
						case "denied":
							return errors.New("Hello cancelled")
						case "cancel":
							cancel()
							<-promptCtx.Done()
							return promptCtx.Err()
						}
						return nil
					})
				}
			}()
			err := verifyConsoleHelper(ctx, server)
			server.Close()
			helperErr := <-result
			if (err == nil) != (test == "verified") || (test == "verified" && helperErr != nil) {
				t.Fatalf("broker=%v helper=%v", err, helperErr)
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatal("exchange waited for timeout")
			}
		})
	}
}
