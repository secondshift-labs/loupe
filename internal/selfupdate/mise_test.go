package selfupdate

import (
	"context"
	"testing"
)

// With no runner, AskMise runs the mise on PATH, and where there is none, it says that mise could not be asked.
func TestAskMiseWithNoMiseOnPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	if a, ok := AskMise(context.Background(), nil, "", "", &Unsupported{Reason: "mise", Path: "/tools/loupe/0.21.0/loupe", Tool: MiseTool, Backend: MiseTool}); ok {
		t.Errorf("AskMise = %+v, true; want false with no mise to ask", a)
	}
}
