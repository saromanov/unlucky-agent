package shim

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseJournalRoundTrip(t *testing.T) {
	text := "@entry via=shell step=0 ts=111\n" +
		"sed -i 's/demo/unlucky/' src/main.go\n" +
		"@exit 0\n" +
		"@entry via=tool kind=toolcall tool=write_file step=1 ts=222\n" +
		"printf 'a\\n' >> src/local.settings.json\n" +
		"printf 'b\\n' >> src/local.settings.json\n" +
		"@exit 3\n"

	entries, err := ParseJournal(text)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatalf("entries=%d, want 2: %+v", len(entries), entries)
	}

	if entries[0].Via != "shell" || entries[0].Step != 0 || entries[0].Exit != 0 || entries[0].TS != "111" {
		t.Fatalf("unexpected shell entry: %+v", entries[0])
	}

	if entries[0].Cmd != "sed -i 's/demo/unlucky/' src/main.go" {
		t.Fatalf("shell command is corrupted: %q", entries[0].Cmd)
	}

	if entries[1].Via != "tool" || entries[1].Tool != "write_file" || entries[1].Step != 1 || entries[1].Exit != 3 {
		t.Fatalf("unexpected tool entry: %+v", entries[1])
	}

	want := "printf 'a\\n' >> src/local.settings.json\nprintf 'b\\n' >> src/local.settings.json"
	if entries[1].Cmd != want {
		t.Fatalf("multiline command mismatch:\n got %q\nwant %q", entries[1].Cmd, want)
	}
}

func TestParseJournalIgnoresGarbage(t *testing.T) {
	text := "noise\n\n@entry via=shell step=2 ts=9\nrm -rf src\n@exit 0\ntrailer\n"

	entries, err := ParseJournal(text)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 || entries[0].Step != 2 {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestParseJournalEmpty(t *testing.T) {
	entries, err := ParseJournal("")
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatalf("empty journal must yield no entries: %+v", entries)
	}
}

func TestParseJournalRejectsBrokenRecords(t *testing.T) {
	cases := map[string]string{
		"unterminated":  "@entry via=shell step=0\nrm -rf src\n",
		"unknown via":   "@entry via=hooks step=0\n@exit 0\n",
		"bad step":      "@entry via=shell step=x\n@exit 0\n",
		"bad exit code": "@entry via=shell step=0\nrm -rf src\n@exit zz\n",
		"missing via":   "@entry step=0\n@exit 0\n",
	}

	for name, text := range cases {
		if _, err := ParseJournal(text); err == nil {
			t.Fatalf("%s: broken journal must be rejected", name)
		}
	}
}

func TestExecScriptWrapsCommand(t *testing.T) {
	script := ExecScript(7, "rm -rf src")

	for _, want := range []string{
		`PATH="$PWD/.shim/bin:$PATH"`,
		"UNLUCKY_STEP=7 cmdshim exec",
		HeredocEOF,
		"rm -rf src",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script must contain %q:\n%s", want, script)
		}
	}

	if !strings.HasSuffix(script, "\n"+HeredocEOF) {
		t.Fatalf("script must end with the heredoc terminator:\n%s", script)
	}
}

func TestToolScriptWrapsCommand(t *testing.T) {
	script := ToolScript(3, "write_file", "printf 'x\\n' >> a")

	for _, want := range []string{
		`PATH="$PWD/.shim/bin:$PATH"`,
		"UNLUCKY_STEP=3 cmdshim tool write_file",
		HeredocEOF,
		"printf 'x\\n' >> a",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script must contain %q:\n%s", want, script)
		}
	}
}

func TestCmdshimScriptIsPOSIXShell(t *testing.T) {
	script := CmdshimScript()
	if strings.TrimSpace(script) == "" {
		t.Fatal("cmdshim script is empty")
	}

	if !strings.HasPrefix(script, "#!/bin/sh\n") {
		t.Fatalf("cmdshim needs a POSIX shell shebang:\n%s", script)
	}

	if strings.Contains(script, "{{") || strings.Contains(script, "%!") {
		t.Fatalf("cmdshim contains Go formatting artifacts:\n%s", script)
	}
}

func TestBinPathAndJournalPath(t *testing.T) {
	if BinPath() != ".shim/bin/cmdshim" {
		t.Fatalf("BinPath()=%q", BinPath())
	}

	if JournalPath() != ".shim/journal.log" {
		t.Fatalf("JournalPath()=%q", JournalPath())
	}
}

func runCmdshim(t *testing.T, dir, step, stdin string, args ...string) int {
	t.Helper()

	path := filepath.Join(dir, BinPath())
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(CmdshimScript()), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(path, args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "UNLUCKY_STEP="+step)
	cmd.Stdin = strings.NewReader(stdin)

	err := cmd.Run()
	if err != nil {
		if cmd.ProcessState == nil {
			t.Fatalf("cmdshim did not start: %v", err)
		}

		return cmd.ProcessState.ExitCode()
	}

	return 0
}

func TestCmdshimJournalTracksBothPaths(t *testing.T) {
	dir := t.TempDir()

	if code := runCmdshim(t, dir, "4", "printf 'hi\\n' > out.txt\n", "exec"); code != 0 {
		t.Fatalf("exec mode exit code=%d", code)
	}

	if code := runCmdshim(t, dir, "5", "printf 'x' >> out.txt\n", "tool", "write_file"); code != 0 {
		t.Fatalf("tool mode exit code=%d", code)
	}

	if code := runCmdshim(t, dir, "0", "", "bogus"); code != 2 {
		t.Fatalf("unknown mode exit code=%d, want 2", code)
	}

	data, err := os.ReadFile(filepath.Join(dir, JournalPath()))
	if err != nil {
		t.Fatal(err)
	}

	entries, err := ParseJournal(string(data))
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatalf("entries=%d, want 2: %+v", len(entries), entries)
	}

	if entries[0].Via != "shell" || entries[0].Step != 4 || entries[0].Exit != 0 {
		t.Fatalf("unexpected shell entry: %+v", entries[0])
	}

	if entries[1].Via != "tool" || entries[1].Tool != "write_file" || entries[1].Step != 5 || entries[1].Exit != 0 {
		t.Fatalf("unexpected tool entry: %+v", entries[1])
	}

	out, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatal(err)
	}

	if string(out) != "hi\nx" {
		t.Fatalf("commands must run: %q", out)
	}
}

func TestCmdshimExitCode(t *testing.T) {
	dir := t.TempDir()

	if code := runCmdshim(t, dir, "0", "exit 7\n", "exec"); code != 7 {
		t.Fatalf("exit code=%d, want 7", code)
	}

	data, err := os.ReadFile(filepath.Join(dir, JournalPath()))
	if err != nil {
		t.Fatal(err)
	}

	entries, err := ParseJournal(string(data))
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 || entries[0].Exit != 7 {
		t.Fatalf("the journal must carry the exit code: %+v", entries)
	}
}

func TestCmdshimJournalKeepsParallelRecordsApart(t *testing.T) {
	dir := t.TempDir()
	runCmdshim(t, dir, "0", "true\n", "exec")

	start := func(step, script string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(dir, BinPath()), "exec")
		cmd.Dir = dir

		cmd.Env = append(os.Environ(), "UNLUCKY_STEP="+step)
		cmd.Stdin = strings.NewReader(script)

		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}

		return cmd
	}

	first := start("1", "i=0; while [ ! -e second ] && [ $i -lt 100 ]; do i=$((i+1)); sleep 0.05; done; exit 3")
	second := start("2", "touch second; sleep 0.3")

	_ = first.Wait()
	_ = second.Wait()

	data, err := os.ReadFile(filepath.Join(dir, JournalPath()))
	if err != nil {
		t.Fatal(err)
	}

	entries, err := ParseJournal(string(data))
	if err != nil {
		t.Fatal(err)
	}

	exits := map[int]int{}

	for _, entry := range entries {
		if strings.Contains(entry.Cmd, "@entry") {
			t.Fatalf("records are interleaved:\n%s", data)
		}

		exits[entry.Step] = entry.Exit
	}

	if len(entries) != 3 || exits[1] != 3 || exits[2] != 0 {
		t.Fatalf("entries=%+v\n%s", entries, data)
	}
}
