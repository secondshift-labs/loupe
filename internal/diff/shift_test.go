package diff

import "testing"

func mustParse(t *testing.T, s string) *Diff {
	t.Helper()
	d, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const shiftOld = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -10,4 +10,4 @@
 one
-two
+TWO
 three
 four
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1,2 +1,3 @@
 x
+y
 z
`

// The base gained three lines above a.go's hunk, so the same hunk sits three lines lower on both sides.
const shiftMoved = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -13,4 +13,4 @@
 one
-two
+TWO
 three
 four
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1,2 +1,3 @@
 x
+y
 z
`

const shiftChanged = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -10,4 +10,4 @@
 one
-two
+Two
 three
 four
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1,2 +1,3 @@
 x
+y
 z
`

const shiftTwice = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -10,4 +10,4 @@
 one
-two
+TWO
 three
 four
@@ -40,4 +40,4 @@
 one
-two
+TWO
 three
 four
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1,2 +1,3 @@
 x
+y
 z
`

const shiftNoA = `diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1,2 +1,3 @@
 x
+y
 z
`

func TestShiftFindsTheSameHunkMoved(t *testing.T) {
	old, moved := mustParse(t, shiftOld), mustParse(t, shiftMoved)
	for _, c := range []struct {
		side string
		line int
	}{{"RIGHT", 11}, {"LEFT", 11}, {"RIGHT", 13}} {
		offset, ok := moved.Shift(old, "a.go", c.side, c.line)
		if !ok || offset != 3 {
			t.Errorf("Shift(a.go, %s, %d) = %d, %v; want 3, true", c.side, c.line, offset, ok)
		}
	}
	if offset, ok := moved.Shift(old, "b.go", "RIGHT", 2); !ok || offset != 0 {
		t.Errorf("Shift(b.go) = %d, %v; want 0, true", offset, ok)
	}
}

func TestShiftRefusesAnythingButOneSameHunk(t *testing.T) {
	old := mustParse(t, shiftOld)
	cases := []struct {
		name string
		d    *Diff
		path string
		line int
	}{
		{"changed hunk", mustParse(t, shiftChanged), "a.go", 11},
		{"hunk twice", mustParse(t, shiftTwice), "a.go", 11},
		{"file gone", mustParse(t, shiftNoA), "a.go", 11},
		{"line not in the old diff", mustParse(t, shiftMoved), "a.go", 30},
		{"file not in the old diff", mustParse(t, shiftMoved), "c.go", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if offset, ok := c.d.Shift(old, c.path, "RIGHT", c.line); ok {
				t.Fatalf("Shift = %d, true; want false", offset)
			}
		})
	}
	// One of two alike hunks was removed: the survivor is not the one a finding on the other was decided on.
	for _, line := range []int{11, 41} {
		if offset, ok := old.Shift(mustParse(t, shiftTwice), "a.go", "RIGHT", line); ok {
			t.Fatalf("Shift from line %d of a hunk the old diff holds twice = %d, true; want false", line, offset)
		}
	}
}

func TestSameChangesComparesFileMetadata(t *testing.T) {
	cases := []struct{ name, old, new string }{
		{"rename source", "diff --git a/x.go b/y.go\nsimilarity index 100%\nrename from x.go\nrename to y.go\n",
			"diff --git a/z.go b/y.go\nsimilarity index 100%\nrename from z.go\nrename to y.go\n"},
		{"mode", "diff --git a/s.sh b/s.sh\nold mode 100644\nnew mode 100755\n",
			"diff --git a/s.sh b/s.sh\nold mode 100644\nnew mode 100644\n"},
		{"binary content", "diff --git a/i.png b/i.png\nindex 1111111..2222222 100644\nBinary files a/i.png and b/i.png differ\n",
			"diff --git a/i.png b/i.png\nindex 1111111..3333333 100644\nBinary files a/i.png and b/i.png differ\n"},
		{"blob ids on one side only", "diff --git a/s.sh b/s.sh\nold mode 100644\nnew mode 100755\n",
			"diff --git a/s.sh b/s.sh\nold mode 100644\nnew mode 100755\nindex 1111111..3333333\nBinary files a/s.sh and b/s.sh differ\n"},
		{"content beside a mode change", "diff --git a/s.sh b/s.sh\nold mode 100644\nnew mode 100755\nindex 1111111..2222222\nBinary files a/s.sh and b/s.sh differ\n",
			"diff --git a/s.sh b/s.sh\nold mode 100644\nnew mode 100755\nindex 1111111..3333333\nBinary files a/s.sh and b/s.sh differ\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if mustParse(t, c.new).SameChanges(mustParse(t, c.old)) {
				t.Fatal("SameChanges = true; want false")
			}
		})
	}
}

func TestSameChanges(t *testing.T) {
	old := mustParse(t, shiftOld)
	cases := []struct {
		name string
		d    *Diff
		want bool
	}{
		{"identical", mustParse(t, shiftOld), true},
		{"shifted", mustParse(t, shiftMoved), true},
		{"changed line", mustParse(t, shiftChanged), false},
		{"extra hunk", mustParse(t, shiftTwice), false},
		{"file gone", mustParse(t, shiftNoA), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.d.SameChanges(old); got != c.want {
				t.Fatalf("SameChanges = %v; want %v", got, c.want)
			}
		})
	}
}

func TestShiftSeesAnAddedFinalNewline(t *testing.T) {
	old := mustParse(t, "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,1 +1,2 @@\n one\n+two\n\\ No newline at end of file\n")
	fixed := mustParse(t, "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,1 +1,2 @@\n one\n+two\n")
	if offset, ok := fixed.Shift(old, "a.go", "RIGHT", 2); ok {
		t.Fatalf("Shift across an added final newline = %d, true; want false", offset)
	}
}

func TestShiftRefusesAnotherRenameSource(t *testing.T) {
	hunk := "@@ -1,2 +1,2 @@\n one\n-two\n+TWO\n"
	old := mustParse(t, "diff --git a/a.go b/out.go\nsimilarity index 90%\nrename from a.go\nrename to out.go\n--- a/a.go\n+++ b/out.go\n"+hunk)
	other := mustParse(t, "diff --git a/b.go b/out.go\nsimilarity index 90%\nrename from b.go\nrename to out.go\n--- a/b.go\n+++ b/out.go\n"+hunk)
	if offset, ok := other.Shift(old, "out.go", "LEFT", 2); ok {
		t.Fatalf("Shift across another rename source = %d, true; want false", offset)
	}
}

func TestSameChangesTrustsABinaryWithTheSameBlobs(t *testing.T) {
	const binary = "diff --git a/i.png b/i.png\nindex 1111111..2222222 100644\nBinary files a/i.png and b/i.png differ\n"
	if !mustParse(t, binary).SameChanges(mustParse(t, binary)) {
		t.Fatal("SameChanges = false for the same blobs; want true")
	}
}

func TestShiftComparesTheSection(t *testing.T) {
	const head = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n"
	old := mustParse(t, head+"@@ -10,3 +10,3 @@ func update() {\n \tif err != nil {\n-\t\treturn err\n+\t\treturn fail(err)\n \t}\n")
	other := mustParse(t, head+"@@ -30,3 +30,3 @@ func uninstall() {\n \tif err != nil {\n-\t\treturn err\n+\t\treturn fail(err)\n \t}\n")
	if offset, ok := other.Shift(old, "a.go", "RIGHT", 11); ok {
		t.Fatalf("Shift into another function = %d, true; want false", offset)
	}
}

func TestSameChangesReadsBlobIdsOfAnyLength(t *testing.T) {
	short := "diff --git a/i.png b/i.png\nindex 1111111..cf12f73 100644\nBinary files a/i.png and b/i.png differ\n"
	long := "diff --git a/i.png b/i.png\nindex 1111111aa..cf12f73b48e9 100644\nBinary files a/i.png and b/i.png differ\n"
	if !mustParse(t, long).SameChanges(mustParse(t, short)) {
		t.Fatal("SameChanges = false for one blob abbreviated twice; want true")
	}
}
