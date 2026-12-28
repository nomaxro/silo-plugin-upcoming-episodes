// Command silo-plugin-upcoming-episodes shows episodes that have not aired
// yet in Silo, as short placeholder videos with their release date.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/placeholder"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/video"
)

//go:embed manifest.json
var manifestJSON []byte

type plugin struct {
	pluginv1.UnimplementedScheduledTaskServer
	pluginv1.UnimplementedConfigurationChecksServer
	mu       sync.Mutex
	settings placeholder.Settings
	running  sync.Mutex
}

func settingsFrom(entries []*pluginv1.ConfigEntry) placeholder.Settings {
	s := placeholder.Settings{DaysAhead: 30, KeepDays: 7, Language: "ro", DryRun: true}
	for _, entry := range entries {
		if entry.GetKey() != "settings" {
			continue
		}
		f := entry.GetValue().GetFields()
		text := func(key string) string { return strings.TrimSpace(f[key].GetStringValue()) }
		s.ServerURL, s.APIKey, s.ProfileID, s.Folder = text("server_url"), text("api_key"), text("profile_id"), text("folder")
		if v, ok := f["days_ahead"].GetKind().(*structpb.Value_NumberValue); ok {
			s.DaysAhead = min(max(int(v.NumberValue), 1), 180)
		}
		if v, ok := f["keep_days"].GetKind().(*structpb.Value_NumberValue); ok {
			s.KeepDays = min(max(int(v.NumberValue), 0), 60)
		}
		if text("language") == "en" {
			s.Language = "en"
		}
		if v, ok := f["dry_run"].GetKind().(*structpb.Value_BoolValue); ok {
			s.DryRun = v.BoolValue
		}
	}
	return s
}

func syncer(s placeholder.Settings) (*placeholder.Syncer, error) {
	if s.ServerURL == "" || s.APIKey == "" || s.Folder == "" {
		return nil, errors.New("enter the Silo address, the API key and the placeholder folder in the plugin's settings")
	}
	client, err := silo.New(s.ServerURL, s.APIKey, s.ProfileID)
	if err != nil {
		return nil, err
	}
	return &placeholder.Syncer{API: client, Set: s, Now: time.Now, Encode: video.Encode}, nil
}

func (p *plugin) configure(_ context.Context, entries []*pluginv1.ConfigEntry) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settings = settingsFrom(entries)
	return nil
}

func (p *plugin) Run(ctx context.Context, _ *pluginv1.RunScheduledTaskRequest) (*pluginv1.RunScheduledTaskResponse, error) {
	if !p.running.TryLock() {
		return nil, errors.New("a sync is already running")
	}
	defer p.running.Unlock()
	p.mu.Lock()
	settings := p.settings
	p.mu.Unlock()
	s, err := syncer(settings)
	if err != nil {
		return nil, err
	}
	report, err := s.Run(ctx)
	// Silo's task page shows only whether a run worked: the log says what it did.
	log.Printf("upcoming-episodes: dry run %t, created %q, refreshed %q, removed %q, notes %q, error %v", report.DryRun, report.Created, report.Refreshed, report.Removed, report.Notes, err)
	if err != nil {
		return nil, err
	}
	list := func(items []string) []any {
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out
	}
	output, err := structpb.NewStruct(map[string]any{
		"dry_run": report.DryRun, "created": list(report.Created), "refreshed": list(report.Refreshed), "removed": list(report.Removed), "notes": list(report.Notes),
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
	library, err := s.Prepare(ctx)
	if err != nil {
		return err
	}
	today := time.Now()
	if _, err := s.API.Calendar(ctx, library.ID, today, today); err != nil {
		return err
	}
	if _, err := video.FFmpeg(); err != nil {
		return err
	}
	probe, err := os.CreateTemp(settings.Folder, ".tmp-check-")
	if err != nil {
		return fmt.Errorf("Silo cannot write to the placeholder folder: %w", err)
	}
	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}

func main() {
	p := &plugin{}
	sdkruntime.ServeManifestWithOptions(manifestJSON, "", sdkruntime.CapabilityServers{ScheduledTask: p},
		sdkruntime.WithConfigure(p.configure), sdkruntime.WithConfigurationChecks(p))
}
