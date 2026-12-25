package imagefile

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// on makes paths work as on Windows, or as elsewhere, until the test ends.
func on(t *testing.T, isWindows bool) {
	t.Helper()
	before := windows
	windows = isWindows
	t.Cleanup(func() { windows = before })
}

func TestClean(t *testing.T) {
	tests := []struct {
		name, path string
		windows    bool
		want       string
	}{
		{"escaped space", `/home/kim/my\ cat.png`, false, "/home/kim/my cat.png"},
		{"quoted", `'/home/kim/my cat.png'`, false, "/home/kim/my cat.png"},
		{"file url", "file:///home/kim/my%20cat.png", false, "/home/kim/my cat.png"},
		{"windows", `C:\Users\kim\cat.png`, true, `C:\Users\kim\cat.png`},
		{"windows quoted", `"C:\Users\kim\my cat.png"`, true, `C:\Users\kim\my cat.png`},
		{"windows file url", "file:///C:/Users/kim/my%20cat.png", true, "C:/Users/kim/my cat.png"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			on(t, tt.windows)
			if got, err := Clean(tt.path); err != nil || got != tt.want {
				t.Errorf("Clean(%q) = %q, %v, want %q", tt.path, got, err, tt.want)
			}
		})
	}
}

func TestSplit(t *testing.T) {
	tests := []struct {
		path      string
		windows   bool
		dir, name string
	}{
		{"~/pics/cat.png", false, "~/pics/", "cat.png"},
		{`~/my\ cat.png`, false, "~/", `my\ cat.png`},
		{`C:\pics\cat.png`, true, `C:\pics\`, "cat.png"},
		{`C:\pics/cat.png`, true, `C:\pics/`, "cat.png"},
	}

	for _, tt := range tests {
		on(t, tt.windows)
		if dir, name := Split(tt.path); dir != tt.dir || name != tt.name {
			t.Errorf("Split(%q) = %q, %q, want %q, %q", tt.path, dir, name, tt.dir, tt.name)
		}
	}
}

func TestDroppedAndCompletions(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"my cat.png", "dog.png", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{dir + `/my\ cat.png`, dir + "/dog.png"}
	typed := dir + `/my\ c`
	if windows {
		want = []string{`"` + dir + `\my cat.png"`, dir + `\dog.png`}
		typed = dir + `\my c`
	}

	if got := Dropped(want[0] + " " + want[1]); !slices.Equal(got, want) {
		t.Errorf("Dropped() = %q, want %q", got, want)
	}

	if got := Completions(typed); !slices.Equal(got, []string{"my cat.png"}) {
		t.Errorf("Completions() = %q, want the cat", got)
	}
}
