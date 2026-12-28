/*
Copyright (c) 2013-present Snowplow Analytics Ltd.
All rights reserved.
This software is made available by Snowplow Analytics, Ltd.,
under the terms of the Snowplow Limited Use License Agreement, Version 1.0
located at https://docs.snowplow.io/limited-use-license-1.0
BY INSTALLING, DOWNLOADING, ACCESSING, USING OR DISTRIBUTING ANY PORTION
OF THE SOFTWARE, YOU AGREE TO THE TERMS OF SUCH LICENSE AGREEMENT.
*/

package micro

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const igluCentralURL = "https://iglucentral.com"

type asset struct {
	body []byte
	etag string
}

func newAsset(body []byte) *asset {
	sum := sha256.Sum256(body)
	return &asset{body: body, etag: `"` + hex.EncodeToString(sum[:]) + `"`}
}

type feed struct {
	schemas    atomic.Pointer[catalog]
	published  catalog
	eventSpecs atomic.Pointer[asset]
	reached    atomic.Bool
	central    *igluCentral
	session    string
}

func newFeed(central *igluCentral) *feed {
	f := &feed{central: central, session: uuid.NewString()}
	f.schemas.Store(&catalog{})
	f.eventSpecs.Store(newAsset([]byte(`{"eventSpecs":[]}`)))
	return f
}

func (f *feed) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /schemas/{vendor}/{name}/{format}/{version}", f.serveSchema)
	mux.HandleFunc("GET /"+eventSpecsFile, f.serveEventSpecs)
	mux.HandleFunc("GET /alive", f.serveAlive)
	return mux
}

func (f *feed) exposed() http.Handler {
	return http.StripPrefix("/"+f.session, f.handler())
}

func (f *feed) serveSchema(w http.ResponseWriter, r *http.Request) {
	f.reached.Store(true)
	key := schemaKey{
		vendor:  r.PathValue("vendor"),
		name:    r.PathValue("name"),
		format:  r.PathValue("format"),
		version: r.PathValue("version"),
	}

	body, local := (*f.schemas.Load())[key]
	if local {
		writeJSON(w, body)
		return
	}
	body, published := f.published[key]
	if published {
		writeJSON(w, body)
		return
	}

	body, found, err := f.central.lookup(r.Context(), key)
	switch {
	case err != nil:
		slog.Warn("could not look up a schema in Iglu Central", "schema", key.uri(), "error", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
	case !found:
		slog.Debug("schema not found", "schema", key.uri())
		http.NotFound(w, r)
	default:
		writeJSON(w, body)
	}
}

func (f *feed) serveEventSpecs(w http.ResponseWriter, r *http.Request) {
	f.reached.Store(true)
	current := f.eventSpecs.Load()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", current.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(current.body))
}

func (f *feed) serveAlive(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

type centralEntry struct {
	body    []byte
	found   bool
	fetched time.Time
}

type igluCentral struct {
	baseURL string
	client  *http.Client
	mu      sync.Mutex
	cache   map[schemaKey]centralEntry
	missTTL time.Duration
}

func newIgluCentral(baseURL string) *igluCentral {
	return &igluCentral{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 10 * time.Second},
		cache:   map[schemaKey]centralEntry{},
		missTTL: time.Minute,
	}
}

func (c *igluCentral) lookup(ctx context.Context, key schemaKey) ([]byte, bool, error) {
	c.mu.Lock()
	entry, cached := c.cache[key]
	c.mu.Unlock()
	if cached && (entry.found || time.Since(entry.fetched) < c.missTTL) {
		return entry.body, entry.found, nil
	}

	entry, err := c.fetch(ctx, key)
	if err != nil {
		return nil, false, err
	}

	c.mu.Lock()
	c.cache[key] = entry
	c.mu.Unlock()
	return entry.body, entry.found, nil
}

func (c *igluCentral) fetch(ctx context.Context, key schemaKey) (centralEntry, error) {
	location := fmt.Sprintf("%s/schemas/%s/%s/%s/%s", c.baseURL,
		url.PathEscape(key.vendor), url.PathEscape(key.name), url.PathEscape(key.format), url.PathEscape(key.version))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return centralEntry{}, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return centralEntry{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return centralEntry{}, err
		}
		return centralEntry{body: body, found: true}, nil
	case http.StatusNotFound, http.StatusForbidden:
		return centralEntry{fetched: time.Now()}, nil
	default:
		return centralEntry{}, fmt.Errorf("unexpected status %s", resp.Status)
	}
}

type feedServer struct {
	url    string
	host   string
	port   string
	failed <-chan error
	close  func() error
}

func serveFeed(ctx context.Context, f *feed) (feedServer, error) {
	listener, err := listenForContainers(ctx)
	if err != nil {
		return feedServer{}, err
	}
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		return feedServer{}, err
	}

	server := &http.Server{Handler: f.exposed(), ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()

	return feedServer{
		url:    "http://" + net.JoinHostPort(hostAlias, port) + "/" + f.session,
		host:   host,
		port:   port,
		failed: failed,
		close:  server.Close,
	}, nil
}

func isSingleAddress(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && !ip.IsUnspecified()
}

func listenForContainers(ctx context.Context) (net.Listener, error) {
	config := net.ListenConfig{}
	if runtime.GOOS == "linux" {
		listener, err := listenOnBridge(ctx, config)
		if err == nil {
			return listener, nil
		}
		slog.Warn("could not listen on the Docker bridge address, using 127.0.0.1, which Micro reaches only with Docker Desktop", "error", err)
	}
	return config.Listen(ctx, "tcp", "127.0.0.1:0")
}

func listenOnBridge(ctx context.Context, config net.ListenConfig) (net.Listener, error) {
	gateway, err := docker(ctx, nil, "network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}")
	if err != nil {
		return nil, err
	}
	if !isSingleAddress(gateway) {
		return nil, fmt.Errorf("unexpected bridge gateway %q", gateway)
	}
	return config.Listen(ctx, "tcp", net.JoinHostPort(gateway, "0"))
}
