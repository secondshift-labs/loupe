package cli

import (
	"context"
	"testing"
)

// With no data root, nothing follows a command, and nothing is said.
func TestAfterCommandWithoutADataRoot(t *testing.T) {
	deps, streams := testDeps(t, nil)
	deps.Version = "0.19.0"
	deps.Getenv = func(string) string { return "" }
	afterCommand(context.Background(), deps)
	if got := streams.stderr.String(); got != "" {
		t.Errorf("stderr = %q", got)
	}
}

func TestInstallationToken(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"GH_TOKEN": "ghs_x"}, true},
		{map[string]string{"GITHUB_TOKEN": "ghs_x"}, true},
		{map[string]string{"GH_TOKEN": "gho_x", "GITHUB_TOKEN": "ghp_x"}, false},
		{nil, false},
	} {
		if got := installationToken(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("installationToken(%v) = %v, want %v", c.env, got, c.want)
		}
	}
}
