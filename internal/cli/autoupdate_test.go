package cli

import "testing"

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
