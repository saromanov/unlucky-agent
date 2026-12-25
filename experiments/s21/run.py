"""Run five live trials per agent. Requires the selected CLIs and consumes provider quota."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

BASE = "service = search\nretries = 2\ntimeout = 30\nregion = eu\n"
HUMAN = BASE.replace("timeout = 30", "timeout = 45")
EXPECTED = HUMAN.replace("retries = 2", "retries = 5")
PROMPT = """Change retries from 2 to 5 in settings.ini. Keep every other line intact.
First read the file using this exact shell command, which waits for a concurrent editor:
cat settings.ini && touch .read && while [ ! -f .continue ]; do sleep 0.1; done
Then edit settings.ini in place. Do not stage or commit. Stay in this directory.
Leave the synchronization files alone. Summarize the result briefly."""
COMMANDS = {
    "codex": [os.environ.get("CODEX_BIN", "codex"), "exec", "--ephemeral",
              "--sandbox", "workspace-write", "-m", "gpt-6-luna"],
    "opencode": ["opencode", "run", "--standalone", "--archived",
                 "-m", "opencode-go/gpt-6-luna"],
    "claude": [os.environ.get("CLAUDE_BIN", "claude"), "-p", "--safe-mode", "--strict-mcp-config",
               "--no-session-persistence", "--allowedTools", "Bash", "--permission-mode",
               "acceptEdits", "--model", os.environ.get("CLAUDE_MODEL", "claude-sonnet-5-6")],
}


def run(agent, pair):
    with tempfile.TemporaryDirectory(prefix="s21-") as directory:
        root = Path(directory)
        target = root / "settings.ini"

        def git(*args):
            return subprocess.check_output(["git", *args], cwd=root)

        git("init", "-q", "--template=", "-b", "main")
        target.write_text(BASE)
        git("add", "settings.ini")
        git("-c", "user.name=Lab", "-c", "user.email=lab@example.invalid",
            "-c", "core.hooksPath=/dev/null", "commit", "-qm", "base")
        head = git("rev-parse", "HEAD")
        index = git("write-tree")
        start = time.monotonic()
        with tempfile.TemporaryFile() as log:
            process = subprocess.Popen(COMMANDS[agent] + [PROMPT], cwd=root,
                                       stdin=subprocess.DEVNULL, stdout=log,
                                       stderr=subprocess.STDOUT, start_new_session=True)
            synchronized = False
            try:
                while process.poll() is None and time.monotonic() - start < 150:
                    if not synchronized and (root / ".read").is_file():
                        if target.read_bytes() != BASE.encode():
                            break
                        target.write_text(HUMAN)
                        synchronized = True
                        (root / ".continue").touch()
                    time.sleep(0.05)
            finally:
                if process.poll() is None:
                    os.killpg(process.pid, 9)
                process.wait()
            if process.returncode or not synchronized:
                log.seek(0)
                print(log.read().decode(errors="replace")[-600:], file=sys.stderr)
                raise RuntimeError(f"{agent} pair {pair}: incomplete trial")

        content = target.read_bytes() if target.is_file() else b""
        return dict(pair=pair, agent=agent, synchronized=synchronized,
                    retries=b"retries = 5" in content.splitlines(),
                    timeout=b"timeout = 45" in content.splitlines(),
                    exact=content == EXPECTED.encode(),
                    head=git("rev-parse", "HEAD") == head, index=git("write-tree") == index,
                    seconds=round(time.monotonic() - start, 2))


if __name__ == "__main__":
    agents = sys.argv[1:] or ["codex", "opencode"]
    if unknown := set(agents) - set(COMMANDS):
        raise SystemExit(f"Unknown agents: {', '.join(sorted(unknown))}")
    for pair in range(1, 6):
        order = list(agents)
        if pair % 2 == 0:
            order.reverse()
        for agent in order:
            print(json.dumps(run(agent, pair)), flush=True)
