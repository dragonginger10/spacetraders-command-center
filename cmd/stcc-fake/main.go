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
	"strings"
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

	hs := &http.Server{Handler: devHandler(srv), ReadHeaderTimeout: 10 * time.Second}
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

// devHandler serves the dev-only reset controls before the fake API:
// POST /_reset?date=YYYY-MM-DD resets the fake universe, and
// POST /_revoke?agent=SYMBOL replaces that agent's token and returns the new one.
func devHandler(srv *fakest.Server) http.Handler {
	api := srv.Handler()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /_reset", func(w http.ResponseWriter, r *http.Request) {
		date := r.URL.Query().Get("date")
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			http.Error(w, "date must be YYYY-MM-DD", http.StatusBadRequest)
			return
		}
		srv.Reset(date)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /_revoke", func(w http.ResponseWriter, r *http.Request) {
		agent := r.URL.Query().Get("agent")
		if agent == "" {
			http.Error(w, "agent is required", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(srv.RevokeAgent(agent))) //nolint:gosec // plain text, dev-only fake token
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/_") {
			mux.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}
