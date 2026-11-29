package main

/* */
import "C"

import (
	"context"
	"errors"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/browserrender"
)

type renderedBrowser struct {
	operation uint64
	session   *network.Session
	renderer  *browserrender.Session
}

//export DockpipeMobileCloseRenderedBrowser
func DockpipeMobileCloseRenderedBrowser() {
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	closeRenderedBrowser()
}

func closeRenderedBrowser() {
	if current := mobileBrowser.rendered; current != nil {
		current.renderer.Close()
		mobileBrowser.rendered = nil
	}
}

func startRenderedBrowser(operation *browserOperation, session *network.Session, request browserIntent) (browserResult, error) {
	renderer, err := session.OpenRenderedBrowser(operation.context, request.Target, request.Width, request.Height)
	if err != nil {
		return browserResult{}, err
	}
	stop := context.AfterFunc(operation.context, renderer.Close)
	capabilities, err := renderer.Run(operation.context, browserrender.Command{Kind: "adaptive"})
	if err != nil {
		stop()
		renderer.Close()
		return browserResult{}, err
	}

	view, err := renderer.Run(operation.context, browserrender.Command{Kind: "navigate", Address: request.URL})
	detached := stop()
	if err != nil || !detached || !view.Ready {
		renderer.Close()
		if view.Message != "" {
			return browserResult{}, errors.New(view.Message)
		}
		return browserResult{}, errors.New("the paired browser renderer could not open the page")
	}
	view.Adaptive = capabilities.Adaptive

	connection.Lock()
	defer connection.Unlock()
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	if connection.session != session || mobileBrowser.current != operation || operation.context.Err() != nil {
		renderer.Close()
		return browserResult{}, errors.New("browser session changed while connecting")
	}
	closeRenderedBrowser()
	mobileBrowser.rendered = &renderedBrowser{operation: operation.id, session: session, renderer: renderer}
	return browserResult{Render: &view}, nil
}

func runRenderedBrowser(ctx context.Context, session *network.Session, command browserrender.Command) (browserResult, error) {
	mobileBrowser.Lock()
	active := mobileBrowser.rendered
	mobileBrowser.Unlock()
	if active == nil || active.session != session {
		return browserResult{}, errors.New("the remote browser session has ended")
	}
	view, err := active.renderer.Run(ctx, command)
	if err != nil {
		return browserResult{}, errors.New("the remote browser session ended. Open the page again")
	}
	return browserResult{Render: &view}, nil
}
