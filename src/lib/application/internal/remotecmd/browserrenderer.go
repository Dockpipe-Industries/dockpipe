package remotecmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/browserrender"
)

func runBrowserHost(args []string) error {
	flags := flag.NewFlagSet("remote browser-host", flag.ContinueOnError)
	listen := flags.String("listen", "127.0.0.1:47630", "IPv4 loopback address advertised by the paired Dockpipe worker")
	browser := flags.String("chromium", "", "absolute path to the administrator-installed Chromium executable")
	isolator := flags.String("bubblewrap", "/usr/bin/bwrap", "absolute path to bubblewrap")
	socketBridge := flags.String("socat", "/usr/bin/socat", "absolute path to socat")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected browser host arguments")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config := browserrender.EngineConfig{ChromiumPath: *browser, BubblewrapPath: *isolator, SocatPath: *socketBridge, Width: 960, Height: 600}
	return serveBrowserHost(ctx, *listen, config)
}

func serveBrowserHost(ctx context.Context, listen string, config browserrender.EngineConfig) error {
	if !contract.ValidBrowserRenderer(listen) {
		return errors.New("browser host must use a dedicated 127.0.0.1 port")
	}

	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	probe, err := browserrender.StartEngine(check, config, func(context.Context) (net.Conn, error) {
		return nil, errors.New("browser startup check has no browsing grant")
	})
	if err != nil {
		cancel()
		return fmt.Errorf("browser isolation check failed: %w", err)
	}
	err = probe.Close()
	cancel()
	if err != nil {
		return fmt.Errorf("browser isolation cleanup failed: %w", err)
	}

	listener, err := net.Listen("tcp4", listen)
	if err != nil {
		return err
	}
	return browserrender.ServeRenderer(ctx, listener, config.Width, config.Height, func(session context.Context, dial browserrender.ProxyDial, width, height int) (browserrender.Engine, error) {
		viewport := config
		viewport.Width, viewport.Height = width, height
		return browserrender.StartEngine(session, viewport, dial)
	})
}
