package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/hybridgroup/tinysdr"
	"github.com/hybridgroup/tinysdr/host"
	"github.com/hybridgroup/tinysdr/internal/server"
)

type serverOptions struct {
	addr string
	freq int
}

func (o *serverOptions) register(fs *flag.FlagSet) {
	fs.StringVar(&o.addr, "addr", "localhost:8080", "address of the web page, such as :8080 to allow other computers")
	fs.IntVar(&o.freq, "freq", tinysdr.DefaultMHz, "frequency in MHz to start with")
}

func (o *serverOptions) run(ctx context.Context, connect func() (*host.Client, error), out io.Writer) error {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	l, err := net.Listen("tcp", o.addr)
	if err != nil {
		return err
	}
	local := l.Addr().(*net.TCPAddr).IP.IsLoopback()
	fmt.Fprintf(out, "Open http://%s in a browser, press Ctrl+C to stop\n", pageAddr(l.Addr().(*net.TCPAddr)))

	s := server.New(connect, o.freq, out)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	web := &http.Server{Handler: s.Handler(!local), ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- web.Serve(l) }()
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	// Run stops the receiver before the pages close.
	cancel()
	<-done
	web.Close()
	return err
}

func pageAddr(a *net.TCPAddr) string {
	if a.IP.IsLoopback() || a.IP.IsUnspecified() {
		return fmt.Sprintf("localhost:%d", a.Port)
	}
	return a.String()
}
