package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/placeholder"
)

func TestLongRunGoesOnAfterTheCall(t *testing.T) {
	runs, release, finished := 0, make(chan struct{}), make(chan error, 1)
	p := &plugin{wait: 10 * time.Millisecond, sync: func(ctx context.Context, _ placeholder.Settings) (placeholder.Report, error) {
		runs++
		<-release
		finished <- ctx.Err()
		return placeholder.Report{}, nil
	}}
	for range 2 { // the second call finds the first one's work still going
		res, err := p.Run(context.Background(), nil)
		if err != nil || res.GetOutput().GetFields()["status"] == nil {
			t.Fatal(res, err)
		}
	}
	close(release)
	if err := <-finished; err != nil || runs != 1 {
		t.Fatal(runs, err)
	}
}

func TestShortRunReportsItsError(t *testing.T) {
	p := &plugin{wait: time.Minute, sync: func(context.Context, placeholder.Settings) (placeholder.Report, error) {
		return placeholder.Report{}, errors.New("bad key")
	}}
	if _, err := p.Run(context.Background(), nil); err == nil {
		t.Fatal("the error was lost")
	}
}

func TestBaseFolder(t *testing.T) {
	got, err := baseFolder("/config/silo/plugins/nomaxro.upcoming-episodes/0.2.0/install-1/plugin")
	if err != nil || got != "/config/silo/upcoming-episodes" {
		t.Fatal(got, err)
	}
	if _, err := baseFolder("/usr/bin/plugin"); err == nil {
		t.Fatal("guessed a folder")
	}
}
