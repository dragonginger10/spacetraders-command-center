// Command stcc is the SpaceTraders command center server.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "stcc:", err)
		if isConfigError(err) {
			stop()
			os.Exit(2)
		}
		stop()
		os.Exit(1)
	}
}
