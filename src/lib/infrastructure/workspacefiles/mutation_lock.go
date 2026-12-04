package workspacefiles

import (
	"runtime"
	"strings"
	"sync"
)

type workspaceMutationLock struct {
	mutex sync.Mutex
	users int
}

var workspaceMutations = struct {
	sync.Mutex
	roots map[string]*workspaceMutationLock
}{roots: make(map[string]*workspaceMutationLock)}

// Serialize requests to the same root across all workspace file service
// instances in this process, so revision checks precede just one mutation.
func lockWorkspaceMutation(root string) func() {
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	workspaceMutations.Lock()
	lock := workspaceMutations.roots[root]
	if lock == nil {
		lock = &workspaceMutationLock{}
		workspaceMutations.roots[root] = lock
	}
	lock.users++
	workspaceMutations.Unlock()

	lock.mutex.Lock()
	return func() {
		lock.mutex.Unlock()
		workspaceMutations.Lock()
		lock.users--
		if lock.users == 0 {
			delete(workspaceMutations.roots, root)
		}
		workspaceMutations.Unlock()
	}
}
