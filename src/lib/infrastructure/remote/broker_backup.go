package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"unicode/utf8"

	"dockpipe/src/lib/infrastructure"
)

const (
	MinBrokerBackupPassphraseCharacters = 12
	MaxBrokerBackupPassphraseBytes      = 1024
)

func validateBrokerBackupPassphrase(passphrase []byte) error {
	if len(passphrase) > MaxBrokerBackupPassphraseBytes || !utf8.Valid(passphrase) ||
		utf8.RuneCount(passphrase) < MinBrokerBackupPassphraseCharacters || bytes.ContainsAny(passphrase, "\r\n\x00") {
		return errors.New("backup passphrase must have at least 12 characters, at most 1024 UTF-8 bytes, and contain no line breaks or NUL")
	}
	return nil
}

// BrokerBackupSupported reports the local broker platforms that provide the
// exclusive publication and state locking operations used by backup.
func BrokerBackupSupported() bool {
	return runtime.GOOS == "linux" || runtime.GOOS == "darwin"
}

var errBrokerBackupPlatform = errors.New("local broker backup and restore are available on Linux and macOS")

// BackupBrokerState captures broker-owned durability while the broker and edge
// setup are stopped. The archive is published privately and never overwrites.
func BackupBrokerState(ctx context.Context, source, destination string, passphrase []byte) error {
	if !BrokerBackupSupported() {
		return errBrokerBackupPlatform
	}
	if err := validateBrokerBackupPassphrase(passphrase); err != nil {
		return err
	}
	if source == "" {
		return errors.New("a local broker state directory is required")
	}
	if err := infrastructure.ValidatePrivatePath(source, true); err != nil {
		return fmt.Errorf("open local broker state: %w", err)
	}

	parent, name, err := openBrokerBackupDestination(destination)
	if err != nil {
		return err
	}
	defer parent.Close()

	if err := validateBrokerBackupOutsideState(parent, source); err != nil {
		return err
	}

	plaintext, err := snapshotStoppedBroker(ctx, source)
	if err != nil {
		return err
	}
	defer clear(plaintext)

	members, err := decodeBrokerBackup(plaintext)
	if err != nil {
		return err
	}
	if err := validateBrokerBackupMembers(members); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	header, encrypted, err := sealBrokerBackup(plaintext, passphrase)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	temporary := ".dockpipe-backup-" + rand.Text()
	file, err := parent.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer parent.Remove(temporary)

	err = errors.Join(writeBrokerBackupFile(file, header, encrypted), file.Close())
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := publishBrokerBackup(parent, temporary, name); err != nil {
		return fmt.Errorf("publish new backup file: %w", err)
	}
	return syncBrokerBackupPublication(parent, name)
}

func validateBrokerBackupOutsideState(parent *os.Root, source string) error {
	state, err := os.Stat(source)
	if err != nil {
		return err
	}
	directory, err := filepath.EvalSymlinks(parent.Name())
	if err != nil {
		return err
	}

	for {
		info, err := os.Stat(directory)
		if err != nil {
			return err
		}
		if os.SameFile(info, state) {
			return errors.New("save the backup outside the local broker state directory")
		}

		ancestor := filepath.Dir(directory)
		if ancestor == directory {
			return nil
		}
		directory = ancestor
	}
}

func snapshotStoppedBroker(ctx context.Context, source string) ([]byte, error) {
	setupUnlock, err := Lock(filepath.Join(source, "setup.lock"))
	if err != nil {
		return nil, fmt.Errorf("finish remote setup before exporting a backup: %w", err)
	}
	defer setupUnlock()

	brokerUnlock, err := Lock(filepath.Join(source, "broker.lock"))
	if err != nil {
		return nil, fmt.Errorf("stop the local broker before exporting a backup: %w", err)
	}
	defer brokerUnlock()

	return collectBrokerBackup(ctx, source)
}

// RestoreBrokerBackup authenticates and validates the archive before staging
// private state, then publishes it to a previously nonexistent directory.
func RestoreBrokerBackup(ctx context.Context, source, destination string, passphrase []byte) (resultErr error) {
	if !BrokerBackupSupported() {
		return errBrokerBackupPlatform
	}
	if err := validateBrokerBackupPassphrase(passphrase); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	parent, name, err := openBrokerBackupDestination(destination)
	if err != nil {
		return err
	}
	defer parent.Close()

	archive, err := readBrokerBackupArchive(ctx, source)
	if err != nil {
		return err
	}
	defer clear(archive)

	if err := ctx.Err(); err != nil {
		return err
	}
	plaintext, err := openBrokerBackup(archive, passphrase)
	if err != nil {
		return err
	}
	members, err := decodeBrokerBackup(plaintext)
	if err != nil {
		return err
	}
	if err := validateBrokerBackupMembers(members); err != nil {
		return err
	}

	temporary := ".dockpipe-restore-" + rand.Text()
	if err := parent.Mkdir(temporary, 0o700); err != nil {
		return err
	}
	published := false
	defer func() {
		if published {
			return
		}
		if err := parent.RemoveAll(temporary); err != nil {
			path := filepath.Join(parent.Name(), temporary)
			resultErr = errors.Join(resultErr, fmt.Errorf("could not remove private restore staging directory %q: %w", path, err))
		}
	}()

	staging, err := parent.OpenRoot(temporary)
	if err != nil {
		return err
	}
	defer staging.Close()

	if err := stageBrokerBackup(ctx, staging, members); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := publishBrokerBackup(parent, temporary, name); err != nil {
		return fmt.Errorf("publish new restored broker directory: %w", err)
	}
	published = true
	return syncBrokerBackupPublication(parent, name)
}

func openBrokerBackupDestination(destination string) (*os.Root, string, error) {
	target, err := filepath.Abs(destination)
	if err != nil {
		return nil, "", err
	}
	name := filepath.Base(target)
	if destination == "" || !filepath.IsLocal(name) {
		return nil, "", errors.New("backup destination must name a new file or directory")
	}
	parent, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return nil, "", fmt.Errorf("open backup destination parent: %w", err)
	}

	_, err = parent.Lstat(name)
	if !errors.Is(err, os.ErrNotExist) {
		closeErr := parent.Close()
		if err == nil {
			err = os.ErrExist
		}
		return nil, "", fmt.Errorf("backup destination must be new: %w", errors.Join(err, closeErr))
	}
	return parent, name, nil
}

func readBrokerBackupArchive(ctx context.Context, filename string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	file, err := openBrokerBackupInput(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < int64(brokerBackupHeader+brokerBackupTagSize) || info.Size() > int64(maxBrokerBackupBytes) {
		return nil, errors.New("broker backup input must be a bounded regular backup file")
	}

	// Allocate only after verifying the maximum, and reject files that change
	// size between stat and the complete authenticated read.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	archive := make([]byte, int(info.Size()))
	for offset := 0; offset < len(archive); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(offset+64<<10, len(archive))
		if _, err := io.ReadFull(file, archive[offset:end]); err != nil {
			return nil, err
		}
		offset = end
	}
	var extra [1]byte
	if _, err := io.ReadFull(file, extra[:]); err != io.EOF {
		return nil, errors.New("broker backup input changed while being read")
	}
	return archive, nil
}

func writeBrokerBackupFile(file *os.File, contents ...[]byte) error {
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	for _, content := range contents {
		if _, err := file.Write(content); err != nil {
			return err
		}
	}
	return file.Sync()
}

func stageBrokerBackup(ctx context.Context, staging *os.Root, members []brokerBackupMember) error {
	directories := map[string]bool{}
	for _, member := range members {
		if err := ctx.Err(); err != nil {
			return err
		}

		name := filepath.FromSlash(member.name)
		directory := filepath.Dir(name)
		if directory != "." && !directories[directory] {
			if err := staging.Mkdir(directory, 0o700); err != nil {
				return err
			}
			directories[directory] = true
		}

		file, err := staging.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		// Exact duplicate names were rejected when decoding. The empty private
		// staging directory may still alias distinct names on this filesystem.
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("backup member %q collides with another name on this filesystem; restore to a case-sensitive destination: %w", member.name, err)
		}
		if err != nil {
			return err
		}
		if err := errors.Join(writeBrokerBackupFile(file, member.data), file.Close()); err != nil {
			return err
		}
	}

	for directory := range directories {
		if err := syncBrokerBackupDirectory(staging, directory); err != nil {
			return err
		}
	}
	return syncBrokerBackupDirectory(staging, ".")
}

func publishBrokerBackup(parent *os.Root, source, destination string) error {
	directory, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()

	return publishBrokerBackupPath(directory, source, destination)
}

func syncBrokerBackupDirectory(root *os.Root, name string) error {
	directory, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func syncBrokerBackupPublication(parent *os.Root, name string) error {
	if err := syncBrokerBackupDirectory(parent, "."); err != nil {
		destination := filepath.Join(parent.Name(), name)
		return fmt.Errorf("published %q but could not synchronize its parent directory; inspect the destination before retrying: %w", destination, err)
	}
	return nil
}
