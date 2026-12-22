// Command fitness is the fitness tracker's backend: serve (the default; --port for another port than 8000) and
// healthcheck.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // the family's time zone, also where the system has none

	"github.com/frankandreas/family-hub/go/hub"

	"github.com/frankandreas/gainz/backend-go/internal/api"
	"github.com/frankandreas/gainz/backend-go/internal/store"
)

const usage = "usage: fitness [serve [--port 8000] | healthcheck]"

// errUsage is a command line that says nothing fitness knows: exit 2.
var errUsage = errors.New(usage)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// run does the command and is the exit code; what went wrong goes to stderr.
func run(args []string, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch {
	case cmd == "serve":
		err = serve(args)
	case cmd == "healthcheck" && len(args) == 0:
		err = healthcheck("http://127.0.0.1:8000/health")
	default:
		err = errUsage
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintln(stderr, err)
		return 2
	default:
		fmt.Fprintln(stderr, "fitness:", err)
		return 1
	}
}

// serveAddr reads serve's options: the port, 8000 unless --port says otherwise, on every interface.
func serveAddr(args []string) (string, error) {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	port := flags.Int("port", 8000, "the port to listen on")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 || *port < 1 || *port > 65535 {
		return "", errUsage
	}
	return net.JoinHostPort("0.0.0.0", strconv.Itoa(*port)), nil
}

func serve(args []string) error {
	addr, err := serveAddr(args)
	if err != nil {
		return err
	}
	data := store.New(store.DefaultDir())
	if err := data.Init(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	client := &hub.Client{DefaultAppKey: "fitness"}
	slog.Info("Fitness Tracker", "address", addr, "data", data.Dir(),
		"hub", client.HubURL(), "logins", client.PublicURL(), "app_key", client.AppKey())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serveUntil(ctx, listener, api.New(api.Deps{Store: data, Hub: client}))
}

// stopWithin is how long running requests get at a stop: Docker kills the app 10 seconds after the stop signal.
const stopWithin = 8 * time.Second

// serveUntil answers the listener's requests until ctx ends, then takes no more and waits for those running.
func serveUntil(ctx context.Context, listener net.Listener, handler http.Handler) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	stopping, cancel := context.WithTimeout(context.Background(), stopWithin)
	defer cancel()
	if err := srv.Shutdown(stopping); err != nil {
		slog.Warn("Requests were still running at the stop and are cut off", "error", err)
		return srv.Close()
	}
	return nil
}

// healthcheck succeeds when the running server answers url with 200 (for the compose healthcheck).
func healthcheck(url string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health answered %s", resp.Status)
	}
	return nil
}
