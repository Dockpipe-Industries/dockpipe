package remotecmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"

	remoteio "dockpipe/src/lib/infrastructure/remote"
)

// PAM environment items restrict accidental use of this adapter. They are
// not authentication evidence. Only the broker verifies the one-shot proof.
func validateUserPAM() error {
	if runtime.GOOS != "linux" || os.Getuid() <= 0 || os.Getuid() != os.Geteuid() ||
		os.Getgid() != os.Getegid() || os.Getenv("PAM_TYPE") != "auth" ||
		os.Getenv("PAM_SERVICE") != "dockpipe-user" || os.Getenv("PAM_RHOST") != "" {
		return errors.New("expected an unprivileged local dockpipe-user PAM request")
	}

	account, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || account.Username == "" || os.Getenv("PAM_USER") != account.Username {
		return errors.New("PAM account does not match the local user")
	}
	return nil
}

func reviewLocal(ctx context.Context) error {
	response, err := remoteio.CallSecurity(ctx, remoteio.SecurityRequest{Action: "local-review"})
	if err != nil {
		return err
	}

	review := response.Review
	if review == nil || review.Host == nil {
		return errors.New("no pending host authentication")
	}

	host := review.Host
	fmt.Fprintf(os.Stderr, "%s (PID %d) requests %s on %s. Expires %s.\n", host.Requester, host.PID, host.Permission, host.Host.Node, review.Expires.Local())
	fmt.Fprintln(os.Stderr, "Authenticate once on this device? Type approve or deny. Enter leaves the request pending.")
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() {
		return input.Err()
	}

	action := strings.TrimSpace(input.Text())
	if action != "approve" && action != "deny" {
		return errors.New("no decision sent")
	}

	_, err = remoteio.CallSecurity(ctx, remoteio.SecurityRequest{Action: "local-" + action, Digest: review.Digest()})
	return err
}
