package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type previewBrowser struct {
	listener net.Listener
	server   *http.Server
	renderer string
}

func newPreviewBrowser() (*previewBrowser, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	var submissions atomic.Int64
	mux.HandleFunc("GET /{$}", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = writer.Write([]byte(`<!doctype html><html lang="en"><head><title>Dockpipe Browser preview</title></head>
<body><h1>Dockpipe Browser preview</h1><p>This page was served from the paired worker's private loopback.</p>
<a href="/details">Read the fixture details</a></body></html>`))
	})
	mux.HandleFunc("GET /details", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = writer.Write([]byte("The phone reached this document through the granted Dockpipe TCP relay.\n"))
	})
	mux.HandleFunc("GET /interactive", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.SetCookie(writer, &http.Cookie{
			Name: "preview", Value: "ready", Path: "/",
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		_, _ = writer.Write([]byte(`<!doctype html><html lang="en"><meta name="viewport" content="width=device-width">
<title>Dockpipe Browser interaction</title><h1>Dockpipe Browser interaction</h1>
<form action="/interactive" method="post"><label>Verification <input name="verification" required></label>
<button type="submit">Submit</button></form><p id="script-status">Loading script…</p>
<script src="/interactive.js"></script></html>`))
	})
	mux.HandleFunc("GET /interactive.js", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = writer.Write([]byte(`document.getElementById("script-status").textContent = "Script ran through Dockpipe";`))
	})
	mux.HandleFunc("POST /interactive", func(writer http.ResponseWriter, request *http.Request) {
		request.Body = http.MaxBytesReader(writer, request.Body, 512)
		cookie, err := request.Cookie("preview")
		if err != nil || cookie.Value != "ready" || request.ParseForm() != nil ||
			request.PostForm.Get("verification") != "dockpipe" || request.Header.Get("Proxy-Authorization") != "" {
			http.Error(writer, "form or cookie verification failed", http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		submissions.Add(1)
		_, _ = writer.Write([]byte("Dockpipe form and cookie verified.\n"))
	})
	mux.HandleFunc("GET /interactive/result", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintf(writer, "%d accepted form submissions\n", submissions.Load())
	})
	mux.HandleFunc("GET /redirect", func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "/details", http.StatusFound)
	})
	mux.HandleFunc("GET /denied-redirect", func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "http://127.0.0.1:1/", http.StatusFound)
	})
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8 << 10,
	}
	return &previewBrowser{listener: listener, server: server}, nil
}

func (browser *previewBrowser) address() string {
	return browser.listener.Addr().String()
}

func (browser *previewBrowser) grants() []string {
	grants := []string{browser.address()}
	if browser.renderer != "" {
		grants = append(grants, browser.renderer)
	}
	return grants
}

func (browser *previewBrowser) close() {
	_ = browser.server.Close()
	_ = browser.listener.Close()
}

func (browser *previewBrowser) start(ctx context.Context, client *remote.Client, workerKey string) {
	go func() {
		if err := browser.server.Serve(browser.listener); err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
			_, _ = fmt.Fprintln(os.Stderr, "The isolated Browser fixture stopped:", err)
		}
	}()
	go func() {
		<-ctx.Done()
		browser.close()
	}()
	go browser.publish(ctx, client, workerKey)
}

// This synthetic worker advertises only the disposable fixture. The production
// network worker independently checks host permission and OS session state.
func (browser *previewBrowser) publish(ctx context.Context, client *remote.Client, workerKey string) {
	permission := contract.NetworkPermissions{
		Schema: contract.NetworkVersion, Enabled: true, LoopbackDestination: browser.address(), BrowserRenderer: browser.renderer,
	}
	fingerprint := remoteidentity.Fingerprint(workerKey)
	catalog := contract.NetworkCatalog{
		Schema: contract.NetworkVersion, Enabled: true, BrowserRenderer: browser.renderer,
		Target: contract.FeatureTarget{
			Node: previewWorkerName, Fingerprint: fingerprint, Generation: remote.Hash(fingerprint + browser.address()),
		},
	}
	if catalog.Validate() != nil || permission.Validate() != nil {
		return
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	slots := make(chan struct{}, contract.MaxNetworkNodeStreams)
	for {
		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		var tickets []contract.NetworkTicket
		err := client.Call(call, "/v1/network-worker", catalog, &tickets)
		cancel()
		if err == nil && len(tickets) <= contract.MaxNetworkNodeStreams {
			for _, ticket := range tickets {
				if ticket.Request.Target != catalog.Target || !permission.AllowsDestination(ticket.Request.Address) {
					continue
				}
				select {
				case slots <- struct{}{}:
					go func(ticket contract.NetworkTicket) {
						defer func() { <-slots }()
						_ = client.ServeNetworkTCP(ctx, ticket, permission)
					}(ticket)
				default:
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
