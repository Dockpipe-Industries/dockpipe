package workspacegit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Metadata is bounded to 2048 changes and the existing 8 MiB Git output limit.
// Content is hashed, never accumulated, with a 256 MiB aggregate read budget.
// This supports large changes without loading every diff into the UI at once.
func readWorkspaceGitSnapshot(ctx context.Context, workdir string) (*WorkspaceGitSnapshot, error) {
	grantedRoot, restricted := ctx.Value(grantedRepositoryRootKey{}).(os.FileInfo)
	location, locationErr := workspaceGitCommand(ctx, workdir, "rev-parse", "--show-toplevel", "--absolute-git-dir")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	root, gitDirectory, paired := strings.Cut(strings.TrimSuffix(string(location), "\n"), "\n")
	if locationErr != nil || !paired || root == "" || gitDirectory == "" || strings.Contains(gitDirectory, "\n") {
		// Git prints paths verbatim. A path can contain a newline on Unix, so an
		// ambiguous pair needs the original single-value reads.
		rootBytes, err := workspaceGitCommand(ctx, workdir, "rev-parse", "--show-toplevel")
		if err != nil {
			if restricted && ctx.Err() == nil {
				return nil, errors.Join(ErrGrantedRepositoryRoot, err)
			}
			return nil, err
		}
		root = strings.TrimSuffix(string(rootBytes), "\n")
		gitDirectory = ""
	}

	if restricted {
		// Git may discover an ancestor. Compare directory identity before reading
		// repository data, allowing equivalent Windows path spellings and worktrees.
		actualRoot, err := os.Stat(root)
		if err != nil || !os.SameFile(grantedRoot, actualRoot) {
			return nil, ErrGrantedRepositoryRoot
		}
	}

	// Resolve Git-directory overrides from the verified worktree root, as
	// before, if the caller supplied a different starting directory.
	absoluteWorkdir, err := filepath.Abs(workdir)
	if err != nil || filepath.Clean(filepath.FromSlash(root)) != absoluteWorkdir || gitDirectory == "" {
		directory, err := workspaceGitCommand(ctx, root, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return nil, err
		}
		gitDirectory = string(directory)
	}
	gitDirectory = strings.TrimSpace(gitDirectory)

	branch, head, err := readWorkspaceGitHead(ctx, root)
	if err != nil {
		return nil, err
	}

	// Both read-only queries can share the admitted repository.
	var status, index []byte
	var statusErr, indexErr error
	var reads sync.WaitGroup
	reads.Go(func() {
		status, statusErr = workspaceGitCommand(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--renames")
	})
	reads.Go(func() {
		index, indexErr = workspaceGitCommand(ctx, root, "ls-files", "--stage", "-z")
	})
	reads.Wait()
	if statusErr != nil {
		return nil, statusErr
	}
	if indexErr != nil {
		return nil, indexErr
	}

	entries := map[string]string{}
	for _, row := range bytes.Split(index, []byte{0}) {
		parts := bytes.SplitN(row, []byte{'\t'}, 2)
		if len(parts) == 2 {
			entries[string(parts[1])] += string(parts[0]) + "\n"
		}
	}
	result := &WorkspaceGitSnapshot{Root: root, Branch: branch, Head: head, Changes: []WorkspaceGitChange{}}
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%s\x00%s\x00%s", root, result.Branch, result.Head, status, index)
	remaining := int64(256 * 1024 * 1024)
	rows := bytes.Split(status, []byte{0})
	for row := 0; row < len(rows); row++ {
		entry := rows[row]
		if len(entry) == 0 {
			continue
		}
		if len(entry) < 4 || !utf8.Valid(entry) {
			return nil, errors.New("git returned an unsupported filename or status")
		}
		if len(result.Changes) >= 2048 {
			return nil, errors.New("git review exceeds 2048 changed files; narrow the change set first")
		}
		change := WorkspaceGitChange{Status: string(entry[:2]), Path: string(entry[3:])}
		if strings.ContainsAny(change.Status, "RC") {
			row++
			if row >= len(rows) || !utf8.Valid(rows[row]) {
				return nil, errors.New("invalid Git rename record")
			}
			change.OriginalPath = string(rows[row])
		}
		content, size, binary, err := workspaceGitContentIdentity(ctx, root, change.Path, &remaining)
		if err != nil {
			return nil, err
		}
		change.Bytes, change.Binary = size, binary
		revision := sha256.Sum256([]byte(result.Head + "\x00" + change.Path + "\x00" + change.OriginalPath + "\x00" + change.Status + "\x00" + entries[change.Path] + entries[change.OriginalPath] + content))
		change.Revision = hex.EncodeToString(revision[:])
		fmt.Fprintf(digest, "\x00%s", change.Revision)
		result.Changes = append(result.Changes, change)
		if change.Status == "??" && binary {
			result.Diff += fmt.Sprintf("Binary file: %d bytes, SHA256 %s\n", size, strings.Split(content, ":")[0])
		}
	}
	operation, operationIdentity, err := workspaceGitOperationState(ctx, root, gitDirectory, result.Changes)
	if err != nil {
		return nil, err
	}
	result.Operation = operation
	// Bind actions to the branches, remote tracking refs, tags and stash they
	// can use. Tool-private refs do not affect these actions; a malformed ref
	// in an unrelated namespace must not disable project Git status entirely.
	refs, err := workspaceGitCommand(ctx, root, "for-each-ref", "--format=%(objectname) %(refname)",
		"refs/heads/", "refs/remotes/", "refs/tags/", "refs/stash")
	if err != nil {
		return nil, err
	}

	// Git's stash list is empty without refs/stash. If the ref exists, keep
	// hashing the reflog so removing an older stash invalidates the snapshot.
	var stashes []byte
	if bytes.Contains(refs, []byte(" refs/stash\n")) {
		stashes, err = readWorkspaceGitStashIdentity(ctx, root)
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	fmt.Fprintf(digest, "\x00%s\x00%s\x00%s", operationIdentity, refs, stashes)
	result.Snapshot = hex.EncodeToString(digest.Sum(nil))
	return result, nil
}

func readWorkspaceGitHead(ctx context.Context, root string) (branch, head string, err error) {
	// Read the full object ID, symbolic reference and its loose abbreviation
	// together. Git's symbolic-ref --short uses the same loose abbreviation.
	output, err := workspaceGitCommand(ctx, root, "rev-parse", "--revs-only",
		"HEAD", "--symbolic-full-name", "HEAD", "--abbrev-ref=loose", "HEAD", "--")
	if err == nil {
		if branch, head, ok := parseWorkspaceGitHead(output); ok {
			return branch, head, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}

	// An unborn or unusual symbolic HEAD can resolve differently as a revision
	// name. Let the individual Git queries handle those states.
	branchBytes, err := workspaceGitCommand(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil && !workspaceGitMissingRef(err) {
		return "", "", err
	}
	headBytes, err := workspaceGitCommand(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil && !workspaceGitMissingRef(err) {
		return "", "", err
	}
	return strings.TrimSpace(string(branchBytes)), strings.TrimSpace(string(headBytes)), nil
}

func parseWorkspaceGitHead(output []byte) (branch, head string, ok bool) {
	fields := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	if len(fields) != 3 || (len(fields[0]) != 40 && len(fields[0]) != 64) {
		return "", "", false
	}
	if _, err := hex.DecodeString(fields[0]); err != nil {
		return "", "", false
	}

	head, ref, short := fields[0], fields[1], fields[2]
	if ref == "HEAD" && short == "HEAD" {
		return "", head, true
	}
	name, isBranch := strings.CutPrefix(ref, "refs/heads/")
	if !isBranch || name == "" || name == "HEAD" {
		return "", "", false
	}
	if short != name && short != "heads/"+name && short != ref {
		return "", "", false
	}
	return strings.TrimSpace(short), head, true
}

func readWorkspaceGitStashIdentity(ctx context.Context, root string) ([]byte, error) {
	const format = "--format=%H%x00%gd"
	// For an enumerated stash ref, walk the same reflog as git stash list.
	output, err := workspaceGitCommand(ctx, root, "log", format, "-g", "--first-parent", "refs/stash", "--")
	if err == nil || ctx.Err() != nil {
		return output, err
	}

	// The ref can disappear after enumeration. Let stash list handle that case.
	return workspaceGitCommand(ctx, root, "stash", "list", format)
}

func workspaceGitSafePath(root, path string) (string, error) {
	// Git reports slash-separated roots on Windows; filepath.Dir returns native
	// separators. Keep both sides of the parent walk in the same lexical form.
	root = filepath.Clean(filepath.FromSlash(root))
	if path == "" || strings.ContainsRune(path, '\x00') || !filepath.IsLocal(path) || filepath.Clean(path) != filepath.FromSlash(path) || path == ".." || strings.HasPrefix(path, "../") {
		return "", errors.New("invalid repository path")
	}
	absolute := filepath.Join(root, filepath.FromSlash(path))
	// Do not follow a repository-controlled parent symlink outside the checkout.
	for parent := filepath.Dir(absolute); parent != root; parent = filepath.Dir(parent) {
		if parent == filepath.Dir(parent) {
			return "", errors.New("path is outside the repository")
		}
		info, err := os.Lstat(parent)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("repository path crosses a symbolic link")
		}
	}
	return absolute, nil
}

func workspaceGitContentIdentity(ctx context.Context, root, path string, remaining *int64) (string, int64, bool, error) {
	absolute, err := workspaceGitSafePath(root, path)
	if err != nil {
		return "", 0, false, err
	}
	info, err := os.Lstat(absolute)
	if os.IsNotExist(err) {
		return "missing", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(absolute)
		sum := sha256.Sum256([]byte(target))
		return "symlink:" + hex.EncodeToString(sum[:]), int64(len(target)), false, err
	}
	if info.IsDir() {
		commit, err := workspaceGitCommand(ctx, absolute, "rev-parse", "--verify", "HEAD")
		if ctx.Err() != nil {
			return "", 0, false, ctx.Err()
		}
		if err != nil {
			return "directory", 0, false, nil
		}
		return "gitlink:" + string(commit), 0, false, nil
	}
	if !info.Mode().IsRegular() {
		return "", 0, false, fmt.Errorf("cannot review non-regular file %q", path)
	}
	file, err := os.Open(absolute)
	if err != nil {
		return "", 0, false, err
	}
	defer file.Close()
	hash := sha256.New()
	buffer := make([]byte, 32*1024)
	size := int64(0)
	binary := false
	for {
		if err := ctx.Err(); err != nil {
			return "", 0, false, err
		}
		n, readErr := file.Read(buffer)
		if int64(n) > *remaining {
			return "", 0, false, errors.New("git review exceeds the 256 MiB content-hashing budget")
		}
		*remaining -= int64(n)
		size += int64(n)
		hash.Write(buffer[:n])
		binary = binary || bytes.ContainsRune(buffer[:n], '\x00')
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, false, readErr
		}
	}
	return hex.EncodeToString(hash.Sum(nil)) + ":" + strconv.FormatUint(uint64(info.Mode()), 8), size, binary, nil
}
