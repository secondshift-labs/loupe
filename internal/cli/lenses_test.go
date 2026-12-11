package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/draft"
)

func TestAddAndEditCarryLensesThroughShow(t *testing.T) {
	home, dir := sendBackRun(t)
	code, env, s := execIn(t, home, `{"title": "Lensed", "body": "Evidence.", "general": true, "lenses": ["security", "correctness", "security"]}`, "add", "--from", "-")
	if code != 0 {
		t.Fatalf("add: exit %d envelope %v stderr %q", code, env, s.stderr.String())
	}
	d, err := draft.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Findings[2].Lenses; !reflect.DeepEqual(got, []string{"security", "correctness"}) {
		t.Fatalf("stored lenses %#v", got)
	}

	code, env, _ = execIn(t, home, "", "show")
	findings, _ := env["findings"].([]any)
	if code != 0 || len(findings) != 3 {
		t.Fatalf("show: exit %d envelope %v", code, env)
	}
	var shown any
	for _, f := range findings {
		if f := f.(map[string]any); f["id"] == "f-003" {
			shown = f["lenses"]
		}
	}
	if !reflect.DeepEqual(shown, []any{"security", "correctness"}) {
		t.Fatalf("show --json lenses %#v", shown)
	}

	deps, st := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1", "LANG": "en_US.UTF-8"})
	if code := Execute(deps, []string{"show", "--run", "o/r#1"}); code != 0 {
		t.Fatalf("show: exit %d stderr %q", code, st.stderr.String())
	}
	if got := st.stdout.String(); !strings.Contains(got, "lenses security · correctness") {
		t.Fatalf("show text has no lenses:\n%s", got)
	}

	code, env, s = execIn(t, home, `{"lenses": null}`, "edit", "f-003", "--from", "-")
	if code != 0 {
		t.Fatalf("edit: exit %d envelope %v stderr %q", code, env, s.stderr.String())
	}
	if d, err = draft.Load(dir); err != nil || d.Findings[2].Lenses != nil {
		t.Fatalf("lenses after clearing %#v, err %v", d.Findings[2].Lenses, err)
	}
}

// The lenses join with the glyph set's separator, so a terminal that draws ASCII never gets a middle dot.
func TestShowJoinsLensesWithTheTiersSeparator(t *testing.T) {
	home, _ := sendBackRun(t)
	if code, env, s := execIn(t, home, `{"title": "Lensed", "body": "Evidence.", "general": true, "lenses": ["security", "correctness"]}`, "add", "--from", "-"); code != 0 {
		t.Fatalf("add: exit %d envelope %v stderr %q", code, env, s.stderr.String())
	}
	if code, env, s := execIn(t, home, `{"summary": "A look.", "lenses": ["api", "tests"]}`, "summary", "--from", "-", "--expect-findings", "3"); code != 0 {
		t.Fatalf("summary: exit %d envelope %v stderr %q", code, env, s.stderr.String())
	}
	deps, st := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1", "LC_ALL": "C"})
	if code := Execute(deps, []string{"show", "--run", "o/r#1"}); code != 0 {
		t.Fatalf("show: exit %d stderr %q", code, st.stderr.String())
	}
	got := st.stdout.String()
	for _, want := range []string{"lenses api - tests", "lenses security - correctness"} {
		if !strings.Contains(got, want) {
			t.Errorf("show text lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "·") {
		t.Errorf("show text holds a middle dot under LC_ALL=C:\n%s", got)
	}
}

func TestAddRefusesABadLensWithInput(t *testing.T) {
	home, dir := sendBackRun(t)
	before := draftVersion(t, dir)
	code, env, _ := execIn(t, home, `{"title": "Bad", "body": "Evidence.", "general": true, "lenses": ["Security"]}`, "add", "--from", "-")
	if errObj := errorOf(env); code != 1 || errObj["code"] != "input" || !strings.Contains(errObj["message"].(string), `lenses[0] "Security"`) {
		t.Fatalf("exit %d envelope %v", code, env)
	}
	if after := draftVersion(t, dir); after != before {
		t.Fatalf("version moved from %d to %d", before, after)
	}
}

// A reviewer that also runs against older releases checks the help for this word before it sends the field.
func TestAddAndEditHelpNameLenses(t *testing.T) {
	for _, cmd := range []string{"add", "edit"} {
		deps, s := testDeps(t, map[string]string{"NO_COLOR": "1"})
		if code := Execute(deps, []string{cmd, "--help"}); code != 0 {
			t.Fatalf("%s --help: exit %d", cmd, code)
		}
		if got := s.stdout.String(); !strings.Contains(got, "lenses") || !strings.Contains(got, draft.LensPattern) {
			t.Fatalf("%s --help does not describe lenses:\n%s", cmd, got)
		}
	}
}

// A draft edited by hand can hold any text in a lens, so show escapes it as it escapes every other cell.
func TestShowEscapesAHandEditedLens(t *testing.T) {
	home, dir := sendBackRun(t)
	if _, err := draft.Mutate(dir, "test", nil, func(string) string { return "" }, func(d *draft.Draft) error {
		d.Findings[0].Lenses = []string{"a\x1b[31mred"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	deps, st := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1"})
	if code := Execute(deps, []string{"show", "--run", "o/r#1"}); code != 0 {
		t.Fatalf("show: exit %d stderr %q", code, st.stderr.String())
	}
	if got := st.stdout.String(); strings.Contains(got, "\x1b") || !strings.Contains(got, "lenses a") {
		t.Fatalf("show printed a raw escape:\n%q", got)
	}
}
