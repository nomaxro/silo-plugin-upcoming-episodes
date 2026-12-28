// Command silo-plugin-upcoming-episodes shows episodes that have not aired yet,
// and requested titles that have not arrived, in Silo with their release date.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/placeholder"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/tmdb"
)

//go:embed manifest.json
var manifestJSON []byte

const pluginID = "nomaxro.upcoming-episodes"

type plugin struct {
	pluginv1.UnimplementedScheduledTaskServer
	pluginv1.UnimplementedConfigurationChecksServer
	mu       sync.Mutex
	settings placeholder.Settings
	running  sync.Mutex
	sync     func(context.Context, placeholder.Settings) (placeholder.Report, error)
	wait     time.Duration // how long a call waits for the work it started
}

// Silo gives a scheduled task 10 seconds, too short for a first run with
// many titles. The work goes on after the call, up to runLimit: well under the
// 30 minutes after which Silo stops an unused plugin. A run cut short is safe,
// the next one continues from the list on disk.
const (
	callWait = 8 * time.Second
	runLimit = 25 * time.Minute
)

func settingsFrom(entries []*pluginv1.ConfigEntry) placeholder.Settings {
	s := placeholder.Settings{DaysAhead: 30, KeepDays: 7, Requested: true, Language: "ro", ServerURL: "http://127.0.0.1:8080"}
	for _, entry := range entries {
		if entry.GetKey() != "settings" {
			continue
		}
		f := entry.GetValue().GetFields()
		text := func(key string) string { return strings.TrimSpace(f[key].GetStringValue()) }
		s.APIKey, s.ProfileID = text("api_key"), text("profile_id")
		s.TMDBKey = text("tmdb_api_key")
		if v := text("server_url"); v != "" {
			s.ServerURL = v
		}
		if v, ok := f["days_ahead"].GetKind().(*structpb.Value_NumberValue); ok {
			s.DaysAhead = min(max(int(v.NumberValue), 1), 180)
		}
		if v, ok := f["keep_days"].GetKind().(*structpb.Value_NumberValue); ok {
			s.KeepDays = min(max(int(v.NumberValue), 0), 60)
		}
		if text("language") == "en" {
			s.Language = "en"
		}
		if v, ok := f["requested"].GetKind().(*structpb.Value_BoolValue); ok {
			s.Requested = v.BoolValue
		}
		if v, ok := f["dry_run"].GetKind().(*structpb.Value_BoolValue); ok {
			s.DryRun = v.BoolValue
		}
		if v, ok := f["remove_all"].GetKind().(*structpb.Value_BoolValue); ok {
			s.RemoveAll = v.BoolValue
		}
	}
	return s
}

// baseFolder is where the placeholders live: next to Silo's plugin folder,
// which Silo can write to and keeps across updates. In the standard container
// the plugin runs from /config/silo/plugins/<plugin id>/<version>/<install>/,
// so that is /config/silo/upcoming-episodes.
func baseFolder(executable string) (string, error) {
	for dir := filepath.Dir(executable); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == pluginID {
			return filepath.Join(filepath.Dir(filepath.Dir(dir)), "upcoming-episodes"), nil
		}
	}
	return "", fmt.Errorf("cannot tell where Silo keeps its plugins from %s", executable)
}

func syncer(s placeholder.Settings) (*placeholder.Syncer, error) {
	if s.APIKey == "" {
		return nil, errors.New("enter the API key in the plugin's settings")
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	base, err := baseFolder(self)
	if err != nil {
		return nil, err
	}
	client, err := silo.New(s.ServerURL, s.APIKey, s.ProfileID)
	if err != nil {
		return nil, err
	}
	out := &placeholder.Syncer{API: client, Base: base, Set: s, Now: time.Now, Settle: 10 * time.Second}
	if s.TMDBKey != "" {
		out.Titles = tmdb.New(s.TMDBKey)
	}
	return out, nil
}

func (p *plugin) configure(_ context.Context, entries []*pluginv1.ConfigEntry) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settings = settingsFrom(entries)
	return nil
}

func runSync(ctx context.Context, settings placeholder.Settings) (placeholder.Report, error) {
	s, err := syncer(settings)
	if err != nil {
		return placeholder.Report{}, err
	}
	return s.Run(ctx)
}

func (p *plugin) Run(context.Context, *pluginv1.RunScheduledTaskRequest) (*pluginv1.RunScheduledTaskResponse, error) {
	inBackground := func() (*pluginv1.RunScheduledTaskResponse, error) {
		output, err := structpb.NewStruct(map[string]any{"status": "still working in the background; the server's log will say what it did"})
		return &pluginv1.RunScheduledTaskResponse{Output: output}, err
	}
	if !p.running.TryLock() {
		return inBackground()
	}
	p.mu.Lock()
	settings := p.settings
	p.mu.Unlock()
	type result struct {
		report placeholder.Report
		err    error
	}
	done := make(chan result, 1)
	go func() {
		defer p.running.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), runLimit)
		defer cancel()
		report, err := p.sync(ctx, settings)
		// Silo's task page shows only whether a call worked: the log says what the run did.
		log.Printf("upcoming-episodes: dry run %t, libraries %q, created %q, refreshed %q, removed %q, notes %q, error %v", report.DryRun, report.Libraries, report.Created, report.Refreshed, report.Removed, report.Notes, err)
		done <- result{report, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return nil, r.err
		}
		return response(r.report)
	case <-time.After(p.wait):
		return inBackground()
	}
}

func response(report placeholder.Report) (*pluginv1.RunScheduledTaskResponse, error) {
	list := func(items []string) []any {
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out
	}
	output, err := structpb.NewStruct(map[string]any{
		"dry_run": report.DryRun, "libraries": list(report.Libraries), "created": list(report.Created), "refreshed": list(report.Refreshed), "removed": list(report.Removed), "notes": list(report.Notes),
	})
	return &pluginv1.RunScheduledTaskResponse{Output: output}, err
}

// TestConfiguration checks the unsaved settings without changing the library.
func (p *plugin) TestConfiguration(ctx context.Context, req *pluginv1.TestConfigurationRequest) (*pluginv1.TestConfigurationResponse, error) {
	if err := check(ctx, settingsFrom(req.GetConfig())); err != nil {
		return &pluginv1.TestConfigurationResponse{Message: err.Error()}, nil
	}
	return &pluginv1.TestConfigurationResponse{Ok: true}, nil
}

func check(ctx context.Context, settings placeholder.Settings) error {
	s, err := syncer(settings)
	if err != nil {
		return err
	}
	libraries, err := s.Prepare(ctx)
	if err != nil {
		return err
	}
	today := time.Now()
	if _, err := s.API.Calendar(ctx, libraries.Sources[0].ID, today, today); err != nil {
		return err
	}
	if settings.Requested && settings.TMDBKey != "" {
		if err := tmdb.New(settings.TMDBKey).Check(ctx); err != nil {
			return err
		}
	}
	dir := s.Base // or the closest folder above it that exists
	for {
		if _, err := os.Stat(dir); err == nil || dir == filepath.Dir(dir) {
			break
		}
		dir = filepath.Dir(dir)
	}
	probe, err := os.CreateTemp(dir, ".tmp-check-")
	if err != nil {
		return fmt.Errorf("Silo cannot write to %s: %w", dir, err)
	}
	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}

func main() {
	p := &plugin{sync: runSync, wait: callWait}
	sdkruntime.ServeManifestWithOptions(manifestJSON, "", sdkruntime.CapabilityServers{ScheduledTask: p},
		sdkruntime.WithConfigure(p.configure), sdkruntime.WithConfigurationChecks(p))
}
