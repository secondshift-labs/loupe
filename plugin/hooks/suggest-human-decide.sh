#!/bin/sh
# The decide nudge of loupe's Claude Code plugin (specs/061-plugin-hooks, part 2). When a session starts, and again
# after a clear or a compaction drops it, it adds one instruction to the agent's context: hand three or more decisions
# for the human to the human-decide skill instead of listing them in chat. An agent at the end of a long run writes
# such decisions into its reply rather than into AskUserQuestion, and a skill's description reaches it only through
# the host's skill listing, which can show the skill by its bare name.
#
# LOUPE_NO_DECIDE_HINT, set to anything, turns it off. It uses shell builtins alone, so it runs without a usable PATH.

set -u

[ -z "${LOUPE_NO_DECIDE_HINT:-}" ] || exit 0

# A constant, kept free of quotes and backslashes so that it goes into the JSON as it is.
instruction='The loupe plugin is installed. When work on local changes, a plan or a spec leaves three or more decisions for the human, such as the open questions at the end of a long run, hand them over with the loupe:human-decide skill instead of listing them in chat or asking them with AskUserQuestion. The skill files each decision as a finding, with the change you propose or with two or three options and the full proposal of each, and the human decides each one in loupe review: accept it, accept it with a note, exclude it, or send it back to you with a question. Load the skill with the Skill tool before you run a loupe command. Fewer decisions, and questions the human asked to see in chat, stay in chat.'

printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"%s"}}\n' "$instruction"
