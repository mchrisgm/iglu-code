// Command iglu-server is the Iglu control plane: the API, the UI, the
// workspace proxy and the background workers (spec §2).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// mainAddr is the main origin's listener (spec §2, "Listeners and ports").
const mainAddr = ":8787"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Spec §2 puts the main origin on the LAN, behind the firm's TLS reverse proxy.
	ln, err := net.Listen("tcp", mainAddr) //nolint:gosec // G102: see above
	if err == nil {
		slog.Info("listening", "addr", ln.Addr().String())
		err = serve(ctx, ln)
	}
	if err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// serve runs the main-origin HTTP server on ln until ctx is cancelled, then
// shuts it down gracefully. It returns nil on a clean shutdown.
func serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           http.NewServeMux(), // routes arrive with their features
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
