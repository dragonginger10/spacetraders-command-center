// Command stcc-fake is a dev-only fake SpaceTraders API with simulated motion.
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
			step(srv, time.Now())
		}
	}
}

// step advances every agent by one simulated tick. Randomness is cosmetic.
func step(srv *fakest.Server, now time.Time) {
	for _, a := range srv.Agents() {
		srv.SetCredits(a, srv.Credits(a)+500+rand.Int64N(4501)) //nolint:gosec // cosmetic dev data
		for _, sh := range srv.Ships(a) {
			switch {
			case sh.Status == "IN_TRANSIT" && !now.Before(sh.Arrival):
				sh.Status = "DOCKED"
				sh.Origin = sh.Waypoint
				srv.PutShip(a, sh)
			case sh.Status == "DOCKED":
				secs := 60 + rand.IntN(121) //nolint:gosec // cosmetic dev data
				dest := "X1-TEST-B2"
				if sh.Waypoint == dest {
					dest = "X1-TEST-A1"
				}
				sh.Origin, sh.Waypoint = sh.Waypoint, dest
				sh.Status = "IN_TRANSIT"
				sh.Departure = now
				sh.Arrival = now.Add(time.Duration(secs) * time.Second)
				srv.PutShip(a, sh)
			}
		}
		for _, c := range srv.Contracts(a) {
			if c.UnitsDone < c.UnitsRequired {
				c.UnitsDone = min(c.UnitsRequired, c.UnitsDone+1+rand.IntN(3)) //nolint:gosec // cosmetic dev data
				srv.PutContract(a, c)
			}
		}
	}
}
