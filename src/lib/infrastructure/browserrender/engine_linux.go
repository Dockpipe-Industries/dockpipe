//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	startEngineTimeout = 15 * time.Second
	stopEngineTimeout  = 3 * time.Second
	rendererProxyPort  = 18418
)

const rendererLaunchScript = `
printf -v relay_port_hex '%04X' "$2"
"$1" "TCP4-LISTEN:$2,bind=127.0.0.1,reuseaddr,fork,max-children=$3" UNIX-CONNECT:/egress.sock 3<&- 4>&- &
relay_pid=$!
shift 3
for (( attempt = 0; attempt < 100; attempt++ )); do
    while read -r slot local_address remote_address state rest; do
        if [[ "$local_address" == "0100007F:$relay_port_hex" && "$state" == 0A ]]; then
            exec "$@"
        fi
    done </proc/net/tcp
    kill -0 "$relay_pid" || exit 1
    /usr/bin/sleep 0.02
done
exit 1
`

type chromiumLaunch struct {
	browser string
	bwrap   string
	relay   string
	width   int
	height  int
}

// StartEngine launches Chromium only inside the required Linux isolation
// boundary. The caller owns the returned engine and must close it.
func StartEngine(ctx context.Context, config EngineConfig, proxyDial ProxyDial) (Engine, error) {
	if proxyDial == nil {
		return nil, errors.New("isolated Chromium renderer requires an authorized egress dialer")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	launch, err := resolveChromiumLaunch(config)
	if err != nil {
		return nil, err
	}

	lifetime, cancel := context.WithCancel(context.Background())
	proxy, err := openRendererProxy(lifetime, proxyDial)
	if err != nil {
		cancel()
		return nil, err
	}

	stopProxy := func() {
		cancel()
		proxy.close()
	}
	diagnostics := &rendererDiagnostics{}
	control, process, err := launch.start(lifetime, proxy.socketPath, diagnostics)
	if err != nil {
		stopProxy()
		return nil, err
	}

	exited := make(chan struct{})
	go func() {
		_ = process.Wait()
		control.close()
		stopProxy()
		close(exited)
	}()

	engine := &chromiumEngine{
		control: control,
		width:   launch.width,
		height:  launch.height,
		active:  make(chan struct{}, 1),
		stop: func() error {
			stopProxy()

			select {
			case <-exited:
				return nil
			case <-time.After(stopEngineTimeout):
				return errors.New("timed out stopping isolated Chromium")
			}
		},
	}

	start, cancelStart := context.WithTimeout(ctx, startEngineTimeout)
	defer cancelStart()

	if err := engine.initialize(start); err != nil {
		closeErr := engine.Close()
		detail := diagnostics.string()
		if detail == "" {
			return nil, errors.Join(fmt.Errorf("initialize isolated Chromium: %w", err), closeErr)
		}

		return nil, errors.Join(fmt.Errorf("initialize isolated Chromium: %w (%s)", err, detail), closeErr)
	}

	return engine, nil
}

func resolveChromiumLaunch(config EngineConfig) (chromiumLaunch, error) {
	width, height, err := config.viewport()
	if err != nil {
		return chromiumLaunch{}, err
	}

	browser, err := requireRendererExecutable("Chromium", config.ChromiumPath)
	if err != nil {
		return chromiumLaunch{}, err
	}
	if !isSystemRendererPath(browser) && !rendererUnderInstallation(browser) {
		return chromiumLaunch{}, errors.New("install Chromium under /usr/bin, /usr/lib, /usr/lib64, /usr/libexec or a dedicated /opt or /usr/local/lib directory")
	}

	bwrap, err := requireRendererExecutable("bubblewrap", config.BubblewrapPath)
	if err != nil {
		return chromiumLaunch{}, err
	}

	relay, err := requireRendererExecutable("socat", config.SocatPath)
	if err != nil {
		return chromiumLaunch{}, err
	}

	return chromiumLaunch{browser: browser, bwrap: bwrap, relay: relay, width: width, height: height}, nil
}

func requireRendererExecutable(name, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s requires an absolute executable path", name)
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s executable: %w", name, err)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("inspect %s executable: %w", name, err)
	}

	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("%s path must identify an executable file", name)
	}

	return resolved, nil
}

func isSystemRendererPath(path string) bool {
	return strings.HasPrefix(path, "/usr/bin/") ||
		strings.HasPrefix(path, "/usr/lib/") ||
		strings.HasPrefix(path, "/usr/lib64/") ||
		strings.HasPrefix(path, "/usr/libexec/")
}

func rendererUnderInstallation(path string) bool {
	directory := filepath.Dir(path)
	return strings.HasPrefix(directory, "/opt/") || strings.HasPrefix(directory, "/usr/local/lib/")
}

func (launch chromiumLaunch) start(ctx context.Context, socketPath string, diagnostics *rendererDiagnostics) (*engineCDP, *exec.Cmd, error) {
	fromController, controllerWrite, err := os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("open Chromium control input: %w", err)
	}
	defer fromController.Close()

	controllerRead, toController, err := os.Pipe()
	if err != nil {
		_ = controllerWrite.Close()
		return nil, nil, fmt.Errorf("open Chromium control output: %w", err)
	}
	defer toController.Close()

	filter, err := rendererSeccompFile()
	if err != nil {
		_ = controllerWrite.Close()
		_ = controllerRead.Close()
		return nil, nil, fmt.Errorf("create Chromium socket filter: %w", err)
	}
	defer filter.Close()

	process := exec.CommandContext(ctx, launch.bwrap, launch.arguments(socketPath)...)
	process.Dir = "/"
	process.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	process.ExtraFiles = []*os.File{fromController, toController, filter}
	process.Stderr = diagnostics
	process.WaitDelay = stopEngineTimeout

	if err := process.Start(); err != nil {
		_ = controllerWrite.Close()
		_ = controllerRead.Close()
		return nil, nil, fmt.Errorf("launch isolated Chromium: %w", err)
	}

	return newEngineCDP(controllerWrite, controllerRead), process, nil
}

func (launch chromiumLaunch) arguments(socketPath string) []string {
	args := []string{
		"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts",
		"--die-with-parent", "--new-session", "--cap-drop", "ALL",
		"--clearenv", "--setenv", "PATH", "/usr/bin:/bin", "--setenv", "LANG", "C.UTF-8",
		"--setenv", "HOME", "/tmp/chromium-home", "--setenv", "XDG_RUNTIME_DIR", "/tmp/chromium-runtime",
		"--ro-bind", "/usr/bin", "/usr/bin", "--ro-bind", "/usr/lib", "/usr/lib",
		"--ro-bind", "/usr/share", "/usr/share", "--ro-bind-try", "/usr/lib64", "/usr/lib64",
		"--ro-bind-try", "/usr/libexec", "/usr/libexec",
		"--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache",
		"--ro-bind-try", "/etc/fonts", "/etc/fonts",
		"--ro-bind-try", "/etc/pki/ca-trust", "/etc/pki/ca-trust",
		"--ro-bind-try", "/etc/pki/tls/certs", "/etc/pki/tls/certs",
		"--ro-bind-try", "/etc/ssl/certs", "/etc/ssl/certs",
		"--dev", "/dev", "--tmpfs", "/dev/shm", "--proc", "/proc", "--tmpfs", "/tmp",
		"--perms", "0700", "--dir", "/tmp/chromium-home",
		"--perms", "0700", "--dir", "/tmp/chromium-runtime",
		"--ro-bind", socketPath, "/egress.sock",
		"--chdir", "/tmp/chromium-home", "--seccomp", "5",
	}
	if !isSystemRendererPath(launch.browser) {
		installation := filepath.Dir(launch.browser)
		args = append(args, "--ro-bind", installation, installation)
	}
	if !isSystemRendererPath(launch.relay) {
		args = append(args, "--ro-bind", launch.relay, launch.relay)
	}

	args = append(args,
		"--remount-ro", "/",
		"--", "/usr/bin/bash", "-c", rendererLaunchScript, "dockpipe-browser",
		launch.relay, strconv.Itoa(rendererProxyPort), strconv.Itoa(maxRendererProxyStreams), launch.browser,
		"--headless", "--remote-debugging-pipe", "--disable-setuid-sandbox", "--disable-gpu",
		"--user-data-dir=/tmp/chromium-profile", "--no-first-run", "--disable-extensions",
		"--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--disable-quic", "--no-default-browser-check",
		"--disk-cache-size=33554432", "--media-cache-size=33554432",
		"--proxy-server=http://127.0.0.1:"+strconv.Itoa(rendererProxyPort), "--proxy-bypass-list=<-loopback>",
		"--window-size="+strconv.Itoa(launch.width)+","+strconv.Itoa(launch.height),
		"about:blank",
	)

	return args
}

const (
	rendererDiagnosticsLimit  = 2048
	rendererDiagnosticsMarker = " [diagnostics truncated]"
)

// Startup diagnostics are bounded and kept local to engine startup.
type rendererDiagnostics struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

func (diagnostics *rendererDiagnostics) Write(data []byte) (int, error) {
	diagnostics.mu.Lock()
	defer diagnostics.mu.Unlock()

	remaining := min(len(data), rendererDiagnosticsLimit-len(diagnostics.data))
	diagnostics.data = append(diagnostics.data, data[:remaining]...)
	diagnostics.truncated = diagnostics.truncated || remaining < len(data)

	return len(data), nil
}

func (diagnostics *rendererDiagnostics) string() string {
	diagnostics.mu.Lock()
	defer diagnostics.mu.Unlock()

	detail := strings.Join(strings.Fields(string(diagnostics.data)), " ")
	if !diagnostics.truncated {
		return detail
	}

	limit := rendererDiagnosticsLimit - len(rendererDiagnosticsMarker)
	for len(detail) > limit {
		_, runeSize := utf8.DecodeLastRuneInString(detail)
		detail = detail[:len(detail)-runeSize]
	}

	return strings.TrimSpace(detail + rendererDiagnosticsMarker)
}
