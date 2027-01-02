package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hybridgroup/tinysdr/host"
)

func TestServerEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	o := serverOptions{addr: "localhost:0", freq: 2437}
	var out bytes.Buffer
	r := &fakeRadio{}
	connect := fake(t, r)
	if err := o.run(ctx, func() (*host.Client, error) { return connect("") }, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Open http://localhost:") || !strings.Contains(out.String(), "Connected to C3SDR") {
		t.Errorf("got %q", out.String())
	}
}

func TestServerErrors(t *testing.T) {
	for _, args := range []string{"-addr nowhere", "2437"} {
		if err := run(strings.Fields("server "+args), &bytes.Buffer{}, fake(t, &fakeRadio{})); err == nil {
			t.Errorf("%s: no error", args)
		}
	}
}
