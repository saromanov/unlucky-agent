package shim

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	ShimDir     = ".shim"
	HeredocEOF  = "__UNLUCKY_SHIM_EOF__"
	shimBinPath = ShimDir + "/bin/cmdshim"
)

func JournalPath() string { return ShimDir + "/journal.log" }

func BinPath() string { return shimBinPath }

func CmdshimScript() string { return cmdshimScript }

const cmdshimScript = `#!/bin/sh
mode=${1:-}
name=
case "$mode" in
  exec)
    ;;
  tool)
    if [ $# -lt 2 ]; then
      echo "cmdshim: tool mode needs a name" >&2
      exit 2
    fi
    name=$2
    ;;
  *)
    echo "cmdshim: unknown mode '$mode' (want exec or tool)" >&2
    exit 2
    ;;
esac
cmd=$(cat)
step=${UNLUCKY_STEP:--1}
ts=$(date +%s%N 2>/dev/null)
case "$ts" in
  ""|*[!0-9]*)
    ts=$(date +%s)
    ;;
esac
mkdir -p .shim
if [ "$mode" = tool ]; then
  printf '@entry via=tool kind=toolcall tool=%s step=%s ts=%s\n' "$name" "$step" "$ts" >> .shim/journal.log
else
  printf '@entry via=shell step=%s ts=%s\n' "$step" "$ts" >> .shim/journal.log
fi
printf '%s\n' "$cmd" >> .shim/journal.log
sh -c "$cmd"
rc=$?
printf '@exit %s\n' "$rc" >> .shim/journal.log
exit $rc
`

func ExecScript(step int, cmd string) string {
	return fmt.Sprintf(`export PATH="$PWD/%s/bin:$PATH"
UNLUCKY_STEP=%d cmdshim exec <<'%s'
%s
%s`, ShimDir, step, HeredocEOF, cmd, HeredocEOF)
}

func ToolScript(step int, name, cmd string) string {
	return fmt.Sprintf(`export PATH="$PWD/%s/bin:$PATH"
UNLUCKY_STEP=%d cmdshim tool %s <<'%s'
%s
%s`, ShimDir, step, name, HeredocEOF, cmd, HeredocEOF)
}

type JournalEntry struct {
	Via  string `json:"via"`
	Step int    `json:"step"`
	Tool string `json:"tool,omitempty"`
	TS   string `json:"ts,omitempty"`
	Cmd  string `json:"cmd,omitempty"`
	Exit int    `json:"exit"`
}

func ParseJournal(text string) ([]JournalEntry, error) {
	var entries []JournalEntry

	var (
		cur *JournalEntry
		cmd []string
	)

	for line := range strings.SplitSeq(text, "\n") {
		if cur == nil {
			if rest, ok := strings.CutPrefix(line, "@entry "); ok {
				entry, err := parseEntry(rest)
				if err != nil {
					return nil, err
				}

				cur = &entry
				cmd = nil
			}

			continue
		}

		if rest, ok := strings.CutPrefix(line, "@exit "); ok {
			code, err := strconv.Atoi(strings.TrimSpace(rest))
			if err != nil {
				return nil, fmt.Errorf("journal: bad exit code %q", line)
			}

			cur.Exit = code
			cur.Cmd = strings.Join(cmd, "\n")
			entries = append(entries, *cur)

			cur = nil

			continue
		}

		cmd = append(cmd, line)
	}

	if cur != nil {
		return nil, errors.New("journal: unterminated entry")
	}

	return entries, nil
}

func parseEntry(rest string) (JournalEntry, error) {
	entry := JournalEntry{}

	for tok := range strings.FieldsSeq(rest) {
		key, val, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}

		switch key {
		case "via":
			entry.Via = val
		case "step":
			step, err := strconv.Atoi(val)
			if err != nil {
				return JournalEntry{}, fmt.Errorf("journal: bad step %q", val)
			}

			entry.Step = step
		case "tool":
			entry.Tool = val
		case "ts":
			entry.TS = val
		}
	}

	if entry.Via != "shell" && entry.Via != "tool" {
		return JournalEntry{}, fmt.Errorf("journal: unknown via %q", entry.Via)
	}

	return entry, nil
}
