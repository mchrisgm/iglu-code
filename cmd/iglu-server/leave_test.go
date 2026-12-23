package main

import (
	"context"
	"testing"
	"time"
)

func TestAServerWaitsOnlyWhenOthersTakeOver(t *testing.T) {
	for _, others := range []bool{false, true} {
		asked, stop := context.WithCancel(t.Context())
		ctx, leaving := leave(asked, func() bool { return others }, 200*time.Millisecond)
		if leaving() || ctx.Err() != nil {
			t.Fatal("it leaves before anybody asked")
		}
		began := time.Now()
		stop()
		if !leaving() {
			t.Error("it does not say that it leaves")
		}
		<-ctx.Done()
		if waited := time.Since(began) >= 200*time.Millisecond; waited != others {
			t.Errorf("with others %v, it stopped after %s", others, time.Since(began))
		}
	}
}
