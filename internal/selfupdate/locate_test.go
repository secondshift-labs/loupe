package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// mise's markers, as its guide for tools that update themselves names them, make an install mise's in any
// directory and either layout, when the marker's backend is loupe's. The name in the marker goes into a command a
// person runs, so only a tool's name is kept.
func TestLocateKnowsMiseByItsMarker(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		tool, bin, file, marker string
		// want is the Unsupported tool, or no text for a loupe that Locate hands back.
		want string
	}{
		"an alias":               {"tools/loupe-1a2b3c", "0.21.0/loupe", ".mise.backend.toml", "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n", "loupe"},
		"the identity layout":    {"installs/loupe-hlencrst", "loupe", ".mise-install.toml", "requested_as = \"loupe\"\n\n[identity]\nbackend = \"github:secondshift-labs/loupe\"\n", "loupe"},
		"the old repository":     {"tools/loupe", "0.21.0/loupe", ".mise.backend.toml", "short = \"loupe\"\nfull = \"github:eriksaulnier/loupe\"\n", OldMiseTool},
		"a name that is no tool": {"tools/loupe", "0.21.0/loupe", ".mise.backend.toml", "short = \"loupe; touch pwned\"\nfull = \"github:secondshift-labs/loupe\"\n", MiseTool},
		"another tool's install": {"installs/node", "22.1.0/bin/loupe", ".mise.backend.toml", "short = \"node\"\nfull = \"core:node\"\n", ""},
		"a pipe in its place":    {"piped", "0.21.0/loupe", ".mise.backend.toml", "", ""},
		// GitHub reads a repository's name in any case, and mise keeps the case it was given.
		"a backend in another case": {"tools/loupe", "0.21.0/loupe", ".mise.backend.toml", "short = \"loupe\"\nfull = \"github:SecondShift-Labs/Loupe\"\n", "loupe"},
		// A repository whose name starts as loupe's is another tool.
		"a repository that starts as loupe's": {"tools/loupe-helper", "1.0.0/loupe", ".mise.backend.toml", "full = \"github:secondshift-labs/loupe-helper\"\n", ""},
		// Another tool's marker does not make a binary under mise's installs loupe's to write: the path still refuses.
		"another tool's install under mise's folder": {"mise/installs/node", "22.1.0/bin/loupe", ".mise.backend.toml", "short = \"node\"\nfull = \"core:node\"\n", MiseTool},
		// A marker with no backend says nothing, and the look goes on, to the path.
		"a marker with no backend":                     {"tools/loupe", "0.21.0/loupe", ".mise.backend.toml", "short = \"loupe\"\n", ""},
		"a marker with no backend under mise's folder": {"mise/installs/loupe", "0.21.0/loupe", ".mise.backend.toml", "short = \"loupe\"\n", MiseTool},
		"a marker with no name":                        {"tools/loupe", "0.21.0/loupe", ".mise.backend.toml", "full = \"github:secondshift-labs/loupe\"\n", MiseTool},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := filepath.Join(t.TempDir(), c.tool)
			path := filepath.Join(root, c.bin)

			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(path, nil, 0o755); err != nil {
				t.Fatal(err)
			}

			marker := filepath.Join(root, c.file)
			if c.marker == "" {
				if err := unix.Mkfifo(marker, 0o600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(marker, []byte(c.marker), 0o644); err != nil {
				t.Fatal(err)
			}

			got, err := Locate(func() (string, error) { return path, nil })

			var unsupported *Unsupported

			switch {
			case c.want == "" && err != nil:
				t.Errorf("Locate() = %q, %v, want the binary handed back", got, err)
			case c.want != "" && (!errors.As(err, &unsupported) || unsupported.Reason != "mise" || unsupported.Tool != c.want):
				t.Errorf("Locate() = %q, %v, want a mise refusal for %q", got, err, c.want)
			}
		})
	}
}

// A marker with no backend says nothing, so loupe's own marker above it still decides.
func TestLocateLooksPastAMarkerWithNoBackend(t *testing.T) {
	t.Parallel()

	top := t.TempDir()
	path := filepath.Join(top, "tools", "loupe", "0.21.0", "loupe")

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}

	for dir, marker := range map[string]string{
		filepath.Join(top, "tools", "loupe"):           "short = \"loupe\"\n",
		filepath.Join(top, "tools", "loupe", "0.21.0"): "full = \"nonsense:node\"\n",
		filepath.Join(top, "tools"):                    "short = \"lp\"\nfull = \"github:secondshift-labs/loupe\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, ".mise.backend.toml"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	_, err := Locate(func() (string, error) { return path, nil })

	var unsupported *Unsupported
	if !errors.As(err, &unsupported) || unsupported.Tool != "lp" {
		t.Errorf("Locate() = %v, want a mise refusal for lp, the marker above the ones with no backend and no backend's kind", err)
	}
}
