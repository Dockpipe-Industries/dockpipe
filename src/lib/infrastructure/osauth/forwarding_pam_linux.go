package osauth

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"syscall"
	"time"
)

const forwardingPAMService = "dockpipe-forward"
const forwardingPAMClient = "/usr/bin/pamtester"

var errForwardingPAM = errors.New("forwarding requires the administrator-controlled dockpipe-forward PAM service and pamtester")

// Pin the service and client at trusted desktop startup. No device or IPC
// field chooses the account, executable, PAM stack or conversation.
func ForwardingPAM() (func(context.Context) error, error) {
	account, err := user.Current()
	if err != nil || account.Username == "" {
		return nil, errForwardingPAM
	}

	paths := []string{"/etc/pam.d/" + forwardingPAMService, forwardingPAMClient}
	pinned := make([]os.FileInfo, len(paths))
	for i, path := range paths {
		info, err := forwardingPAMFile(path)
		if err != nil {
			return nil, err
		}
		pinned[i] = info
	}

	current := func() bool {
		for i, path := range paths {
			info, err := forwardingPAMFile(path)
			if err != nil || !os.SameFile(pinned[i], info) || info.Size() != pinned[i].Size() ||
				!info.ModTime().Equal(pinned[i].ModTime()) {
				return false
			}
		}
		return true
	}

	return func(ctx context.Context) error {
		if !current() {
			return errForwardingPAM
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		command := exec.CommandContext(ctx, forwardingPAMClient, forwardingPAMService, account.Username, "authenticate", "acct_mgmt")
		command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		command.Dir = "/"
		if err := command.Run(); err != nil || ctx.Err() != nil || !current() {
			return errForwardingPAM
		}
		return nil
	}, nil
}

func forwardingPAMFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() == 0 {
		return nil, errForwardingPAM
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || path == forwardingPAMClient && info.Mode().Perm()&0111 == 0 {
		return nil, errForwardingPAM
	}
	return info, nil
}
