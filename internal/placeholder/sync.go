// Package placeholder keeps one short video per upcoming episode in a folder
// of its own.
package placeholder

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	CreateLibrary(ctx context.Context, name, path string, like silo.Library) (silo.Library, error)
	DeleteLibrary(ctx context.Context, libraryID string) error
}

type Syncer struct {
	API    API
	Base   string // holds the plugin's files, and nothing else
	Set    Settings
	Now    func() time.Time
	Encode func(context.Context, video.Card) ([]byte, error)
	Settle time.Duration // how long to let Silo start its own scan
}

// Report says what a run did, or would do in a dry run.
type Report struct {
	DryRun                                        bool
	Libraries, Created, Refreshed, Removed, Notes []string // Libraries: made, deleted or with other paths
}

// Libraries are the ones a run works with.
type Libraries struct {
	Sources []silo.Library // the person's series libraries, read only
	Own     *silo.Library  // the plugin's own, nil until it is made
	Old     []silo.Library // sources that still hold a folder of version 0.2
}

// model is the library whose language and sources the plugin's own copies.
func (l Libraries) model() silo.Library {
	for _, library := range l.Sources {
		if library.Type == "series" {
			return library
		}
	}
	return l.Sources[0]
}

// Prepare finds the libraries and the profile to read as. It changes nothing.
func (s *Syncer) Prepare(ctx context.Context) (Libraries, error) {
	var found Libraries
	if !filepath.IsAbs(s.Base) || filepath.Clean(s.Base) == "/" {
		return found, fmt.Errorf("%q cannot hold the placeholders", s.Base)
	}
	libraries, err := s.API.Libraries(ctx)
	if err != nil {
		return found, err
	}
	for _, library := range libraries {
		own, old := false, false
		for _, p := range library.Paths {
			switch p = filepath.Clean(p); {
			case p == s.dir():
				own = true
			case p == s.oldDir(library):
				old = true
			case p == s.Base || within(p, s.Base) || within(s.Base, p):
				return found, fmt.Errorf("the path %s of the library %q overlaps the plugin's own folder %s", p, library.Name, s.Base)
			}
		}
		if own {
			found.Own = &library
			continue
		}
		if old {
			found.Old = append(found.Old, library)
		}
		if library.Enabled && (library.Type == "series" || library.Type == "mixed") {
			found.Sources = append(found.Sources, library)
		}
	}
	if len(found.Sources) == 0 && !s.Set.RemoveAll {
		return found, errors.New("Silo has no enabled series library")
	}
	if s.API.Profile() == "" {
		id, err := s.API.PrimaryProfile(ctx)
		if err != nil {
			return found, err
		}
		s.API.SetProfile(id)
	}
	return found, nil
}

// dir is the only path of the plugin's own library. Silo keeps the date an
// episode was added, and whether it was announced, per library: apart from the
// others, a placeholder cannot use up either for the real episode.
func (s *Syncer) dir() string { return filepath.Join(s.Base, "upcoming") }

// oldDir is where version 0.2 kept the placeholders of a library, inside that
// library.
func (s *Syncer) oldDir(library silo.Library) string {
	return filepath.Join(s.Base, "library-"+library.ID)
}

func (s *Syncer) libraryName() string {
	if s.Set.Language == "en" {
		return "Upcoming Episodes"
	}
	return "Episoade viitoare"
}

// Run brings the plugin's library in line with the calendar, or removes all of
// it.
func (s *Syncer) Run(ctx context.Context) (Report, error) {
	report := Report{DryRun: s.Set.DryRun}
	libraries, err := s.Prepare(ctx)
	if err != nil {
		return report, err
	}
	if err := s.leaveOld(ctx, libraries.Old, &report); err != nil {
		return report, err
	}
	if s.Set.RemoveAll {
		return report, s.removeOwn(ctx, libraries.Own, &report)
	}
	return report, s.sync(ctx, libraries, &report)
}

// leaveOld takes the folders of version 0.2 out of the person's libraries.
func (s *Syncer) leaveOld(ctx context.Context, old []silo.Library, report *Report) error {
	left := 0
	for _, library := range old {
		empty, err := s.clear(s.oldDir(library), report)
		if err != nil {
			return fmt.Errorf("library %q: %w", library.Name, err)
		}
		if !empty {
			report.Notes = append(report.Notes, s.oldDir(library)+": still holds files, so it stays in the library")
			continue
		}
		if err := s.dropPath(ctx, library, s.oldDir(library), report); err != nil {
			return fmt.Errorf("library %q: %w", library.Name, err)
		}
		left++
		if !s.Set.DryRun {
			s.removeDir(s.oldDir(library))
		}
	}
	if left == 0 || s.Set.DryRun {
		return nil
	}
	// The scan Silo starts by itself drops the files but still lists the
	// episodes without one; the next scan drops those. The wait lets the first
	// one start, since Silo merges a request with a scan that has not.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.Settle):
	}
	var errs []error
	for _, library := range old {
		if library.Enabled {
			errs = append(errs, s.API.Scan(ctx, library.ID, ""))
		}
	}
	return errors.Join(errs...)
}

// removeOwn deletes the placeholders and the plugin's library.
func (s *Syncer) removeOwn(ctx context.Context, own *silo.Library, report *Report) error {
	empty, err := s.clear(s.dir(), report)
	if err != nil {
		return err
	}
	if !empty {
		report.Notes = append(report.Notes, s.dir()+": still holds files, so the library stays")
		return nil
	}
	if own != nil {
		// A path someone added means the library is no longer the plugin's alone.
		if len(own.Paths) > 1 {
			err = s.dropPath(ctx, *own, s.dir(), report)
		} else {
			report.Libraries = append(report.Libraries, own.Name+" deleted")
			if !s.Set.DryRun {
				err = s.API.DeleteLibrary(ctx, own.ID)
			}
		}
		if err != nil {
			return err
		}
	}
	if !s.Set.DryRun {
		s.removeDir(s.dir())
		_ = os.Remove(s.Base) // fails, as it should, unless empty
	}
	return nil
}

// removeDir deletes a cleared folder with the plugin's list. Any other file in
// it keeps the folder.
func (s *Syncer) removeDir(name string) {
	_ = os.Remove(filepath.Join(name, ledgerName))
	_ = os.Remove(name)
}

// open returns a folder and its list. Unless create is set, a folder that does
// not exist reads as an empty one.
func (s *Syncer) open(name string, create bool) (folder, Ledger, func(), error) {
	if create {
		if err := os.MkdirAll(name, 0o755); err != nil {
			return folder{}, Ledger{}, nil, fmt.Errorf("create the placeholder folder: %w", err)
		}
	} else if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
		return folder{}, Ledger{Entries: map[string]Entry{}}, func() {}, nil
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

// clear deletes every placeholder in a folder and reports whether that was all
// it held.
func (s *Syncer) clear(name string, report *Report) (bool, error) {
	dir, ledger, done, err := s.open(name, false)
	if err != nil {
		return false, err
	}
	defer done()
	empty := true
	for id, entry := range ledger.Entries {
		current, err := dir.state(entry)
		if err != nil {
			return false, err
		}
		if current == foreign {
			empty = false
			report.Notes = append(report.Notes, entry.Path+": changed by someone else, left alone")
			continue
		}
		report.Removed = append(report.Removed, entry.Path)
		if s.Set.DryRun {
			continue
		}
		if err := dir.remove(entry); err != nil {
			return false, err
		}
		dir.removeEmpty(seriesFolder(entry.Path))
		delete(ledger.Entries, id)
		if err := dir.save(ledger); err != nil {
			return false, err
		}
	}
	if dir.root == nil || s.Set.DryRun {
		return empty, nil
	}
	for _, top := range append(ledger.Scans, ledger.Empty...) {
		dir.removeEmpty(top)
	}
	left, err := fs.ReadDir(dir.root.FS(), ".")
	for _, item := range left {
		empty = empty && item.Name() == ledgerName
	}
	return empty, err
}

// dropPath takes a path out of a library. The paths are read again right
// before, because Silo replaces the whole list.
func (s *Syncer) dropPath(ctx context.Context, library silo.Library, name string, report *Report) error {
	libraries, err := s.API.Libraries(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(libraries, func(l silo.Library) bool { return l.ID == library.ID })
	if i < 0 {
		return nil // deleted meanwhile
	}
	paths := slices.DeleteFunc(slices.Clone(libraries[i].Paths), func(p string) bool { return filepath.Clean(p) == name })
	if len(paths) == len(libraries[i].Paths) {
		return nil
	}
	if len(paths) == 0 {
		return errors.New("the plugin's folder is the library's only path; add another one first")
	}
	report.Libraries = append(report.Libraries, name+" taken out of "+library.Name)
	if s.Set.DryRun {
		return nil
	}
	return s.API.SetLibraryPaths(ctx, library.ID, paths)
}

// calendar reads the episodes of every source library, each once.
func (s *Syncer) calendar(ctx context.Context, sources []silo.Library, start, end time.Time) ([]silo.Event, error) {
	seen := map[string]bool{}
	var events []silo.Event
	for _, library := range sources {
		found, err := s.API.Calendar(ctx, library.ID, start, end)
		if err != nil {
			return nil, fmt.Errorf("library %q: %w", library.Name, err)
		}
		for _, ev := range found {
			if !seen[ev.ContentID] {
				seen[ev.ContentID] = true
				events = append(events, ev)
			}
		}
	}
	return events, nil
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

// sync updates the placeholders. Anything it cannot read from Silo stops it
// before the first change.
func (s *Syncer) sync(ctx context.Context, libraries Libraries, report *Report) error {
	if libraries.Own != nil && !libraries.Own.Enabled {
		report.Notes = append(report.Notes, libraries.Own.Name+": the library is turned off, so nothing was changed")
		return nil
	}
	dir, ledger, done, err := s.open(s.dir(), !s.Set.DryRun)
	if err != nil {
		return err
	}
	defer done()

	now := s.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	oldest := today.AddDate(0, 0, -s.Set.KeepDays)
	events, err := s.calendar(ctx, libraries.Sources, oldest, today.AddDate(0, 0, s.Set.DaysAhead))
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
	// The library is made once there is something in it: Silo announces nothing
	// it finds in a new library's first scan.
	if libraries.Own == nil && len(ledger.Entries)+len(writes) > 0 {
		report.Libraries = append(report.Libraries, s.libraryName()+" made")
		if s.Set.DryRun {
			return nil
		}
		if _, err := s.API.CreateLibrary(ctx, s.libraryName(), s.dir(), libraries.model()); err != nil {
			return err
		}
		ledger.Scans = nil // the first scan covers them
		return dir.save(ledger)
	}
	if s.Set.DryRun || libraries.Own == nil {
		return nil
	}
	return s.scan(ctx, dir, &ledger, *libraries.Own)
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
		if err := s.API.Scan(ctx, library.ID, filepath.Join(s.dir(), top)); err != nil {
			errs = append(errs, err)
			failed = append(failed, top)
		} else if !ledger.used(top) {
			ledger.Empty = append(ledger.Empty, top)
		}
	}
	ledger.Scans = failed
	return errors.Join(append(errs, dir.save(*ledger))...)
}

// hasRealFile reports a file of the episode outside the plugin's folder.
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
