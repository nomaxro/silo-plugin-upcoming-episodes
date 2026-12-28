package placeholder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
)

type fakeAPI struct {
	events      []silo.Event
	files       map[string][]string
	hidden      bool
	calendarErr error
	scanErr     error
	series      silo.Series
	scans       []string
	profile     string
	libraries   []silo.Library
	pathCalls   int
	calendars   []string
	requests    map[string][]silo.Request
	requestErr  error
}

func (f *fakeAPI) SetLibraryPaths(_ context.Context, id string, paths []string) error {
	f.pathCalls++
	for i := range f.libraries {
		if f.libraries[i].ID == id {
			f.libraries[i].Paths = paths
		}
	}
	return nil
}

func (f *fakeAPI) CreateLibrary(_ context.Context, name, path string, like silo.Library) (silo.Library, error) {
	made := silo.Library{ID: "50", Name: name, Type: "series", Enabled: true, Paths: []string{path}, Language: like.Language}
	f.libraries = append(f.libraries, made)
	return made, nil
}

func (f *fakeAPI) DeleteLibrary(_ context.Context, id string) error {
	f.libraries = slices.DeleteFunc(f.libraries, func(l silo.Library) bool { return l.ID == id })
	return nil
}

func (f *fakeAPI) Requests(_ context.Context, view string) ([]silo.Request, error) {
	return f.requests[view], f.requestErr
}

func (f *fakeAPI) CreateLocalLibrary(_ context.Context, name, path, language string) error {
	f.libraries = append(f.libraries, silo.Library{ID: "60", Name: name, Type: "mixed", Enabled: true, Paths: []string{path}, Language: language})
	return nil
}

func lib(s *Syncer) string { return filepath.Join(s.Base, "upcoming") }

func (f *fakeAPI) Libraries(context.Context) ([]silo.Library, error) { return f.libraries, nil }
func (f *fakeAPI) PrimaryProfile(context.Context) (string, error)    { return "1", nil }
func (f *fakeAPI) SetProfile(id string)                              { f.profile = id }
func (f *fakeAPI) Profile() string                                   { return f.profile }
func (f *fakeAPI) Calendar(_ context.Context, id string, _, _ time.Time) ([]silo.Event, error) {
	f.calendars = append(f.calendars, id)
	return f.events, f.calendarErr
}
func (f *fakeAPI) Series(context.Context, string) (silo.Series, error) { return f.series, nil }
func (f *fakeAPI) Files(_ context.Context, id string) ([]string, bool, error) {
	return f.files[id], !f.hidden, nil
}
func (f *fakeAPI) Scan(_ context.Context, _ string, path string) error {
	f.scans = append(f.scans, path)
	if path == "" {
		return nil
	}
	if !slices.ContainsFunc(f.libraries, func(l silo.Library) bool { return slices.Contains(l.Paths, filepath.Dir(path)) }) { // as Silo does
		return errors.New("400 outside the library")
	}
	if _, err := os.Stat(path); err != nil { // as Silo does
		return errors.New("400 Path does not exist")
	}
	return f.scanErr
}

const file7 = "Dark Harbor {tvdb-42}/Season 02/Dark Harbor - S02E07.mp4"

func ep(id string, n int, date string) silo.Event {
	return silo.Event{ContentID: id, Type: "episode", Title: "Dark Harbor", SeriesID: "s", Season: 2, Number: n, AirDate: date}
}

func setup(t *testing.T) (*Syncer, *fakeAPI) {
	dir := filepath.Join(t.TempDir(), "upcoming-episodes")
	api := &fakeAPI{files: map[string][]string{}, series: silo.Series{TVDB: "42"},
		libraries: []silo.Library{{ID: "3", Name: "TV", Type: "series", Enabled: true, Paths: []string{"/mnt/media/tv"}}},
		events:    []silo.Event{ep("e6", 6, "2027-01-09"), ep("e7", 7, "2027-01-12")}}
	return &Syncer{API: api, Base: dir, Set: Settings{Language: "ro", DaysAhead: 30, KeepDays: 7},
		Now: func() time.Time { return time.Date(2027, 1, 10, 9, 0, 0, 0, time.Local) }}, api
}

func run(t *testing.T, s *Syncer) Report {
	t.Helper()
	r, err := s.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func want(t *testing.T, what string, got, expected any) {
	t.Helper()
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("%s: got %q, want %q", what, got, expected)
	}
}

func exists(s *Syncer, name string) bool {
	_, err := os.Lstat(filepath.Join(lib(s), name))
	return err == nil
}

func TestCreatesOnlyUpcomingOnceAndScans(t *testing.T) {
	s, api := setup(t)
	want(t, "created", run(t, s).Created, []string{file7})       // e6 aired yesterday
	want(t, "library", api.libraries[1].Paths, []string{lib(s)}) // whose first scan Silo starts by itself
	r := run(t, s)
	if len(r.Created)+len(r.Refreshed)+len(r.Removed) != 0 || len(api.scans) != 0 {
		t.Fatalf("a second run changed something: %+v", r)
	}
}

func TestRemovedWhenRealFileArrives(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.files["e7"] = []string{filepath.Join(lib(s), file7)}
	want(t, "own file is not a real one", len(run(t, s).Removed), 0)
	api.files["e7"] = append(api.files["e7"], "/mnt/media/tv/Dark Harbor/S02E07.mkv")
	want(t, "removed", run(t, s).Removed, []string{file7})
	want(t, "scan", api.scans, []string{filepath.Join(lib(s), "Dark Harbor {tvdb-42}")})
	if exists(s, "Dark Harbor {tvdb-42}/Season 02") || !exists(s, "Dark Harbor {tvdb-42}") {
		t.Fatal("the season folder goes at once, the series folder after its scan")
	}
	run(t, s)
	if exists(s, "Dark Harbor {tvdb-42}") || len(api.scans) != 1 {
		t.Fatal("the empty series folder stays")
	}
}

func TestKeptAfterReleaseThenExpires(t *testing.T) {
	s, _ := setup(t)
	run(t, s)
	s.Now = func() time.Time { return time.Date(2027, 1, 19, 9, 0, 0, 0, time.Local) }
	want(t, "seven days later", len(run(t, s).Removed), 0)
	s.Now = func() time.Time { return time.Date(2027, 1, 20, 9, 0, 0, 0, time.Local) }
	s.API.(*fakeAPI).events = nil
	want(t, "eight days later", run(t, s).Removed, []string{file7})
}

func TestNewDateRedraws(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.events[1].AirDate = "2027-01-19"
	want(t, "refreshed", run(t, s).Refreshed, []string{file7})
	data, _ := os.ReadFile(filepath.Join(lib(s), file7))
	want(t, "card", string(data), "Dark Harbor\nS02E07\nSe lansează pe 19 ianuarie 2027\n")
}

func TestErrorsAndEmptyCalendarDeleteNothing(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.calendarErr = errors.New("down")
	if _, err := s.Run(context.Background()); err == nil || !exists(s, file7) {
		t.Fatal("a failed calendar must stop the run and keep the files")
	}
	api.calendarErr, api.events = nil, nil
	want(t, "empty calendar", len(run(t, s).Removed), 0)
	api.events, api.hidden = []silo.Event{ep("e7", 7, "2027-01-12")}, true
	if _, err := s.Run(context.Background()); err == nil || !exists(s, file7) {
		t.Fatal("hidden paths must stop the run")
	}
}

func TestDroppedEpisodeIsRemoved(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.events = []silo.Event{ep("e8", 8, "2027-01-15")}
	want(t, "removed", run(t, s).Removed, []string{file7})
}

func TestForeignFilesAreNeverTouched(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	full := filepath.Join(lib(s), file7)
	os.WriteFile(full, []byte("a real film"), 0o644)
	api.events[1].AirDate = "2027-01-19"
	run(t, s)
	api.files["e7"] = []string{"/mnt/media/tv/x.mkv"}
	run(t, s)
	data, _ := os.ReadFile(full)
	want(t, "replaced file", string(data), "a real film")

	s, _ = setup(t)
	full = filepath.Join(lib(s), file7)
	os.MkdirAll(filepath.Dir(full), 0o755)
	os.WriteFile(full, []byte("mine"), 0o644)
	want(t, "created over a file", len(run(t, s).Created), 0)
	data, _ = os.ReadFile(full)
	want(t, "existing file", string(data), "mine")
}

func TestSymlinkOutOfFolderIsRefused(t *testing.T) {
	s, _ := setup(t)
	outside := t.TempDir()
	os.MkdirAll(lib(s), 0o755)
	os.Symlink(outside, filepath.Join(lib(s), "Dark Harbor {tvdb-42}"))
	s.Run(context.Background())
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatal("wrote outside the placeholder folder")
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	s, api := setup(t)
	s.Set.DryRun = true
	want(t, "created", run(t, s).Created, []string{file7})
	if _, err := os.Lstat(s.Base); err == nil || len(api.scans) != 0 || len(api.libraries) != 1 {
		t.Fatal("a dry run wrote, scanned or changed the library")
	}
}

func TestFailedScanIsRetried(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.events[1].AirDate = "2027-01-19"
	api.scanErr = errors.New("busy")
	if _, err := s.Run(context.Background()); err == nil {
		t.Fatal("the scan error was lost")
	}
	api.scanErr = nil
	run(t, s)
	want(t, "scans", len(api.scans), 2)
	run(t, s)
	want(t, "scans after success", len(api.scans), 2)
}

func TestOverlappingLibraryPathIsRefused(t *testing.T) {
	s, api := setup(t)
	for _, p := range []string{s.Base, filepath.Dir(s.Base), filepath.Join(s.Base, "library-9")} {
		api.libraries[0].Paths = []string{"/mnt/media/tv", p}
		if _, err := s.Run(context.Background()); err == nil {
			t.Fatal(p + " was accepted")
		}
	}
}

func TestMakesItsLibraryOnce(t *testing.T) {
	s, api := setup(t)
	api.libraries[0].Language = "ro"
	events := api.events
	api.events = nil
	run(t, s)
	want(t, "libraries with nothing upcoming", len(api.libraries), 1)
	api.events = events
	run(t, s)
	run(t, s)
	want(t, "libraries", len(api.libraries), 2)
	want(t, "language", api.libraries[1].Language, "ro")
	want(t, "the person's library", api.libraries[0].Paths, []string{"/mnt/media/tv"})
	want(t, "path changes", api.pathCalls, 0)
}

func TestReadsEverySeriesLibraryOnce(t *testing.T) {
	s, api := setup(t)
	api.libraries = append(api.libraries, silo.Library{ID: "4", Type: "movies", Enabled: true, Paths: []string{"/m"}},
		silo.Library{ID: "5", Type: "series", Enabled: true, Paths: []string{"/anime"}}, silo.Library{ID: "6", Type: "series", Paths: []string{"/off"}})
	run(t, s)
	want(t, "calendars", api.calendars, []string{"3", "5"})
	run(t, s) // its own library is not a source
	want(t, "calendars", api.calendars, []string{"3", "5", "3", "5"})
}

func TestLibraryTurnedOffIsLeftAlone(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.libraries[1].Enabled = false
	api.events = []silo.Event{ep("e8", 8, "2027-01-15")}
	r := run(t, s)
	if len(r.Notes) != 1 || len(r.Created)+len(r.Removed) != 0 {
		t.Fatalf("%+v", r)
	}
}

// old puts a placeholder where version 0.2 kept it.
func old(t *testing.T, s *Syncer, api *fakeAPI) string {
	t.Helper()
	name := filepath.Join(s.Base, "library-3")
	os.MkdirAll(filepath.Join(name, filepath.Dir(file7)), 0o755)
	os.WriteFile(filepath.Join(name, file7), []byte("old"), 0o644)
	root, _ := os.OpenRoot(name)
	defer root.Close()
	if err := (folder{root}).save(Ledger{Entries: map[string]Entry{"e7": {Path: file7, SHA256: sum([]byte("old")), AirDate: "2027-01-12"}}}); err != nil {
		t.Fatal(err)
	}
	api.libraries[0].Paths = append(api.libraries[0].Paths, name)
	return name
}

func TestMovesOutOfThePersonsLibrary(t *testing.T) {
	s, api := setup(t)
	name := old(t, s, api)
	r := run(t, s)
	want(t, "removed", r.Removed, []string{file7})
	want(t, "created", r.Created, []string{file7})
	want(t, "the person's library", api.libraries[0].Paths, []string{"/mnt/media/tv"})
	want(t, "own library", api.libraries[1].Paths, []string{lib(s)})
	want(t, "scans", api.scans, []string{""})
	if _, err := os.Lstat(name); err == nil {
		t.Fatal("the old folder stays")
	}
	r = run(t, s)
	want(t, "second run", len(r.Created)+len(r.Removed)+len(r.Libraries), 0)
}

func TestMoveKeepsAForeignFileListed(t *testing.T) {
	s, api := setup(t)
	name := old(t, s, api)
	os.WriteFile(filepath.Join(name, "film.mkv"), []byte("mine"), 0o644)
	run(t, s)
	want(t, "paths", len(api.libraries[0].Paths), 2)
	if _, err := os.Lstat(filepath.Join(name, "film.mkv")); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveAllUndoesEverything(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	s.Set.RemoveAll, s.Set.DryRun = true, true
	want(t, "announced", run(t, s).Removed, []string{file7})
	want(t, "dry run keeps the file", exists(s, file7), true)
	want(t, "dry run keeps the library", len(api.libraries), 2)
	s.Set.DryRun = false
	run(t, s)
	want(t, "libraries", len(api.libraries), 1)
	if _, err := os.Lstat(s.Base); err == nil {
		t.Fatal("the folder stays")
	}
	run(t, s) // again, with nothing left
}

func TestRemoveAllKeepsALibraryWithOtherContent(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	os.WriteFile(filepath.Join(lib(s), file7), []byte("a real film"), 0o644)
	s.Set.RemoveAll = true
	run(t, s)
	want(t, "file", exists(s, file7), true)
	want(t, "libraries", len(api.libraries), 2)

	s, api = setup(t)
	run(t, s)
	api.libraries[1].Paths = append(api.libraries[1].Paths, "/mnt/media/more")
	s.Set.RemoveAll = true
	run(t, s)
	want(t, "paths", api.libraries[1].Paths, []string{"/mnt/media/more"})
}

func TestSeriesWithoutIDIsSkipped(t *testing.T) {
	s, api := setup(t)
	api.series = silo.Series{TVDB: "../x"}
	r := run(t, s)
	if len(r.Created) != 0 || len(r.Notes) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestNames(t *testing.T) {
	want(t, "slashes", safeName("../a/b: c?."), "a b c")
	want(t, "empty", safeName("???"), "Series")
	if n := safeName(strings.Repeat("ț", 200)); len(n) > 100 {
		t.Fatal("too long")
	}
}

func TestTwoSeasonsLeaveNoFolders(t *testing.T) {
	s, api := setup(t)
	next := ep("n1", 1, "2027-01-14")
	next.Season = 3
	api.events = append(api.events, next)
	run(t, s)
	for _, id := range []string{"e7", "n1"} {
		api.files[id] = []string{"/mnt/media/tv/" + id + ".mkv"}
	}
	want(t, "removed", len(run(t, s).Removed), 2)
	os.Mkdir(filepath.Join(lib(s), "Dark Harbor {tvdb-42}/Season 02"), 0o755) // left behind
	run(t, s)
	if exists(s, "Dark Harbor {tvdb-42}") {
		t.Fatal("an empty folder stays")
	}
}

// Version 0.3 wrote videos; an update must turn them into plain text.
func TestReplacesAVideoOfAnOlderVersion(t *testing.T) {
	s, _ := setup(t)
	run(t, s)
	root, _ := os.OpenRoot(lib(s))
	defer root.Close()
	dir := folder{root}
	ledger, _ := dir.load()
	entry := ledger.Entries["e7"]
	entry.Text, entry.SHA256 = "Dark Harbor | S01E07 | Se lansează pe 12 ianuarie 2027", sum([]byte("a video"))
	ledger.Entries["e7"] = entry
	os.WriteFile(filepath.Join(lib(s), file7), []byte("a video"), 0o644)
	if err := dir.save(ledger); err != nil {
		t.Fatal(err)
	}
	want(t, "refreshed", run(t, s).Refreshed, []string{file7})
	data, _ := os.ReadFile(filepath.Join(lib(s), file7))
	want(t, "text", strings.HasSuffix(string(data), "Se lansează pe 12 ianuarie 2027\n"), true)
	want(t, "again", len(run(t, s).Refreshed), 0)
}
