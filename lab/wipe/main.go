//go:build windows

// It overwrites the free space as the agent does.
package main

import (
	"context"
	"log"

	"github.com/mchrisgm/iglu-code/internal/agent"
)

func main() {
	if err := (&agent.System{}).Overwrite(context.Background()); err != nil {
		log.Fatal(err)
	}
}
