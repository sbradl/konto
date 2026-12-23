package journal

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sbradl/konto/internal/domain"
)

// skeleton is a new journal: the declarations konto's own writes rely on, so
// the journal passes every hledger check from the start.
func skeleton() string {
	clearing := domain.Declaration{Source: domain.SourceClearing}.Comment()

	return strings.Join([]string{
		"decimal-mark ,", "commodity 1.000,00 EUR", domain.DeclareAccount(domain.OpeningBalanceAccount, "").Line(),
		domain.DeclareAccount(domain.ClearingAccount, clearing).Line(),
		domain.DeclareTag(domain.KontoTag).Line(), domain.DeclareTag(domain.RuleTag).Line(), "",
	}, "\n")
}

const (
	dirMode  = 0o750
	fileMode = 0o644
)

// File is the main journal file on disk, with the year files beside it (ADR 0013).
type File struct {
	path  string
	today func() time.Time // decides which years are the window
}

// NewFile returns the journal file at path, its window counted from the day today returns.
func NewFile(path string, today func() time.Time) File { return File{path: path, today: today} }

// Exists reports whether the journal file is there.
func (f File) Exists() (bool, error) {
	_, err := os.Stat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("checking %s: %w", f.path, err)
	}

	return true, nil
}

// Create writes the skeleton journal, making parent directories as needed, and
// an empty categories.rules beside it. It never overwrites an existing journal
// or rules file.
func (f File) Create() error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	if err := writeNew(f.path, skeleton()); err != nil {
		return err
	}

	return touch(f.RulesPath())
}

// Window is what hledger is given: the main journal plus last year's and this year's file when they
// exist, oldest first (ADR 0013), but not one the main journal includes itself, or hledger would read it
// twice. Files of older years stay on disk, unloaded.
func (f File) Window() []string {
	included := map[string]bool{}
	_ = readSource(f.path, included, new([]*source)) // a journal that cannot be read fails in hledger, which says why
	files := []string{f.path}
	for _, path := range f.windowYears() {
		if !included[path] {
			files = append(files, path)
		}
	}

	return files
}

// windowYears are the files of last year and this year that exist, oldest first.
func (f File) windowYears() []string {
	var files []string
	for year := f.firstYear(); year <= f.thisYear(); year++ {
		if path := f.yearPath(year); isFile(path) {
			files = append(files, path)
		}
	}

	return files
}

// firstYear and thisYear bound the window: last year and this year.
func (f File) firstYear() int { return f.today().Year() - 1 }
func (f File) thisYear() int  { return f.today().Year() }

// yearPath is where the transactions of a year live.
func (f File) yearPath(year int) string {
	return filepath.Join(filepath.Dir(f.path), fmt.Sprintf("%04d.journal", year))
}

// yearsOnDisk are the years that have a year file beside the journal, loaded or not, oldest first.
func (f File) yearsOnDisk() []int {
	pattern := filepath.Join(filepath.Dir(f.path), "[0-9][0-9][0-9][0-9].journal")
	paths, _ := filepath.Glob(pattern) // only a bad pattern errs
	years := make([]int, 0, len(paths))
	for _, path := range paths {
		if isFile(path) {
			year, _ := strconv.Atoi(strings.TrimSuffix(filepath.Base(path), ".journal")) // the glob has four digits
			years = append(years, year)
		}
	}
	slices.Sort(years)

	return years
}

func isFile(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.Mode().IsRegular()
}

// writeNew creates path with content, failing if it already exists.
func writeNew(path, content string) error {
	//nolint:gosec // path derives from the configured journal
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	_, writeErr := file.WriteString(content)

	return errors.Join(writeErr, file.Close())
}

// touch makes sure a file exists at path, leaving its content alone.
func touch(path string) error {
	//nolint:gosec // path derives from the configured journal
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, fileMode)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}

	return file.Close() //nolint:wrapcheck // closing a file we just opened; the path is not in play
}
