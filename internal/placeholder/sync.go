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
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/video"
)

type Settings struct {
	ServerURL, APIKey, ProfileID, Language string
	DaysAhead, KeepDays                    int
	DryRun, RemoveAll                      bool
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
	SetLibraryPaths(ctx context.Context, libraryID string, paths []string) error
}

type Syncer struct {
	API    API
	Base   string // holds one folder per series library, and nothing else
	Set    Settings
	Now    func() time.Time
	Encode func(context.Context, video.Card) ([]byte, error)
	Settle time.Duration // how long to let Silo start its own scan
}

// Report says what a run did, or would do in a dry run.
type Report struct {
	DryRun                                        bool
	Libraries, Created, Refreshed, Removed, Notes []string // Libraries: whose paths changed
}

// Prepare finds the series libraries and the profile to read as. It changes
// nothing.
func (s *Syncer) Prepare(ctx context.Context) ([]silo.Library, error) {
	if !filepath.IsAbs(s.Base) || filepath.Clean(s.Base) == "/" {
		return nil, fmt.Errorf("%q cannot hold the placeholders", s.Base)
	}
	libraries, err := s.API.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var found []silo.Library
	for _, library := range libraries {
		for _, p := range library.Paths {
			p = filepath.Clean(p)
			if p != s.dir(library) && (p == s.Base || within(p, s.Base) || within(s.Base, p)) {
				return nil, fmt.Errorf("the path %s of the library %q overlaps the plugin's own folder %s", p, library.Name, s.Base)
			}
		}
		if library.Enabled && (library.Type == "series" || library.Type == "mixed") {
			found = append(found, library)
		}
	}
	if len(found) == 0 {
		return nil, errors.New("Silo has no enabled series library")
	}
	if s.API.Profile() == "" {
		id, err := s.API.PrimaryProfile(ctx)
		if err != nil {
			return nil, err
		}
		s.API.SetProfile(id)
	}
	return found, nil
}

// dir is the folder of one library's placeholders. A folder can belong to one
// library only, so each has its own.
func (s *Syncer) dir(library silo.Library) string {
	return filepath.Join(s.Base, "library-"+library.ID)
}

// Run brings every series library's folder in line with the calendar, or
// clears them all. One library's failure does not stop the others.
func (s *Syncer) Run(ctx context.Context) (Report, error) {
	report := Report{DryRun: s.Set.DryRun}
	libraries, err := s.Prepare(ctx)
	if err != nil {
		return report, err
	}
	var errs []error
	for _, library := range libraries {
		run := s.syncLibrary
		if s.Set.RemoveAll {
			run = s.clearLibrary
		}
		if err := run(ctx, library, &report); err != nil {
			errs = append(errs, fmt.Errorf("library %q: %w", library.Name, err))
		}
	}
	if s.Set.RemoveAll && !s.Set.DryRun && len(report.Libraries) > 0 {
		errs = append(errs, s.rescan(ctx, libraries))
	}
	return report, errors.Join(errs...)
}

// rescan asks for one more scan of the libraries after their paths changed.
// The scan Silo starts by itself drops the files but still lists the episodes
// without one; the next scan drops those. The wait lets the first one start,
// since Silo merges a request with a scan that has not.
func (s *Syncer) rescan(ctx context.Context, libraries []silo.Library) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.Settle):
	}
	var errs []error
	for _, library := range libraries {
		errs = append(errs, s.API.Scan(ctx, library.ID, ""))
	}
	return errors.Join(errs...)
}

// open returns a library's folder and list. In a dry run a folder that does
// not exist yet reads as an empty one, and is not created.
func (s *Syncer) open(library silo.Library) (folder, Ledger, func(), error) {
	name := s.dir(library)
	if s.Set.DryRun || s.Set.RemoveAll {
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return folder{}, Ledger{Entries: map[string]Entry{}}, func() {}, nil
		}
	} else if err := os.MkdirAll(name, 0o755); err != nil {
		return folder{}, Ledger{}, nil, fmt.Errorf("create the placeholder folder: %w", err)
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		return folder{}, Ledger{}, nil, fmt.Errorf("open the placeholder folder: %w", err)
	}
	dir := folder{root}
	ledger, err := dir.load()
	if err != nil {
		root.Close()
		return folder{}, Ledger{}, nil, err
	}
	return dir, ledger, func() { root.Close() }, nil
}

// setPath adds the folder to the library's paths or takes it out. The paths
// are read again right before, because Silo replaces the whole list.
func (s *Syncer) setPath(ctx context.Context, library silo.Library, present bool, report *Report) error {
	libraries, err := s.API.Libraries(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(libraries, func(l silo.Library) bool { return l.ID == library.ID })
	if i < 0 {
		return errors.New("the library is gone")
	}
	own := func(p string) bool { return filepath.Clean(p) == s.dir(library) }
	paths := libraries[i].Paths
	if slices.ContainsFunc(paths, own) == present {
		return nil
	}
	verb := "added to "
	if present {
		paths = append(slices.Clone(paths), s.dir(library))
	} else {
		verb = "taken out of "
		paths = slices.DeleteFunc(slices.Clone(paths), own)
		if len(paths) == 0 {
			return errors.New("the plugin's folder is the library's only path; add another one first")
		}
	}
	if !s.Set.DryRun {
		if err := s.API.SetLibraryPaths(ctx, library.ID, paths); err != nil {
			return err
		}
	}
	report.Libraries = append(report.Libraries, s.dir(library)+" "+verb+library.Name)
	return nil
}

// clearLibrary undoes everything the plugin did to a library.
func (s *Syncer) clearLibrary(ctx context.Context, library silo.Library, report *Report) error {
	dir, ledger, done, err := s.open(library)
	if err != nil {
		return err
	}
	defer done()
	kept := false
	for id, entry := range ledger.Entries {
		current, err := dir.state(entry)
		if err != nil {
			return err
		}
		if current == foreign {
			kept = true
			report.Notes = append(report.Notes, entry.Path+": changed by someone else, left alone")
			continue
		}
		report.Removed = append(report.Removed, entry.Path)
		if s.Set.DryRun {
			continue
		}
		if err := dir.remove(entry); err != nil {
			return err
		}
		dir.removeEmpty(seriesFolder(entry.Path))
		delete(ledger.Entries, id)
		if err := dir.save(ledger); err != nil {
			return err
		}
	}
	if kept {
		report.Notes = append(report.Notes, s.dir(library)+": still holds files, so it stays in the library")
		return nil
	}
	// Silo forgets the files of a path that leaves the library.
	if err := s.setPath(ctx, library, false, report); err != nil || s.Set.DryRun || dir.root == nil {
		return err
	}
	for _, top := range append(ledger.Scans, ledger.Empty...) {
		dir.removeEmpty(top)
	}
	if err := dir.root.Remove(ledgerName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(s.dir(library)) // both fail, as they should, unless empty
	_ = os.Remove(s.Base)
	return nil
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

// syncLibrary handles one library. Anything it cannot read from Silo stops it
// before the first change.
func (s *Syncer) syncLibrary(ctx context.Context, library silo.Library, report *Report) error {
	dir, ledger, done, err := s.open(library)
	if err != nil {
		return err
	}
	defer done()

	now := s.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	oldest := today.AddDate(0, 0, -s.Set.KeepDays)
	events, err := s.API.Calendar(ctx, library.ID, oldest, today.AddDate(0, 0, s.Set.DaysAhead))
	if err != nil {
		return err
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
			return err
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
				return err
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
				return err
			}
			if current == foreign {
				report.Notes = append(report.Notes, entry.Path+": changed by someone else, left alone")
				continue
			}
			next.Path = entry.Path // a new title in Silo must not move the file
			if current == ours && entry.Text == next.Text {
				continue
			}
		} else if dir.exists(next.Path) {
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
			return err
		}
	}
	for _, id := range removals {
		entry := ledger.Entries[id]
		current, err := dir.state(entry)
		if err != nil {
			return err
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
				return err
			}
			if err := dir.remove(entry); err != nil {
				return err
			}
		}
		delete(ledger.Entries, id)
		if err := dir.save(ledger); err != nil {
			return err
		}
	}
	for _, w := range writes {
		if !s.Set.DryRun {
			data, err := s.Encode(ctx, video.Card{Series: w.event.Title, Episode: code(w.event), Date: w.date, Language: s.Set.Language})
			if err != nil {
				return err
			}
			if err := s.write(dir, &ledger, w, data); err != nil {
				return err
			}
		}
		if w.redraw {
			report.Refreshed = append(report.Refreshed, w.entry.Path)
		} else {
			report.Created = append(report.Created, w.entry.Path)
		}
	}
	// The path joins the library once there is something in it, and before the
	// scans, which Silo refuses outside a library.
	if len(ledger.Entries)+len(writes) > 0 {
		if err := s.setPath(ctx, library, true, report); err != nil {
			return err
		}
	}
	if s.Set.DryRun {
		return nil
	}
	return s.scan(ctx, dir, &ledger, library)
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
func (s *Syncer) scan(ctx context.Context, dir folder, ledger *Ledger, library silo.Library) error {
	var failed []string
	var errs []error
	for _, top := range ledger.Scans {
		if _, err := dir.root.Lstat(top); errors.Is(err, os.ErrNotExist) {
			continue // someone removed it; the library's own scans will notice
		}
		if err := s.API.Scan(ctx, library.ID, filepath.Join(s.dir(library), top)); err != nil {
			errs = append(errs, err)
			failed = append(failed, top)
		} else if !ledger.used(top) {
			ledger.Empty = append(ledger.Empty, top)
		}
	}
	ledger.Scans = failed
	return errors.Join(append(errs, dir.save(*ledger))...)
}

// hasRealFile reports a file of the episode outside the plugin's folders.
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
		if !within(filepath.Clean(s.Base), filepath.Clean(p)) {
			return true, nil
		}
	}
	return false, nil
}

func code(ev silo.Event) string { return fmt.Sprintf("S%02dE%02d", ev.Season, ev.Number) }

func label(ev silo.Event) string { return ev.Title + " " + code(ev) }
