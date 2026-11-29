package remotecmd

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	remoteio "dockpipe/src/lib/infrastructure/remote"

	"golang.org/x/term"
)

func runBrokerBackup(command string, args []string, input *os.File, output, diagnostics io.Writer) error {
	restore := command == "backup-restore"
	flags := flag.NewFlagSet("remote "+command, flag.ContinueOnError)
	flags.SetOutput(diagnostics)

	var state, destination, archive string
	if restore {
		flags.StringVar(&archive, "input", "", "encrypted backup file to restore")
		flags.StringVar(&destination, "destination", "", "new local broker state directory")
	} else {
		flags.StringVar(&state, "state", "", "local broker state directory")
		flags.StringVar(&destination, "output", "", "new encrypted backup file")
	}
	passphraseStdin := flags.Bool("passphrase-stdin", false, "read one UTF-8 passphrase from a private stdin pipe")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("remote " + command + " accepts flags only")
	}
	if restore && (archive == "" || destination == "") {
		return errors.New("remote backup-restore requires --input and --destination")
	}
	if !restore && destination == "" {
		return errors.New("remote backup requires --output")
	}
	if !remoteio.BrokerBackupSupported() {
		return errors.New("local broker backup and restore are available on Linux and macOS")
	}

	var root string
	if !restore {
		var err error
		root, err = stateRoot(state)
		if err != nil {
			return err
		}
		if err := requireLocalBroker(root); err != nil {
			return err
		}
	}

	passphrase, err := brokerBackupPassphrase(input, diagnostics, *passphraseStdin, !restore)
	if err != nil {
		return err
	}
	defer clear(passphrase)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if restore {
		if err := remoteio.RestoreBrokerBackup(ctx, archive, destination, passphrase); err != nil {
			return err
		}
		_, err = fmt.Fprintf(output, "Restored local broker state to %q.\n", destination)
		return err
	}

	if err := remoteio.BackupBrokerState(ctx, root, destination, passphrase); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Saved encrypted local broker backup to %q.\n", destination)
	return err
}

func brokerBackupPassphrase(input *os.File, diagnostics io.Writer, stdin, confirm bool) ([]byte, error) {
	fd := int(input.Fd())
	terminal := term.IsTerminal(fd)
	if stdin {
		if terminal {
			return nil, errors.New("--passphrase-stdin requires a private non-terminal input")
		}
		return readBrokerBackupPassphrase(input)
	}
	if !terminal {
		return nil, errors.New("backup passphrase requires a terminal or --passphrase-stdin")
	}

	passphrase, err := promptBrokerBackupPassphrase(fd, diagnostics, "Backup passphrase (hidden): ")
	if err != nil || !confirm {
		return passphrase, err
	}
	repeated, err := promptBrokerBackupPassphrase(fd, diagnostics, "Confirm backup passphrase (hidden): ")
	defer clear(repeated)
	if err != nil || !bytes.Equal(passphrase, repeated) {
		clear(passphrase)
		if err != nil {
			return nil, err
		}
		return nil, errors.New("backup passphrases do not match")
	}
	return passphrase, nil
}

func readBrokerBackupPassphrase(input io.Reader) ([]byte, error) {
	// Permit optional LF or CRLF framing, with one extra byte to detect input
	// beyond the passphrase bound. The caller closes its side of the pipe.
	passphrase, err := io.ReadAll(io.LimitReader(input, remoteio.MaxBrokerBackupPassphraseBytes+3))
	if err != nil {
		clear(passphrase)
		return nil, errors.New("could not read the backup passphrase")
	}
	if line, hasNewline := bytes.CutSuffix(passphrase, []byte("\n")); hasNewline {
		passphrase, _ = bytes.CutSuffix(line, []byte("\r"))
	}
	if len(passphrase) > remoteio.MaxBrokerBackupPassphraseBytes || bytes.ContainsAny(passphrase, "\r\n\x00") {
		clear(passphrase)
		return nil, errors.New("--passphrase-stdin requires one passphrase of at most 1024 UTF-8 bytes")
	}
	return passphrase, nil
}

func promptBrokerBackupPassphrase(fd int, diagnostics io.Writer, prompt string) ([]byte, error) {
	if _, err := io.WriteString(diagnostics, prompt); err != nil {
		return nil, err
	}
	passphrase, err := term.ReadPassword(fd)
	fmt.Fprintln(diagnostics)
	if err != nil {
		clear(passphrase)
		return nil, errors.New("could not read the backup passphrase")
	}
	return passphrase, nil
}
