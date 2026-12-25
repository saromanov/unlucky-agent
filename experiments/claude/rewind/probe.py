"""Drive the real Claude Code CLI against a scripted local API, then rewind its files."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading

ORIGINAL = "retries = 2\ntimeout = 30\n"
AGENT = "retries = 5\ntimeout = 30\n"
HUMAN = "retries = 5\ntimeout = 45\n"


class Script(BaseHTTPRequestHandler):
    steps = []
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def do_HEAD(self):
        self.reply("application/json", b"")

    def do_GET(self):
        self.reply("application/json", b"{}")

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("content-length", 0))) or b"{}")
        if self.path.split("?")[0].endswith("/count_tokens"):
            self.reply("application/json", b'{"input_tokens":1}')
            return
        if not self.path.split("?")[0].endswith("/v1/messages"):
            self.reply("application/json", b"{}")
            return
        block = dict(type="text", text="done")
        if any(tool.get("name") == "Edit" for tool in body.get("tools", [])):
            done = sum(part.get("type") == "tool_result" for message in body["messages"]
                       if isinstance(message["content"], list) for part in message["content"])
            if done < len(self.steps):
                name, value = self.steps[done]
                block = dict(type="tool_use", id=f"toolu_{done:04}", name=name, input=value)
        self.answer(body, block)

    def answer(self, body, block):
        stop = "tool_use" if block["type"] == "tool_use" else "end_turn"
        message = dict(id="msg_lab", type="message", role="assistant", model=body.get("model"),
                       stop_sequence=None, usage=dict(input_tokens=1, output_tokens=1))
        if not body.get("stream"):
            self.reply("application/json",
                       json.dumps(dict(message, content=[block], stop_reason=stop)).encode())
            return
        if stop == "tool_use":
            start = dict(block, input={})
            delta = dict(type="input_json_delta", partial_json=json.dumps(block["input"]))
        else:
            start = dict(type="text", text="")
            delta = dict(type="text_delta", text=block["text"])
        events = [
            dict(type="message_start", message=dict(message, content=[], stop_reason=None)),
            dict(type="content_block_start", index=0, content_block=start),
            dict(type="content_block_delta", index=0, delta=delta),
            dict(type="content_block_stop", index=0),
            dict(type="message_delta", delta=dict(stop_reason=stop, stop_sequence=None),
                 usage=dict(output_tokens=1)),
            dict(type="message_stop"),
        ]
        self.reply("text/event-stream", "".join(
            f"event: {event['type']}\ndata: {json.dumps(event)}\n\n" for event in events).encode())

    def reply(self, kind, data):
        self.send_response(200)
        self.send_header("content-type", kind)
        self.send_header("content-length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)


def trial(binary, port, steps, human=None):
    """Return the workspace after the agent's turn and after the rewind."""
    with tempfile.TemporaryDirectory(prefix="rewind-") as directory:
        lab = Path(directory).resolve()
        work = lab / "work"
        work.mkdir()
        (lab / "home").mkdir()
        env = dict(PATH=os.environ["PATH"], HOME=str(lab / "home"), LC_ALL="C.UTF-8",
                   CLAUDE_CONFIG_DIR=str(lab / "home/.claude"), TMPDIR=str(lab),
                   ANTHROPIC_BASE_URL=f"http://127.0.0.1:{port}", ANTHROPIC_API_KEY="lab-placeholder",
                   CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1", DISABLE_AUTOUPDATER="1",
                   CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING="true",
                   GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")

        def call(*args, text=""):
            result = subprocess.run(args, cwd=work, env=env, input=text, text=True,
                                    capture_output=True, timeout=120)
            if result.returncode:
                raise RuntimeError(f"{Path(args[0]).name} exited {result.returncode}\n"
                                   f"{result.stdout[-1500:]}\n{result.stderr[-1500:]}")
            return result.stdout

        def state():
            files = {str(p.relative_to(work)): p.read_text() for p in sorted(work.rglob("*"))
                     if p.is_file() and ".git" not in p.relative_to(work).parts}
            return dict(files=files, index=call("git", "write-tree"))

        call("git", "init", "-q", "--template=")
        (work / "settings.ini").write_text(ORIGINAL)
        (work / "remove-me.txt").write_text("kept by nobody\n")
        (work / "notes.txt").write_text("staged draft\n")
        call("git", "add", ".")
        (work / "notes.txt").write_text("unstaged draft\n")
        before = state()

        Script.steps = [(name, {key: value.replace("$WORK", str(work)) if isinstance(value, str) else value
                                for key, value in args.items()}) for name, args in steps]
        prompt = dict(type="user", message=dict(role="user", content="Follow the script."))
        output = call(binary, "-p", "--input-format", "stream-json", "--output-format", "stream-json",
                      "--verbose", "--replay-user-messages", "--permission-mode", "acceptEdits",
                      "--allowedTools", "Read,Edit,Write,Bash", "--strict-mcp-config",
                      text=json.dumps(prompt) + "\n")
        events = [json.loads(line) for line in output.splitlines() if line.startswith("{")]
        failed = [part for event in events if event["type"] == "user"
                  and isinstance(event["message"]["content"], list)
                  for part in event["message"]["content"] if part.get("is_error")]
        if failed:
            raise RuntimeError(f"scripted tool call failed: {failed}")
        session = next(event["session_id"] for event in events if "session_id" in event)
        checkpoint = next(event["uuid"] for event in events
                          if event["type"] == "user" and event.get("isReplay"))
        after = state()
        if human:
            human(work)
        message = call(binary, "-p", "--resume", session, "--rewind-files", checkpoint)
        if "Files rewound" not in message:
            raise RuntimeError(f"unexpected rewind output: {message}")
        return before, after, state()


READ = ("Read", dict(file_path="$WORK/settings.ini"))
EDIT = ("Edit", dict(file_path="$WORK/settings.ini", old_string="retries = 2", new_string="retries = 5"))


def main(binary):
    server = ThreadingHTTPServer(("127.0.0.1", 0), Script)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    port = server.server_port
    print(subprocess.check_output([binary, "--version"], text=True).strip())
    passed = True

    def guarantee(name, ok):
        nonlocal passed
        passed &= ok
        print(f"{'PASS' if ok else 'FAIL'} {name}", flush=True)

    def limit(name, lost):
        print(f"LIMIT {name}: {'reproduced' if lost else 'not reproduced'}", flush=True)

    before, after, final = trial(binary, port, [READ, EDIT])
    if after["files"]["settings.ini"] != AGENT:
        raise RuntimeError("the scripted edit was not applied")
    guarantee("edited file: restored original", final["files"].get("settings.ini") == ORIGINAL)
    guarantee("other work: draft and index intact", final == before)

    before, after, final = trial(binary, port, [
        ("Write", dict(file_path="$WORK/created.txt", content="new\n"))])
    if after["files"].get("created.txt") != "new\n":
        raise RuntimeError("the scripted write was not applied")
    guarantee("created file: removed", final == before)

    before, after, final = trial(binary, port, [
        ("Bash", dict(command="rm remove-me.txt", description="Remove a file"))])
    if "remove-me.txt" in after["files"]:
        raise RuntimeError("the scripted command did not run")
    limit("file removed by Bash stays removed", "remove-me.txt" not in final["files"])

    before, after, final = trial(binary, port, [READ, EDIT],
                                 human=lambda work: (work / "settings.ini").write_text(HUMAN))
    limit("later human edit in the same file is discarded", final["files"]["settings.ini"] == ORIGINAL)

    server.shutdown()
    print("PASS: rewind kept its documented guarantees" if passed
          else "FAIL: rewind broke a documented guarantee")
    return 0 if passed else 1


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv[1]))
    except (RuntimeError, StopIteration, ValueError, KeyError, subprocess.SubprocessError) as error:
        print(f"ERROR: {type(error).__name__}: {error}")
        sys.exit(2)
