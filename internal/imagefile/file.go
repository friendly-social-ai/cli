// Package imagefile reads image files that the user picks for posts.
package imagefile

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// MaxBytes limits the size of an uploaded image, same as web.
const MaxBytes = 5_000_000

// Inspect checks that f is a png, jpeg or gif within limit bytes and returns its size and dimensions. It reads the
// start of f.
func Inspect(f *os.File, limit int64) (int64, image.Config, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, image.Config{}, fmt.Errorf("failed to read image: %w", err)
	}

	if info.Size() > limit {
		return 0, image.Config{}, fmt.Errorf("image is %.1f MB, over the %d MB limit", float64(info.Size())/1_000_000, limit/1_000_000)
	}

	config, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, image.Config{}, fmt.Errorf("not a png, jpeg or gif image")
	}

	return info.Size(), config, nil
}

// Describe returns a line about the image at a typed path, like photo.png · 1.2 MB · 800x600.
// It returns "" while path isn't a file, and the reason when the file isn't an image within limit bytes.
func Describe(path string, limit int64) (string, error) {
	path, err := Clean(path)
	if err != nil {
		return "", nil
	}

	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", nil
	}

	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open image: %w", err)
	}
	defer f.Close() //nolint:errcheck

	size, config, err := Inspect(f, limit)
	if err != nil {
		return "", err
	}

	weight := fmt.Sprintf("%d KB", max(size/1000, 1))
	if size >= 1_000_000 {
		weight = fmt.Sprintf("%.1f MB", float64(size)/1_000_000)
	}

	return fmt.Sprintf("%s · %s · %dx%d", filepath.Base(path), weight, config.Width, config.Height), nil
}

// Clean turns path typed or dropped onto the terminal into a file path, removing quotes, shell escapes and
// file:// prefix, and expanding ~.
func Clean(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("enter a path to an image")
	}

	if n := len(path); n >= 2 && (path[0] == '\'' || path[0] == '"') && path[n-1] == path[0] {
		path = path[1 : n-1]
	} else {
		var b strings.Builder
		escaped := false
		for _, r := range path {
			if r == '\\' && !escaped {
				escaped = true
				continue
			}

			escaped = false
			b.WriteRune(r)
		}

		path = b.String()
	}

	if strings.HasPrefix(path, "file://") {
		u, err := url.Parse(path)
		if err != nil {
			return "", fmt.Errorf("invalid file url: %w", err)
		}

		path = u.Path
	}

	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("failed to expand ~: %w", err)
		}

		path = filepath.Join(home, path[1:])
	}

	return path, nil
}

// imageExts are extensions of files the path prompt completes.
var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true}

// Completions returns the entries in the directory of typed path whose names start with its last part, ignoring case.
// It lists directories with a trailing slash and png, jpeg or gif files, sorted by name. Hidden entries show once the
// last part starts with a dot.
func Completions(typed string) []string {
	i := strings.LastIndex(typed, "/") + 1
	prefix := strings.ToLower(strings.ReplaceAll(typed[i:], `\`, ""))
	dir := "."
	if i > 0 {
		var err error
		if dir, err = Clean(typed[:i]); err != nil {
			return nil
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var found []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(strings.ToLower(name), prefix) || strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".") {
			continue
		}

		isDir := entry.IsDir()
		// a symlink counts as what it points to
		if entry.Type()&fs.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(dir, name))
			isDir = err == nil && info.IsDir()
		}

		switch {
		case isDir:
			found = append(found, name+"/")
		case imageExts[strings.ToLower(filepath.Ext(name))]:
			found = append(found, name)
		}
	}

	slices.SortFunc(found, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})

	return found
}

// Dropped returns the paths of image files dropped onto the terminal, or nil when text is anything else.
// Terminals paste dropped files as absolute paths separated by spaces or new lines, with spaces inside them escaped
// or quoted. A single path with bare spaces counts too.
func Dropped(text string) []string {
	for _, paths := range [][]string{{text}, splitPaths(text)} {
		if len(paths) > 0 && !slices.ContainsFunc(paths, func(path string) bool { return !isImageFile(path) }) {
			return paths
		}
	}

	return nil
}

// splitPaths splits text at spaces outside quotes and escapes. The paths keep their quotes and escapes for Clean.
func splitPaths(text string) []string {
	var paths []string
	var path strings.Builder
	var quote rune
	escaped := false
	for _, r := range text {
		switch {
		case escaped:
			escaped = false
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\\':
			escaped = true
		case r == '\'' || r == '"':
			quote = r
		case unicode.IsSpace(r):
			if path.Len() > 0 {
				paths = append(paths, path.String())
				path.Reset()
			}

			continue
		}

		path.WriteRune(r)
	}

	if path.Len() > 0 {
		paths = append(paths, path.String())
	}

	return paths
}

// isImageFile reports whether text is an absolute path to a file with a png, jpeg or gif extension.
func isImageFile(text string) bool {
	path, err := Clean(text)
	if err != nil || !filepath.IsAbs(path) || !imageExts[strings.ToLower(filepath.Ext(path))] {
		return false
	}

	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
