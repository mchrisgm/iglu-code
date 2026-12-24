package release

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Serve serves hs over TLS, with the certificate in its TLSConfig, until ctx ends.
// down then shuts down hs and what the program serves beside it, in at most five
// seconds. Serve returns after that: the program ends then, and a program that
// replaced itself has to say so first.
func Serve(ctx context.Context, hs *http.Server, down func(ctx context.Context)) error {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		down(shut)
	}()
	if err := hs.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-closed // for the server stops at once, before the answers under way are out
	return nil
}
