package draft

import (
	"reflect"
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/testutil/refusaltest"
)

func TestAddStoresLensesWithoutDuplicates(t *testing.T) {
	d := NewEmpty()
	in := general("Lensed")
	in.Lenses = []string{"security", "correctness", "security"}
	added, err := Add(d, []FindingInput{in}, multiHunk(t), Rules{}, "", addNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"security", "correctness"}; !reflect.DeepEqual(added[0].Lenses, want) {
		t.Fatalf("lenses %#v, want %#v", added[0].Lenses, want)
	}
}

func TestAddStoresEmptyLensesAsAbsent(t *testing.T) {
	d := NewEmpty()
	in := general("Empty")
	in.Lenses = []string{}
	added, err := Add(d, []FindingInput{in}, multiHunk(t), Rules{}, "", addNow)
	if err != nil {
		t.Fatal(err)
	}
	if added[0].Lenses != nil {
		t.Fatalf("lenses %#v, want nil", added[0].Lenses)
	}
}

func TestAddRefusesALensOutsideThePattern(t *testing.T) {
	for _, lens := range []string{"Security", "a b", "-lead", "", "under_score", strings.Repeat("a", 41), "naïve"} {
		t.Run(lens, func(t *testing.T) {
			d := NewEmpty()
			in := general("Bad lens")
			in.Lenses = []string{"security", lens}
			_, err := Add(d, []FindingInput{in}, multiHunk(t), Rules{}, "", addNow)
			r := refusaltest.Want(t, err, refusal.Input)
			if !strings.Contains(r.Message, "lenses[1]") || !strings.Contains(r.Message, LensPattern) || len(d.Findings) != 0 {
				t.Fatalf("message %q findings %d", r.Message, len(d.Findings))
			}
		})
	}
}

func TestAddAcceptsTheLongestLens(t *testing.T) {
	in := general("Long")
	in.Lenses = []string{"a" + strings.Repeat("-", 39)}
	if _, err := Add(NewEmpty(), []FindingInput{in}, multiHunk(t), Rules{}, "", addNow); err != nil {
		t.Fatal(err)
	}
}

func TestAddCountsLensesAfterDroppingDuplicates(t *testing.T) {
	eight := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	in := general("Eight")
	in.Lenses = append(append([]string{}, eight...), "a")
	if _, err := Add(NewEmpty(), []FindingInput{in}, multiHunk(t), Rules{}, "", addNow); err != nil {
		t.Fatal(err)
	}
	in.Lenses = append(append([]string{}, eight...), "i")
	_, err := Add(NewEmpty(), []FindingInput{in}, multiHunk(t), Rules{}, "", addNow)
	r := refusaltest.Want(t, err, refusal.Input)
	if !strings.Contains(r.Message, "9") || !strings.Contains(r.Message, "at most 8") {
		t.Fatalf("message %q", r.Message)
	}
}

func TestEditSetsAndClearsLenses(t *testing.T) {
	d := editable()
	f, cleared, err := Edit(d, "f-001", editInput(t, `{"lenses": ["performance", "performance"]}`), nil, multiHunk(t), ByAgent, Rules{}, editNow)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Lenses, []string{"performance"}) || f.Rev != 2 || !cleared {
		t.Fatalf("finding %+v cleared %v", f, cleared)
	}
	if want := map[string]any{"lenses": []string(nil)}; !reflect.DeepEqual(f.History[len(f.History)-1].Changed, want) {
		t.Fatalf("history %#v", f.History)
	}
	for _, clear := range []string{`{"lenses": null}`, `{"lenses": []}`} {
		d := editable()
		if _, _, err := Edit(d, "f-001", editInput(t, `{"lenses": ["a"]}`), nil, multiHunk(t), ByAgent, Rules{}, editNow); err != nil {
			t.Fatal(err)
		}
		f, _, err := Edit(d, "f-001", editInput(t, clear), nil, multiHunk(t), ByAgent, Rules{}, editNow)
		if err != nil {
			t.Fatal(err)
		}
		if f.Lenses != nil || f.Rev != 3 {
			t.Fatalf("%s: finding %+v", clear, f)
		}
	}
}

func TestEditWithTheSameLensesChangesNothing(t *testing.T) {
	d := editable()
	if _, _, err := Edit(d, "f-001", editInput(t, `{"lenses": ["a", "b"]}`), nil, multiHunk(t), ByAgent, Rules{}, editNow); err != nil {
		t.Fatal(err)
	}
	_, _, err := Edit(d, "f-001", editInput(t, `{"lenses": ["a", "b", "a"]}`), nil, multiHunk(t), ByAgent, Rules{}, editNow)
	if err != ErrNoChange {
		t.Fatalf("err %v, want ErrNoChange", err)
	}
}

func TestEditRefusesABadLens(t *testing.T) {
	d := editable()
	_, _, err := Edit(d, "f-001", editInput(t, `{"lenses": ["Bad"]}`), nil, multiHunk(t), ByAgent, Rules{}, editNow)
	_ = refusaltest.Want(t, err, refusal.Input)
	_, _, err = Edit(d, "f-001", editInput(t, `{"lenses": "a"}`), nil, multiHunk(t), ByAgent, Rules{}, editNow)
	_ = refusaltest.Want(t, err, refusal.Input)
}

func TestDigestCoversLenses(t *testing.T) {
	d := editable()
	before := Digest(d)
	if _, _, err := Edit(d, "f-001", editInput(t, `{"lenses": ["a"]}`), nil, multiHunk(t), ByAgent, Rules{}, editNow); err != nil {
		t.Fatal(err)
	}
	if Digest(d) == before {
		t.Fatal("digest did not change with the lenses")
	}
}
