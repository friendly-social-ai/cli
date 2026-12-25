// Package store keeps the files of the app, like the login and drafts, in its folder of the user cache.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Path returns the path of file or folder name in the folder of the app.
func Path(name string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("failed to get user cache dir: %w", err)
	}

	return filepath.Join(dir, "friendly", name), nil
}

// Save writes data to file name as JSON, readable only by the user. It replaces the file in one step, so a crash can't
// leave half of it.
func Save(name string, data any) error {
	path, err := Path(name)
	if err != nil {
		return err
	}

	content, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal %s: %w", name, err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("failed to create save folder: %w", err)
	}

	f, err := os.CreateTemp(filepath.Dir(path), "tmp-*")
	if err != nil {
		return fmt.Errorf("failed to save %s: %w", name, err)
	}

	_, err = f.Write(content)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}

	if err != nil {
		return fmt.Errorf("failed to save %s: %w", name, errors.Join(err, os.Remove(f.Name())))
	}

	return nil
}

// Load reads file name into data. A missing file leaves data as it is.
func Load(name string, data any) error {
	path, err := Path(name)
	if err != nil {
		return err
	}

	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err == nil {
		err = json.Unmarshal(content, data)
	}

	if err != nil {
		return fmt.Errorf("failed to load %s: %w", name, err)
	}

	return nil
}

// Match returns the names of the files that match pattern.
func Match(pattern string) ([]string, error) {
	dir, err := Path("")
	if err != nil {
		return nil, err
	}

	return fs.Glob(os.DirFS(dir), pattern)
}

// Remove deletes the files that match pattern.
func Remove(pattern string) error {
	names, err := Match(pattern)
	for _, name := range names {
		path, e := Path(name)
		if e == nil {
			e = os.Remove(path)
		}

		if !errors.Is(e, fs.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}

	return err
}
