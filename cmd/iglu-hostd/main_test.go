package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestIgluHostdListensOnlyOnAnAddressItIsGiven(t *testing.T) {
	for _, listen := range []string{"", ":8790", "0.0.0.0:8790", "[::]:8790", "pve1:8790"} {
		err := run(context.Background(), []string{"-listen", listen}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "-listen") {
			t.Errorf("-listen %q: %v", listen, err)
		}
	}
}
