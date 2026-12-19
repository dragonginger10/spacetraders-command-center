// Command stcc-fake is a dev-only fake SpaceTraders API. Ships and contracts
// change only through actions; only the rival leaderboard moves on its own.
// It is not part of the Nix package.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8090", "address to listen on")
	flag.Parse()

	srv := fakest.NewUnstarted()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("stcc-fake listening on http://%s\naccount token: %s\n", ln.Addr(), srv.AccountToken)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go simulate(ctx, srv)

	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = hs.Close()
	}()
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func simulate(ctx context.Context, srv *fakest.Server) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			step(srv)
		}
	}
}

// step nudges the rivals' credits on the leaderboard. Your own ships,
// contracts and credits are left alone: they change only through actions.
// A ship that has arrived settles on its own when the API is next asked.
func step(srv *fakest.Server) {
	lb := srv.Leaderboard()
	for i := range lb {
		lb[i].Credits += 500 + rand.Int64N(4501) //nolint:gosec // cosmetic dev data
	}
	srv.SetLeaderboard(lb)
}
