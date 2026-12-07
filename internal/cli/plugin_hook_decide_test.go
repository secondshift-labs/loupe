package cli

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The decide nudge of the Claude Code plugin (specs/061-plugin-hooks part 2). The tests run the command that
// hooks.json declares, through sh -c as Claude Code does, and read what it adds to the session's context.

const decideHookCommand = `sh "${CLAUDE_PLUGIN_ROOT}/hooks/suggest-human-decide.sh"`

func TestDecideNudgeIsDeclared(t *testing.T) {
	// Another part MAY add its own SessionStart entry, so this one is found by its command.
	var found []pluginHookEntry
	for _, entry := range pluginHooks(t)["SessionStart"] {
		for _, hook := range entry.Hooks {
			if hook.Command == decideHookCommand {
				found = append(found, entry)
			}
		}
	}
	// A clear or a compaction drops the added context, so it is added again. A resumed session keeps it.
	if len(found) != 1 || found[0].Matcher != "startup|clear|compact" || len(found[0].Hooks) != 1 {
		t.Fatalf("SessionStart entries that run %q = %+v, want one entry for startup|clear|compact with that hook alone", decideHookCommand, found)
	}
	if hook := found[0].Hooks[0]; hook.Type != "command" || hook.Timeout != 5 {
		t.Errorf("SessionStart hook = %+v, want a command with timeout 5", hook)
	}
}

// decideNudgeRoot lays out a plugin root whose path holds a space, with the repository's script.
func decideNudgeRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "plugin root")
	if err := os.MkdirAll(filepath.Join(root, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(root, "hooks", "suggest-human-decide.sh"), readRepoFile(t, "plugin/hooks/suggest-human-decide.sh"))
	return root
}

// runDecideNudge runs cmd, checks that it exited 0 and printed nothing on stderr, and returns its stdout.
func runDecideNudge(t *testing.T, cmd *exec.Cmd, env ...string) string {
	t.Helper()
	cmd.Dir = t.TempDir()
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(`{"session_id":"s-1","hook_event_name":"SessionStart","source":"compact"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the hook exited with %v, want 0. stderr:\n%s", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", stderr.String())
	}
	return stdout.String()
}

func declaredDecideNudge(t *testing.T, root string) *exec.Cmd {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, "-c", strings.ReplaceAll(decideHookCommand, "${CLAUDE_PLUGIN_ROOT}", root))
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLAUDE_PLUGIN_ROOT=" + root}
	return cmd
}

func TestDecideNudgeAddsTheInstruction(t *testing.T) {
	stdout := runDecideNudge(t, declaredDecideNudge(t, decideNudgeRoot(t)))

	if strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
		t.Errorf("stdout spans more than one line:\n%s", stdout)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &keys); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	// The instruction is for the agent. A systemMessage would repeat it on the human's screen every session.
	if _, ok := keys["hookSpecificOutput"]; !ok || len(keys) != 1 {
		t.Errorf("stdout has the keys %v, want hookSpecificOutput alone", slices.Sorted(maps.Keys(keys)))
	}
	var out struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.HookSpecificOutput.HookEventName != "SessionStart" {
		t.Errorf("hookEventName = %q, want SessionStart", out.HookSpecificOutput.HookEventName)
	}
	instruction := out.HookSpecificOutput.AdditionalContext
	for _, want := range []string{
		// FR-011: when, where to, and instead of what.
		"local changes, a plan or a spec", "three or more decisions for the human", "the loupe:human-decide skill",
		"instead of listing them in chat or asking them with AskUserQuestion",
		// What the skill files and what the human can do with each one.
		"two or three options and the full proposal of each", "loupe review", "accept it with a note", "exclude it",
		"send it back to you with a question",
		"Load the skill with the Skill tool before you run a loupe command.",
		"Fewer decisions, and questions the human asked to see in chat, stay in chat.",
	} {
		if !strings.Contains(instruction, want) {
			t.Errorf("the instruction does not contain %q:\n%s", want, instruction)
		}
	}
}

// A host can start a SessionStart hook before PATH is usable, so the script uses shell builtins alone.
func TestDecideNudgeNeedsNoCommand(t *testing.T) {
	root := decideNudgeRoot(t)
	want := runDecideNudge(t, declaredDecideNudge(t, root))

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, filepath.Join(root, "hooks", "suggest-human-decide.sh"))
	cmd.Env = []string{"PATH=" + t.TempDir()}
	if got := runDecideNudge(t, cmd); got != want {
		t.Errorf("with an empty PATH the hook printed %q, want %q", got, want)
	}
}

func TestDecideNudgeTurnedOff(t *testing.T) {
	if stdout := runDecideNudge(t, declaredDecideNudge(t, decideNudgeRoot(t)), "LOUPE_NO_DECIDE_HINT=1"); stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
}
