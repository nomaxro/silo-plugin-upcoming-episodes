// Package placeholder keeps one short video per upcoming episode in a folder
// of its own.
package placeholder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/video"
)

type Settings struct {
	ServerURL, APIKey, ProfileID, Folder, Language string
	DaysAhead, KeepDays                            int
	DryRun                                         bool
}

// API is what the sync needs from Silo.
type API interface {
	Libraries(context.Context) ([]silo.Library, error)
	PrimaryProfile(context.Context) (string, error)
	SetProfile(string)
	Profile() string
	Calendar(ctx context.Context, libraryID string, start, end time.Time) ([]silo.Event, error)
	Series(ctx context.Context, id string) (silo.Series, error)
	Files(ctx context.Context, episodeID string) ([]string, bool, error)
	Scan(ctx context.Context, libraryID, path string) error
}

type Syncer struct {
	API    API
	Set    Settings
	Now    func() time.Time
	Encode func(context.Context, video.Card) ([]byte, error)
}

// Report says what a run did, or would do in a dry run.
type Report struct {
	DryRun                             bool
	Created, Refreshed, Removed, Notes []string
}

// Prepare finds the library that holds the folder and the profile to read as.
func (s *Syncer) Prepare(ctx context.Context) (silo.Library, error) {
	var none silo.Library
	if !filepath.IsAbs(s.Set.Folder) || filepath.Clean(s.Set.Folder) == "/" {
		return none, errors.New("the placeholder folder must be an absolute path, such as /mnt/upcoming")
	}
	libraries, err := s.API.Libraries(ctx)
	if err != nil {
		return none, err
	}
	folder := filepath.Clean(s.Set.Folder)
	var found *silo.Library
	for i, library := range libraries {
		for _, p := range library.Paths {
			p = filepath.Clean(p)
			if p == folder {
				found = &libraries[i]
			} else if within(p, folder) || within(folder, p) {
				return none, fmt.Errorf("the placeholder folder overlaps %s of the library %q; use a separate folder", p, library.Name)
			}
		}
	}
	if found == nil {
		return none, fmt.Errorf("add %s as a path of your series library first", folder)
	}
	if found.Type != "series" && found.Type != "mixed" {
		return none, fmt.Errorf("the library %q does not hold series", found.Name)
	}
	if s.API.Profile() == "" {
		id, err := s.API.PrimaryProfile(ctx)
		if err != nil {
			return none, err
		}
		s.API.SetProfile(id)
	}
	return *found, nil
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../")
}

type change struct {
	event  silo.Event
	date   time.Time
	entry  Entry
	redraw bool
}

// Run brings the folder in line with the calendar. Anything it cannot read
// from Silo stops the run before the first change.
func (s *Syncer) Run(ctx context.Context) (Report, error) {
	report := Report{DryRun: s.Set.DryRun}
	library, err := s.Prepare(ctx)
	if err != nil {
		return report, err
	}
	root, err := os.OpenRoot(s.Set.Folder)
	if err != nil {
		return report, fmt.Errorf("open the placeholder folder: %w", err)
	}
	defer root.Close()
	dir := folder{root}
	ledger, err := dir.load()
	if err != nil {
		return report, err
	}

	now := s.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	oldest := today.AddDate(0, 0, -s.Set.KeepDays)
	events, err := s.API.Calendar(ctx, library.ID, oldest, today.AddDate(0, 0, s.Set.DaysAhead))
	if err != nil {
		return report, err
	}

	// ---- Decide, reading only ----
	var writes []change
	var removals []string
	listed, series := map[string]bool{}, map[string]silo.Series{}
	for _, ev := range events {
		listed[ev.ContentID] = true
		date, err := time.Parse(time.DateOnly, ev.AirDate)
		if err != nil || ev.Season < 1 || ev.Number < 1 {
			continue
		}
		date = date.Add(12 * time.Hour)
		entry, have := ledger.Entries[ev.ContentID]
		if date.Before(oldest) || (!have && date.Before(today)) {
			continue
		}
		real, err := s.hasRealFile(ctx, ev.ContentID)
		if err != nil {
			return report, err
		}
		if real {
			if have {
				removals = append(removals, ev.ContentID)
			}
			continue
		}
		show, ok := series[ev.SeriesID]
		if !ok {
			if show, err = s.API.Series(ctx, ev.SeriesID); err != nil {
				return report, err
			}
			series[ev.SeriesID] = show
		}
		tag := idTag(show)
		if tag == "" {
			report.Notes = append(report.Notes, label(ev)+": the series has no TVDB, TMDB or IMDb id, so Silo could not tie a file to it")
			continue
		}
		next := Entry{Path: filePath(ev.Title, tag, ev.Season, ev.Number), AirDate: ev.AirDate, Text: strings.Join([]string{ev.Title, code(ev), video.ReleaseText(date, s.Set.Language)}, " | ")}
		if have {
			current, err := dir.state(entry)
			if err != nil {
				return report, err
			}
			if current == foreign {
				report.Notes = append(report.Notes, entry.Path+": changed by someone else, left alone")
				continue
			}
			next.Path = entry.Path // a new title in Silo must not move the file
			if current == ours && entry.Text == next.Text {
				continue
			}
		} else if _, err := root.Lstat(next.Path); err == nil {
			report.Notes = append(report.Notes, next.Path+": already there and not written by this plugin, left alone")
			continue
		}
		writes = append(writes, change{ev, date, next, have})
	}
	for id, entry := range ledger.Entries {
		date, err := time.Parse(time.DateOnly, entry.AirDate)
		expired := err == nil && date.Add(12*time.Hour).Before(oldest)
		// An empty calendar more likely means a hidden library than that every
		// planned episode was dropped at once: only age removes then.
		if !listed[id] && (expired || len(events) > 0) {
			removals = append(removals, id)
		}
	}
	sort.Strings(removals)

	// ---- Act ----
	if !s.Set.DryRun && len(ledger.Empty) > 0 {
		for _, top := range ledger.Empty {
			if !ledger.used(top) {
				dir.removeEmpty(top)
			}
		}
		ledger.Empty = nil
		if err := dir.save(ledger); err != nil {
			return report, err
		}
	}
	for _, id := range removals {
		entry := ledger.Entries[id]
		current, err := dir.state(entry)
		if err != nil {
			return report, err
		}
		if current == foreign {
			report.Notes = append(report.Notes, entry.Path+": changed by someone else, left alone")
		} else {
			report.Removed = append(report.Removed, entry.Path)
		}
		if s.Set.DryRun {
			continue
		}
		if current == ours {
			ledger.queueScan(entry.Path)
			if err := dir.save(ledger); err != nil {
				return report, err
			}
			if err := dir.remove(entry); err != nil {
				return report, err
			}
		}
		delete(ledger.Entries, id)
		if err := dir.save(ledger); err != nil {
			return report, err
		}
	}
	for _, w := range writes {
		if !s.Set.DryRun {
			data, err := s.Encode(ctx, video.Card{Series: w.event.Title, Episode: code(w.event), Date: w.date, Language: s.Set.Language})
			if err != nil {
				return report, err
			}
			if err := s.write(dir, &ledger, w, data); err != nil {
				return report, err
			}
		}
		if w.redraw {
			report.Refreshed = append(report.Refreshed, w.entry.Path)
		} else {
			report.Created = append(report.Created, w.entry.Path)
		}
	}
	if s.Set.DryRun {
		return report, nil
	}
	return report, s.scan(ctx, dir, &ledger, library.ID)
}

// write records the file before it appears, so an interrupted run never
// leaves a file the plugin does not know as its own.
func (s *Syncer) write(dir folder, ledger *Ledger, w change, data []byte) error {
	if err := dir.root.MkdirAll(path.Dir(w.entry.Path), 0o755); err != nil {
		return err
	}
	if w.redraw { // the list must never disagree with the file on disk
		if err := dir.root.Remove(w.entry.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	w.entry.SHA256 = sum(data)
	ledger.Entries[w.event.ContentID] = w.entry
	ledger.queueScan(w.entry.Path)
	if err := dir.save(*ledger); err != nil {
		return err
	}
	return dir.replace(w.entry.Path, data)
}

// scan asks Silo to look at each changed series folder. What fails stays on
// the list for the next run.
func (s *Syncer) scan(ctx context.Context, dir folder, ledger *Ledger, libraryID string) error {
	var failed []string
	var errs []error
	for _, top := range ledger.Scans {
		if _, err := dir.root.Lstat(top); errors.Is(err, os.ErrNotExist) {
			continue // someone removed it; the library's own scans will notice
		}
		if err := s.API.Scan(ctx, libraryID, filepath.Join(s.Set.Folder, top)); err != nil {
			errs = append(errs, err)
			failed = append(failed, top)
		} else if !ledger.used(top) {
			ledger.Empty = append(ledger.Empty, top)
		}
	}
	ledger.Scans = failed
	return errors.Join(append(errs, dir.save(*ledger))...)
}

// hasRealFile reports a file of the episode outside the placeholder folder.
// A path Silo hides stops the run: a guess could hide a real episode.
func (s *Syncer) hasRealFile(ctx context.Context, episodeID string) (bool, error) {
	paths, known, err := s.API.Files(ctx, episodeID)
	if err != nil {
		return false, err
	}
	if !known {
		return false, errors.New("Silo hides file paths from this profile, so real episodes cannot be told apart; use an administrator's profile")
	}
	for _, p := range paths {
		if !within(filepath.Clean(s.Set.Folder), filepath.Clean(p)) {
			return true, nil
		}
	}
	return false, nil
}

func code(ev silo.Event) string { return fmt.Sprintf("S%02dE%02d", ev.Season, ev.Number) }

func label(ev silo.Event) string { return ev.Title + " " + code(ev) }
