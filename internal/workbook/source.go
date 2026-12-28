package workbook

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// sourceFile identifies the file a workbook was read from, so a save can tell
// whether something else changed it in the meantime.
type sourceFile struct {
	path     string
	size     int64
	modified time.Time
}

func describeSource(filePath string) (sourceFile, error) {
	// A save replaces the file itself, never a link that points to it.
	resolved, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		return sourceFile{}, fmt.Errorf("%w: %w", ErrNotWorkbook, err)
	}
	absolute, err := filepath.Abs(resolved)
	if err != nil {
		return sourceFile{}, fmt.Errorf("%w: %w", ErrNotWorkbook, err)
	}

	information, err := os.Stat(absolute)
	if err != nil {
		return sourceFile{}, fmt.Errorf("%w: %w", ErrNotWorkbook, err)
	}

	return sourceFile{path: absolute, size: information.Size(), modified: information.ModTime()}, nil
}

func (source sourceFile) unchanged() (os.FileInfo, bool) {
	information, err := os.Stat(source.path)
	if err != nil {
		return nil, false
	}

	return information, information.Size() == source.size && information.ModTime().Equal(source.modified)
}
