package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func (g *Gateway) handler() http.Handler {
	// otelhttp extracts the W3C traceparent header (when present) and
	// starts a server span named after the request method+path. When
	// tracing is disabled the global provider is a no-op, so the
	// wrapper degenerates to a couple of cheap interface calls per
	// request.
	rest := otelhttp.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := g.mux.Handler(r)
		if pattern == "" && g.storage != nil {
			if g.storage.HandleXML(w, r) {
				return
			}
		}
		g.mux.ServeHTTP(w, r)
	}), "gcp-local",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + r.URL.Path
		}),
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("GCP_LOCAL_DEBUG") == "1" {
			fmt.Fprintf(os.Stderr, "REQ %s %s proto=%d ct=%q\n", r.Method, r.URL.String(), r.ProtoMajor, r.Header.Get("Content-Type"))
		}
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			// gRPC already has its own otelgrpc StatsHandler; let it run
			// without an extra otelhttp wrapper around the cleartext h2
			// frame so spans aren't double-counted.
			g.grpc.ServeHTTP(w, r)
			return
		}
		rest.ServeHTTP(w, r)
	})
}

func (g *Gateway) Run(ctx context.Context) error {
	addr := fmt.Sprintf(":%d", g.cfg.Port)
	srv := &http.Server{
		Addr:              addr,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if g.cfg.TLS.Enabled {
		// Real HTTP/2 over TLS. NextProtos must include "h2" so gRPC clients
		// keep working when they negotiate ALPN.
		srv.Handler = g.handler()
		srv.TLSConfig = &tls.Config{
			NextProtos: []string{"h2", "http/1.1"},
			MinVersion: tls.VersionTLS12,
		}
	} else {
		// Unencrypted HTTP/2 over a plain HTTP listener.
		srv.Handler = g.handler()
		srv.Protocols = new(http.Protocols)
		srv.Protocols.SetHTTP1(true)
		srv.Protocols.SetUnencryptedHTTP2(true)
	}

	errCh := make(chan error, 1)
	go func() {
		var err error
		if g.cfg.TLS.Enabled {
			err = srv.ListenAndServeTLS(g.cfg.TLS.CertFile, g.cfg.TLS.KeyFile)
		} else {
			err = srv.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		g.stopServices(shutdownCtx)
		return errors.Join(srv.Shutdown(shutdownCtx), g.store.Close())
	case err := <-errCh:
		return err
	}
}

// stopServices stops every service that owns background work. It runs
// on shutdown, before the HTTP server drains.
func (g *Gateway) stopServices(shutdownCtx context.Context) {
	if g.tasks != nil {
		g.tasks.Stop()
	}
	if g.pubsub != nil {
		g.pubsub.Stop()
	}
	if g.sched != nil {
		g.sched.Stop()
	}
	if g.mem != nil {
		g.mem.Stop(shutdownCtx)
	}
	if g.csql != nil {
		g.csql.Stop(shutdownCtx)
	}
	if g.bq != nil {
		_ = g.bq.Close()
	}
	if g.run != nil {
		g.run.Stop()
	}
	if g.funcs != nil {
		g.funcs.Stop()
	}
	if g.cb != nil {
		g.cb.Stop()
	}
	if g.wf != nil {
		g.wf.Stop()
	}
	stopGRPC(g.grpc, 3*time.Second)
}
