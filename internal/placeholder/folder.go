package placeholder

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
)

const ledgerName = ".silo-upcoming-episodes.json"

// Entry is one file the plugin wrote.
type Entry struct {
	Path    string `json:"path"` // relative to the folder, with slashes
	SHA256  string `json:"sha256"`
	AirDate string `json:"air_date,omitempty"`
	Text    string `json:"text"` // what the card says; a change redraws it
}

// Ledger records every file the plugin wrote. Nothing outside it is ever
// changed or deleted.
type Ledger struct {
	Entries map[string]Entry `json:"entries"` // by episode content id, or by requested title and file
	Scans   []string         `json:"scans"`   // changed series folders Silo has not been asked to scan yet
	Empty   []string         `json:"empty"`   // scanned series folders left without a file, to remove on the next run
}

// folder is one library's placeholder folder. os.Root keeps every operation
// inside it, symbolic links included. The root is nil when a dry run or a
// cleanup finds no folder; its list is empty then.
type folder struct{ root *os.Root }

func (f folder) exists(name string) bool {
	if f.root == nil {
		return false
	}
	_, err := f.root.Lstat(name)
	return err == nil
}

func (f folder) load() (Ledger, error) {
	ledger := Ledger{Entries: map[string]Entry{}}
	data, err := f.root.ReadFile(ledgerName)
	if errors.Is(err, fs.ErrNotExist) {
		return ledger, nil
	}
	if err != nil {
		return ledger, err
	}
	if err := json.Unmarshal(data, &ledger); err != nil {
		return ledger, fmt.Errorf("the plugin's list %s is damaged: %w", ledgerName, err)
	}
	if ledger.Entries == nil {
		ledger.Entries = map[string]Entry{}
	}
	return ledger, nil
}

func (f folder) save(ledger Ledger) error {
	data, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	return f.replace(ledgerName, data)
}

func (f folder) replace(name string, data []byte) error {
	tmp := path.Join(path.Dir(name), ".tmp-"+path.Base(name))
	if err := f.root.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return f.root.Rename(tmp, name)
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

type state int

const (
	absent state = iota
	ours
	foreign // present, but not what the plugin wrote
)

func (f folder) state(entry Entry) (state, error) {
	info, err := f.root.Lstat(entry.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return absent, nil
	}
	if err != nil {
		return foreign, err
	}
	// A placeholder is far below 16 MiB: do not read a film to learn it is not one.
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return foreign, nil
	}
	data, err := f.root.ReadFile(entry.Path)
	if err != nil {
		return foreign, err
	}
	if sum(data) != entry.SHA256 {
		return foreign, nil
	}
	return ours, nil
}

// remove deletes a file the plugin wrote and its season folder once empty.
// The series folder stays for now: Silo only scans a path that exists.
func (f folder) remove(entry Entry) error {
	if err := f.root.Remove(entry.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if season := path.Dir(entry.Path); season != seriesFolder(entry.Path) {
		_ = f.root.Remove(season) // fails, as it should, unless empty
	}
	return nil
}

// removeEmpty deletes a series folder and its season folders, where empty.
// Removing a folder that holds anything fails, which is the point.
func (f folder) removeEmpty(top string) {
	seasons, _ := fs.ReadDir(f.root.FS(), top)
	for _, season := range seasons {
		if season.IsDir() {
			_ = f.root.Remove(path.Join(top, season.Name()))
		}
	}
	_ = f.root.Remove(top)
}

// seriesFolder is the top folder of an entry's path.
func seriesFolder(file string) string {
	top, _, _ := strings.Cut(file, "/")
	return top
}

// queueScan adds the series folder of a changed file, once.
func (l *Ledger) queueScan(file string) {
	if top := seriesFolder(file); !slices.Contains(l.Scans, top) {
		l.Scans = append(l.Scans, top)
	}
}

// used reports whether a series folder still holds a file of the plugin.
func (l *Ledger) used(top string) bool {
	for _, entry := range l.Entries {
		if seriesFolder(entry.Path) == top {
			return true
		}
	}
	return false
}

var (
	digits = regexp.MustCompile(`^[0-9]+$`)
	imdbID = regexp.MustCompile(`^tt[0-9]+$`)
)

// idTag is the provider tag that ties the folder to the series Silo has.
func idTag(s silo.Series) string {
	switch {
	case digits.MatchString(s.TVDB):
		return "{tvdb-" + s.TVDB + "}"
	case digits.MatchString(s.TMDB):
		return "{tmdb-" + s.TMDB + "}"
	case imdbID.MatchString(s.IMDB):
		return "{imdb-" + s.IMDB + "}"
	}
	return ""
}

// safeName makes a title usable as one folder name on any filesystem.
func safeName(title string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|{}[]`, r) {
			return ' '
		}
		return r
	}, title)
	name = strings.Trim(strings.Join(strings.Fields(name), " "), ". ")
	if runes := []rune(name); len(runes) > 50 {
		name = strings.TrimSpace(string(runes[:50]))
	}
	if name == "" {
		name = "Series"
	}
	return name
}

func filePath(title, tag string, season, number int) string {
	name := safeName(title)
	return fmt.Sprintf("%s %s/Season %02d/%s - S%02dE%02d.mp4", name, tag, season, name, season, number)
}
