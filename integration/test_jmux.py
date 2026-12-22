"""Run with python3 integration/test_jmux.py. No live tmux server, agents or network."""
import fcntl
import json
import os
import pty
import select
import shutil
import sqlite3
import statistics
import struct
import subprocess
import tempfile
import termios
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

SOURCE = Path(__file__).resolve().parents[1]


class Jmux(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="jmux-", dir="/tmp")
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name).resolve()
        self.repo = self.home / "api"
        self.socket = str(self.home / "test.sock")
        self.env = {
            "HOME": str(self.home),
            "TMUX_TMPDIR": str(self.home),
            "PATH": f"{self.home}/bin:{SOURCE}/bin:{os.environ['PATH']}",
            "USER": os.environ.get("USER", "test"),
            "TERM": "xterm-256color",
            "SHELL": "/bin/bash",
            "LANG": "en_US.UTF-8",
            "GIT_CONFIG_NOSYSTEM": "1",
        }
        pins = self.home / "pins"
        pins.write_text(f"{self.repo}\n{self.home}/missing\n")
        self.env["JMUX_PINS"] = str(pins)
        (self.home / ".codex").mkdir()
        (self.home / ".codex/hooks.json").write_text(self.cmd("jmux", "hooks", "codex"))
        (self.home / "bin").mkdir()
        for name in ("claude", "codex"):
            fake = self.home / "bin" / name
            fake.write_text('''#!/usr/bin/env python3
import json, os, pathlib, subprocess, sys
claude = sys.argv[1:2] == ["--settings"]
config = sys.argv[2] if claude else (pathlib.Path.home()/".codex/hooks.json").read_text()
args = sys.argv[3:] if claude else sys.argv[1:]
if not claude:
    if args[:1] == ["--no-daemon"]:
        args = args[1:]
    else:
        # A shared server started outside jmux has no pane-specific hook environment.
        os.environ.pop("JMUX_RUN", None)
        os.environ.pop("FLEET_RUN", None)
if args:
    (pathlib.Path.home()/("args-"+pathlib.Path(sys.argv[0]).name)).write_text(json.dumps(args))
hooks = json.loads(config)["hooks"]
print("ready", flush=True)
for line in sys.stdin:
    if line.startswith("task-command "):
        args = json.loads(line.removeprefix("task-command "))
        result = subprocess.run(["jmux", *args], input="Saved the fix", text=True)
        print("task exit", result.returncode, flush=True)
        continue
    if line.startswith("input "):
        with (pathlib.Path.home() / ("input-"+pathlib.Path(sys.argv[0]).name)).open("a") as f:
            f.write(line)
        print("received", flush=True)
        continue
    if line.startswith("Review feedback."):
        with (pathlib.Path.home() / "received").open("a") as f:
            f.write(line)
        continue
    event = json.loads(line)
    cmd = hooks[event["hook_event_name"]][0]["hooks"][0]["command"]
    subprocess.run(["/bin/sh","-c",cmd],input=line,text=True,check=True)
    print("handled", flush=True)
''')
            fake.chmod(0o755)
        self.cmd("git", "init", "-q", "-b", "main", str(self.repo))
        self.cmd("git", "-C", str(self.repo), "-c", "user.name=Test", "-c",
                 "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial")

    def cmd(self, *args, expected=0, cwd=None):
        proc = subprocess.run(args, cwd=cwd or self.home, env=self.env, text=True,
                              capture_output=True, check=False, timeout=15)
        self.assertEqual(proc.returncode, expected, (args, proc.stdout, proc.stderr))
        return proc.stdout.strip()

    def tmux(self, *args):
        return self.cmd("tmux", "-S", self.socket, *args)

    def server(self):
        self.tmux("-f", "/dev/null", "new-session", "-d", "-s", "desk", "-x", "132", "-y", "36",
                  "-c", str(self.home), "/bin/bash --norc")
        self.addCleanup(subprocess.run, ["tmux", "-S", self.socket, "kill-server"],
                        env=self.env.copy(), stderr=subprocess.DEVNULL, timeout=5)
        self.assertEqual(self.tmux("display", "-p", "#{socket_path}"), self.socket)
        pid = self.tmux("display", "-p", "#{pid}")
        self.env.update(TMUX=f"{self.socket},{pid},0", TMUX_PANE="%0")
        self.tmux("set", "-g", "prefix", "C-a")
        self.tmux("source-file", str(SOURCE / "integrations/jmux.conf"))
        self.tmux("set", "-g", "status-interval", "1")

    def attach(self, width=132):
        child, self.fd = pty.fork()
        if not child:
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 36, width, 0, 0))
            env = self.env.copy()
            env.pop("TMUX")
            env.pop("TMUX_PANE")
            os.execvpe("tmux", ["tmux", "-S", self.socket, "attach", "-t", "desk"], env)
        self.addCleanup(os.waitpid, child, 0)
        self.addCleanup(os.close, self.fd)
        self.wait(lambda: self.tmux("list-clients"))
        self.read()

    def read(self):
        data = b""
        while select.select([self.fd], [], [], 0.01)[0]:
            chunk = os.read(self.fd, 65536)
            if not chunk:
                break
            data += chunk
        return data.decode(errors="replace")

    def wait(self, condition):
        until = time.monotonic()+5
        while time.monotonic() < until:
            if condition():
                return
            time.sleep(0.05)
        if hasattr(self, "fd"):
            print("screen tail", repr(self.read()[-900:]))
            print("messages", self.tmux("show-messages")[:900])
            print("clients", self.tmux("list-clients", "-F", "#{client_name} #{client_tty} #{pane_id} #{session_name}"))
            print("sessions", self.tmux("list-sessions", "-F", "#{session_name}"))
        self.fail(f"timed out: {self.tmux('list-panes','-a')}")

    def test_hook_ignores_unavailable_store(self):
        self.env.update(JMUX_RUN="missing", JMUX_STATE_DIR=self.env["JMUX_PINS"])
        self.assertEqual(self.cmd("jmux", "hook"), "")

    def reviewer(self, name, body):
        script = self.home / "bin" / name
        script.write_text("""#!/usr/bin/env python3
import hashlib, json, os, sys, time
from pathlib import Path
raw = sys.stdin.buffer.read()
snapshot = json.loads(raw)
repo = Path(__file__).resolve().parents[1] / "api"
assert Path.cwd() == Path.home() != repo
assert "TMUX" not in os.environ and "JMUX_RUN" not in os.environ
""" + body)
        script.chmod(0o755)
        return name

    def test_review_with_stash(self):
        self.cmd("git", "config", "status.showStash", "true", cwd=self.repo)
        (self.repo / "saved").write_text("stashed content")
        self.cmd("git", "add", "saved", cwd=self.repo)
        self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "stash", "push", "-q", cwd=self.repo)
        (self.repo / "current").write_text("review me")
        body = """
assert [f["path"] for f in snapshot["untracked"]] == ["current"]
assert b"stashed content" not in raw
print('{"findings":[]}')
"""
        report = json.loads(self.cmd("jmux", "review", "--json", "--",
                                     self.reviewer("one", body), self.reviewer("two", body),
                                     cwd=self.repo))
        self.assertEqual([r["freshness"] for r in report["reviews"]], ["current", "current"])

    def test_review_nested_checkout(self):
        nested = self.repo / "sub"
        self.cmd("git", "init", "-q", "-b", "main", str(nested))
        (nested / "secret").write_text("nested contents")
        (self.repo / "ordinary").mkdir()
        (self.repo / "ordinary/file").write_text("review me")
        body = """
assert [f["path"] for f in snapshot["untracked"]] == ["ordinary/file"]
assert b"nested contents" not in raw
print('{"findings":[]}')
"""
        report = json.loads(self.cmd("jmux", "review", "--json", "--",
                                     self.reviewer("one", body), self.reviewer("two", body),
                                     cwd=self.repo))
        self.assertEqual([r["freshness"] for r in report["reviews"]], ["current", "current"])

    def test_review_large_untracked(self):
        with (self.repo / "large").open("wb") as f:
            f.truncate((32 << 20) + 1)
        result = subprocess.run(["jmux", "review", "--", "one", "two"], cwd=self.repo, check=False,
                                env=self.env, text=True, capture_output=True, timeout=10)
        self.assertEqual(result.returncode, 1)
        self.assertIn("review snapshot exceeds 32 MiB", result.stderr)

    def test_review_shared_snapshot(self):
        source = self.repo / "source"
        source.write_text("staged\n")
        self.cmd("git", "add", "source", cwd=self.repo)
        source.write_text("working\n")
        extra = self.repo / "extra file"
        extra.write_text("before")
        (self.repo / ".git/info/exclude").write_text("ignored\n")
        (self.repo / "ignored").write_text("private")
        self.env.update(TMUX="private", JMUX_RUN="parent")
        body = """
assert "+staged" in snapshot["staged"] and "+working" in snapshot["unstaged"]
assert len(snapshot["untracked"]) == 1
assert snapshot["untracked"][0]["path"] == "extra file"
assert snapshot["untracked"][0]["content"] == "before"
assert b"private" not in raw
try:
    (repo / "source").read_text()
except PermissionError:
    pass
else:
    raise AssertionError("reviewer could read the live checkout")
try:
    (repo / "forbidden").touch()
except PermissionError:
    pass
else:
    raise AssertionError("reviewer could write to checkout")
name = Path(__file__).name
if name == "second":
    while not (repo.parent / "release").exists():
        time.sleep(0.02)
print(json.dumps({"findings": [
    dict(path="source", line=1, message=hashlib.sha256(raw).hexdigest()),
    dict(path="source", line=1, message="keep" if name == "first" else "remove")
]}))
"""
        args = ["jmux", "review", "--json", "--timeout", "5", "--",
                self.reviewer("first", body), self.reviewer("second", body)]
        with subprocess.Popen(args, cwd=self.repo, env=self.env, text=True,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            assert proc.stderr is not None
            progress = proc.stderr.readline()
            extra.write_text("after")
            (self.home / "release").touch()
            out, err = proc.communicate(timeout=10)
            self.assertIn("first replied", progress, (out, progress, err))
            self.assertEqual(proc.returncode, 1, (out, err))
        report = json.loads(out)
        self.assertEqual([r["freshness"] for r in report["reviews"]], ["stale", "stale"])
        findings = {f["message"]: f["reviewers"] for f in report["findings"]}
        self.assertEqual(findings, {report["snapshot"]: ["first", "second"],
                                    "keep": ["first"], "remove": ["second"]})
        self.assertFalse((self.repo / "forbidden").exists())
        self.assertEqual(self.cmd("git", "show", ":source", cwd=self.repo), "staged")
        self.assertEqual(source.read_text(), "working\n")

    def test_review_pull_request(self):
        def git(*args):
            return self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                            *args, cwd=self.repo)
        git("switch", "-c", "topic")
        (self.repo / "source").write_text("topic change\n")
        git("add", "source")
        git("commit", "-qm", "topic")
        git("switch", "main")
        (self.repo / "other").write_text("base only\n")
        git("add", "other")
        git("commit", "-qm", "base")
        (self.repo / "dirty").write_text("local only")
        body = """
assert "+topic change" in snapshot["patch"]
assert b"base only" not in raw and b"local only" not in raw
print(json.dumps({"findings": [dict(path="source", line=1, message="check this")]}))
"""
        subdir = self.repo / "nested"
        subdir.mkdir()
        args = ["--base", "main", "--head", "topic", "--",
                self.reviewer("one", body), self.reviewer("two", body)]
        report = json.loads(self.cmd("jmux", "review", "--json", *args, cwd=subdir))
        self.assertEqual(report["head"], git("rev-parse", "topic"))
        self.assertEqual(report["base"], git("rev-parse", "main"))
        self.assertEqual([r["freshness"] for r in report["reviews"]], ["current", "current"])
        self.assertEqual(git("branch", "--show-current"), "main")
        git("switch", "topic")
        text = self.cmd("jmux", "review", *args, cwd=subdir)
        self.assertIn(f"{self.repo}/source:1:1:", text)
        self.assertEqual(text.count("check this"), 1)
        quickfix = self.home / "quickfix"
        quickfix.write_text(text + "\n")
        self.cmd("nvim", "--headless", "-u", "NONE", "-i", "NONE", "-n", "-q", str(quickfix),
                 "-c", "if expand('%:p') !=# getcwd().'/source' || getqflist()[0].lnum != 1 | cquit | endif",
                 "-c", "qa!", cwd=self.repo)

    def test_review_head_paths(self):
        self.cmd("git", "switch", "-c", "topic", cwd=self.repo)
        (self.repo / "file").write_text("topic file")
        (self.repo / "folder").mkdir()
        (self.repo / "folder/child").write_text("topic child")
        (self.repo / "normal").write_text("other finding")
        self.cmd("git", "add", ".", cwd=self.repo)
        self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "commit", "-qm", "topic", cwd=self.repo)
        self.cmd("git", "switch", "main", cwd=self.repo)
        (self.repo / "file").mkdir()
        (self.repo / "folder").write_text("local file")
        body = """
paths = ["file", "folder/child", "normal"]
print(json.dumps({"findings": [dict(path=p, line=1, message=p) for p in paths]}))
"""
        args = ["jmux", "review", "--json", "--base", "main", "--head", "topic", "--"]
        good = self.reviewer("good", body)
        other = self.reviewer("other", body)
        report = json.loads(self.cmd(*args, good, other, cwd=self.repo))
        self.assertEqual([f["path"] for f in report["findings"]], ["file", "folder/child", "normal"])
        text = subprocess.run(["jmux", "review", "--base", "main", "--head", "topic", "--", good, other],
                              cwd=self.repo, env=self.env, text=True, capture_output=True,
                              timeout=15, check=True)
        self.assertIn(f"{self.repo}/normal:1:1:", text.stdout)
        self.assertNotIn(f"{self.repo}/file:1:1:", text.stdout)
        self.assertIn('"file" line 1', text.stderr)
        self.assertIn('"folder/child" line 1', text.stderr)
        mixed = self.reviewer("mixed", body.replace('"file",', '"folder", "file",'))
        report = json.loads(self.cmd(*args, good, mixed, cwd=self.repo, expected=1))
        self.assertIn("folder", report["reviews"][1]["error"])
        self.assertEqual([f["path"] for f in report["findings"]], ["file", "folder/child", "normal"])
        for finding in report["findings"]:
            self.assertEqual(finding["reviewers"], ["good", "mixed"])

    def test_review_partial_results(self):
        (self.repo / "file").write_text("change")
        good = self.reviewer("good", """
f = dict(path="file", line=1, message="keep me")
print(json.dumps({"findings": [f, f]}))
""")
        invalid = self.reviewer("invalid", "print('looks fine')")
        slow = self.reviewer("slow", "time.sleep(20)")
        failed = self.reviewer("failed", "print('{\"findings\":[]}')\nsys.exit(7)")
        report = json.loads(self.cmd("jmux", "review", "--json", "--timeout", "2", "--",
                                     good, invalid, slow, failed, cwd=self.repo, expected=1))
        self.assertEqual(report["findings"], [
            {"path": "file", "line": 1, "message": "keep me", "reviewers": ["good"]},
        ])
        results = report["reviews"]
        self.assertNotIn("error", results[0])
        self.assertIn("findings", results[1]["error"])
        self.assertIn("deadline", results[2]["error"])
        self.assertIn("exit status 7", results[3]["error"])

    def test_review_moving_ref(self):
        self.review_moving_ref(delete=False)

    def test_review_moving_ref_deletes_file(self):
        self.review_moving_ref(delete=True)

    def review_moving_ref(self, delete):
        self.cmd("git", "branch", "base", cwd=self.repo)
        (self.repo / "file").write_text("added")
        self.cmd("git", "add", "file", cwd=self.repo)
        commit = ["git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                  "commit", "-qm"]
        self.cmd(*commit, "add file", cwd=self.repo)
        original = self.cmd("git", "rev-parse", "HEAD", cwd=self.repo)
        fast = self.reviewer("fast", """print('{"findings":[]}')""")
        slow = self.reviewer("waiting", """
while not (repo.parent / "release").exists():
    time.sleep(0.02)
print('{"findings":[{"path":"file","line":1,"message":"check this"}]}')
""")
        args = ["jmux", "review", "--json", "--timeout", "5", "--base", "base", "--", fast, slow]
        with subprocess.Popen(args, cwd=self.repo, env=self.env, text=True,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            assert proc.stderr is not None
            progress = proc.stderr.readline()
            if delete:
                self.cmd("git", "rm", "file", cwd=self.repo)
            self.cmd(*commit, "move head", "--allow-empty", cwd=self.repo)
            (self.home / "release").touch()
            out, err = proc.communicate(timeout=10)
            self.assertIn("fast replied", progress, (out, progress, err))
            self.assertEqual(proc.returncode, 1, (out, err))
        report = json.loads(out)
        self.assertEqual(report["head"], original)
        self.assertEqual([r["freshness"] for r in report["reviews"]], ["stale", "stale"])
        self.assertEqual(report["findings"], [
            {"path": "file", "line": 1, "message": "check this", "reviewers": ["waiting"]},
        ])

    def test_review_dirty_submodule(self):
        nested = self.repo / "library"
        self.cmd("git", "clone", "-q", str(self.repo), str(nested))
        self.cmd("git", "add", "library", cwd=self.repo)
        self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "commit", "-qm", "link", cwd=self.repo)
        (nested / "file").write_text("before")
        fast = self.reviewer("fast", """print('{"findings":[]}')""")
        slow = self.reviewer("waiting", """
while not (repo.parent / "release").exists():
    time.sleep(0.02)
print('{"findings":[]}')
""")
        args = ["jmux", "review", "--json", "--timeout", "5", "--", fast, slow]
        with subprocess.Popen(args, cwd=self.repo, env=self.env, text=True,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            assert proc.stderr is not None
            progress = proc.stderr.readline()
            (nested / "file").write_text("after")
            (self.home / "release").touch()
            out, err = proc.communicate(timeout=10)
            self.assertIn("fast replied", progress, (out, progress, err))
            self.assertEqual(proc.returncode, 1, (out, err))
        report = json.loads(out)
        self.assertEqual(report["dirty_submodules"], ["library"])
        self.assertEqual([r["freshness"] for r in report["reviews"]], ["unknown", "unknown"])

    def test_task_handoff(self):
        def task(*args, expected=0):
            return self.cmd("jmux", "task", *args, cwd=self.repo, expected=expected)

        editor = self.home / "bin" / "edit-note"
        editor.write_text("""#!/bin/sh
test -f "$1" || exit 2
printf '%s\\n' "$NOTE" >> "$1"
""")
        editor.chmod(0o755)
        self.env.update(EDITOR=str(editor), NOTE="Private ticket")
        task("new", "API-42")
        task("new", "API-42", expected=1)
        self.env["NOTE"] = "Acceptance criteria"
        task("edit", "API-42")
        self.env["NOTE"] = "Next test"
        task("handoff", "API-42")
        self.env["EDITOR"] = "/usr/bin/false"
        task("edit", "API-42", expected=1)
        self.assertIn("API-42", task("list"))
        sub = self.repo / "sub"
        sub.mkdir()
        note = self.cmd("jmux", "task", "show", "API-42", cwd=sub)
        self.assertIn("Private ticket\nAcceptance criteria", note)
        self.assertIn("Next test", note)
        self.assertEqual(self.cmd("git", "status", "--porcelain", cwd=self.repo), "")
        other = self.home / "other"
        self.cmd("git", "worktree", "add", "-q", "--detach", str(other), cwd=self.repo)
        self.assertEqual(self.cmd("jmux", "task", "list", cwd=other), "")

    def test_prepare(self):
        def git(*args):
            return self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                            *args, cwd=self.repo)
        git("switch", "-c", "topic")
        self.cmd("jmux", "prepare", "commit", cwd=self.repo, expected=1)
        (self.repo / "migrations").mkdir()
        (self.repo / "migrations/001.sql").write_text("staged\n")
        (self.repo / "Makefile").write_text("verify:\n\t@true\n")
        git("add", ".")
        (self.repo / "local").write_text("private")
        before = git("status", "--porcelain")
        self.cmd("jmux", "check", "--", "make", "verify", cwd=self.repo)
        draft = self.cmd("jmux", "prepare", "commit", cwd=self.repo)
        self.assertIn("migrations/001.sql", draft)
        self.assertIn("Migration", draft)
        self.assertNotIn("private", draft)
        self.assertIn("make verify", draft)
        self.assertIn("whole checkout", draft)
        self.assertIn("outside the selected diff", draft)
        self.assertEqual(git("status", "--porcelain"), before)
        git("commit", "-qm", "Add schema")
        git("add", "local")
        before = git("status", "--porcelain")
        refs = git("show-ref")
        draft = self.cmd("jmux", "prepare", "pr", "main", cwd=self.repo)
        self.assertIn("Add schema", draft)
        self.assertIn("migrations/001.sql", draft)
        self.assertNotIn("private", draft)
        self.assertIn("stale", draft)
        self.assertEqual(git("status", "--porcelain"), before)
        self.assertEqual(git("show-ref"), refs)

    def test_task_rejected_draft(self):
        editor = self.home / "bin" / "edit-note"
        editor.write_text('#!/bin/sh\ncat "$HOME/input" > "$1"\n')
        editor.chmod(0o755)
        self.env.update(EDITOR=str(editor))
        source = self.home / "input"
        source.write_text("original")
        self.cmd("jmux", "task", "new", "issue", cwd=self.repo)
        for data in (b"pasted\x1b[31mtext", b"one\rtwo", b"", b"x" * (1024 * 1024 + 100)):
            with self.subTest(size=len(data)):
                source.write_bytes(data)
                result = subprocess.run(["jmux", "task", "edit", "issue"], check=False, cwd=self.repo,
                                        env=self.env, capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 1)
                self.assertIn("draft saved to ", result.stderr)
                draft = Path(result.stderr.split("draft saved to ")[1].removesuffix(")\n"))
                self.assertTrue(draft.is_relative_to(self.home / ".local/state/jmux"))
                self.assertEqual(draft.read_bytes(), data)
                self.assertEqual(draft.stat().st_mode & 0o777, 0o600)
                self.assertIn("original", self.cmd("jmux", "task", "show", "issue", cwd=self.repo))

    def test_task_overlapping_edits(self):
        editor = self.home / "bin" / "edit-note"
        editor.write_text("""#!/bin/sh
set -e
echo original > "$1"
""")
        editor.chmod(0o755)
        self.env.update(EDITOR=str(editor))
        self.cmd("jmux", "task", "new", "issue", cwd=self.repo)
        editor.write_text("""#!/bin/sh
set -e
echo newer | jmux task edit issue --stdin
echo unsaved > "$1"
""")
        result = subprocess.run(["jmux", "task", "edit", "issue"], check=False, cwd=self.repo, env=self.env,
                                capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 1)
        self.assertIn("newer", self.cmd("jmux", "task", "show", "issue", cwd=self.repo))
        drafts = list((self.home / ".local/state/jmux").glob("unsaved-*.md"))
        self.assertEqual(len(drafts), 1, result.stderr)
        self.assertIn(str(drafts[0]), result.stderr)
        self.assertEqual(drafts[0].read_text().strip(), "unsaved")
        self.assertEqual(drafts[0].stat().st_mode & 0o777, 0o600)

    def test_inspect(self):
        (self.repo / "AGENTS.md").write_text("Run `make verify` before handoff.\n")
        (self.repo / "Makefile").write_text("probe := $(shell touch executed)\nverify:\n\t@touch ran\n")
        workflows = self.repo / ".github/workflows"
        workflows.mkdir(parents=True)
        (workflows / "ci.yml").write_text("jobs:\n  build:\n    steps:\n      - run: make verify\n")
        subdir = self.repo / "src"
        subdir.mkdir()

        def inspect():
            report = json.loads(self.cmd("jmux", "inspect", "--json", cwd=subdir))
            self.assertEqual(report["root"], str(self.repo))
            self.assertIn("AGENTS.md", report["instructions"])
            self.assertEqual(len(report["checks"]), 1)
            return report["checks"][0]

        item = inspect()
        self.assertEqual(item["command"], "make verify")
        self.assertEqual(item["status"], "missing")
        self.assertCountEqual(item["sources"], ["AGENTS.md:1", "Makefile:2", ".github/workflows/ci.yml:4"])
        self.assertIn("make verify", self.cmd("jmux", "inspect", cwd=subdir))
        self.assertFalse((self.repo / "executed").exists())
        self.assertFalse((self.repo / "ran").exists())
        (self.repo / "Makefile").write_text("verify:\n\t@true\n")
        self.cmd("jmux", "check", "--", "make", "verify", cwd=self.repo)
        self.assertEqual(inspect()["status"], "exit 0")
        (self.repo / "source").write_text("changed")
        self.assertEqual(inspect()["status"], "stale")
        self.cmd("jmux", "check", "--", "make", "verify", cwd=subdir, expected=2)
        self.assertEqual(inspect()["status"], "stale")
        (self.repo / "Makefile").write_text("verify:\n\t@false\n")
        self.cmd("jmux", "check", "--", "make", "verify", cwd=self.repo, expected=2)
        self.assertEqual(inspect()["status"], "failed")

    def test_inspect_symlinked_checkout(self):
        alias = self.home / "alias"
        alias.symlink_to(self.repo, target_is_directory=True)
        (self.repo / "Makefile").write_text("verify:\n\t@true\n")
        self.env["PWD"] = str(alias)
        self.cmd("jmux", "check", "--", "make", "verify", cwd=alias)
        for cwd in (self.repo, alias):
            self.env["PWD"] = str(cwd)
            report = json.loads(self.cmd("jmux", "inspect", "--json", cwd=cwd))
            self.assertEqual(report["checks"][0]["status"], "exit 0")
            self.assertIn("inputs match", self.cmd("jmux", "log", cwd=cwd))

    def test_inspect_partial_report(self):
        (self.repo / "AGENTS.md").write_text("Run `make verify`.\n")
        (self.repo / "README.md").write_text("x" * (1024 * 1024 + 1) + "\n`make lint`\n")
        (self.repo / ".github").mkdir()
        (self.repo / ".github/workflows").write_text("not a directory")
        report = json.loads(self.cmd("jmux", "inspect", "--json", cwd=self.repo))
        self.assertEqual([c["command"] for c in report["checks"]], ["make lint", "make verify"])
        self.assertEqual(report["checks"][0]["sources"], ["README.md:2"])
        self.assertTrue(any("README.md" in w for w in report["warnings"]))
        self.assertTrue(any(".github/workflows" in w for w in report["warnings"]))
        text = subprocess.run(["jmux", "inspect"], cwd=self.repo, env=self.env, check=True,
                              capture_output=True, text=True, timeout=15)
        self.assertIn("make verify", text.stdout)
        self.assertIn("README.md:1", text.stderr)
        self.assertIn(".github/workflows", text.stderr)

    def test_inspect_timeout(self):
        (self.repo / "Makefile").write_text("test:\n\t@sleep 10\n")
        args = ["jmux", "check", "--timeout", "2", "--", "make", "test"]
        def inspect():
            return json.loads(self.cmd("jmux", "inspect", "--json", cwd=self.repo))["checks"][0]
        with subprocess.Popen(args, cwd=self.repo, env=self.env, stdout=subprocess.DEVNULL) as proc:
            self.wait(lambda: inspect()["status"] == "running")
            self.assertEqual(proc.wait(timeout=6), 124)
        item = inspect()
        self.assertEqual(item["status"], "timeout")
        self.assertEqual(item["timeout_seconds"], 2)
        self.assertIn("timeout", self.cmd("jmux", "log", item["id"], cwd=self.repo))

    def test_evidence(self):
        self.cmd("jmux", "check", "--", "sh", "-c", "echo failure; exit 17", expected=17)
        history = self.cmd("jmux", "log")
        self.assertIn("exit=17", history)
        self.assertIn("inputs unknown", history)
        self.assertTrue(self.cmd("jmux", "log", history[:8]).endswith("failure"))
        self.cmd("jmux", "check", "--", "echo", "ok")
        self.assertIn("exit 0", self.cmd("jmux", "log"))
        t = time.monotonic()
        self.cmd("jmux", "check", "--timeout", "1", "--", "sh", "-c",
                 "trap '' TERM; sleep 2; touch survived", expected=124)
        self.assertLess(time.monotonic()-t, 3)
        self.assertIn("timeout", self.cmd("jmux", "log"))
        time.sleep(1)
        self.assertFalse((self.home / "survived").exists())

    def test_check_inputs(self):
        folder = self.repo / "src"
        folder.mkdir()
        source = self.repo / "outside src"
        source.write_text("original")
        self.cmd("jmux", "check", "--", "true", cwd=folder)
        history = self.cmd("jmux", "log", cwd=folder)
        self.assertIn("inputs match", history)
        check_id = history[:8]
        self.assertIn("inputs unknown", self.cmd("jmux", "log", check_id, cwd=self.repo))
        source.write_text("modified")
        self.assertIn("inputs changed", self.cmd("jmux", "log", check_id, cwd=folder))
        source.write_text("original")
        self.assertIn("inputs match", self.cmd("jmux", "log", check_id, cwd=folder))
        self.cmd("jmux", "check", "--", "sh", "-c", "echo edit > file", cwd=folder)
        history = self.cmd("jmux", "log", cwd=folder)
        self.assertIn("inputs changed during check", history)
        self.assertIn("exit=0", history)

    def test_legacy_check_history(self):
        self.cmd("jmux", "check", "--", "echo", "legacy", cwd=self.repo)
        database = self.home / ".local/state/jmux/fleet.db"
        with sqlite3.connect(database) as db:
            db.execute("DROP TABLE check_inputs")
        history = self.cmd("jmux", "log", cwd=self.repo)
        self.assertIn("inputs unknown", history)
        self.assertTrue(self.cmd("jmux", "log", history[:8], cwd=self.repo).endswith("legacy"))

    def test_inventory(self):
        self.server()
        for i in range(25):
            path = self.home / f"task {i}"
            opt = ("--detach",) if i == 0 else ("-b", f"feat/{i}")
            self.cmd("git", "-C", str(self.repo), "worktree", "add", "-q", *opt, str(path))
            self.tmux("new-session", "-d", "-s", f"task-{i}", "-c", str(path))
        self.tmux("rename-session", "-t", "=task-1:", "renamed")
        self.tmux("new-session", "-d", "-s", "api", "-c", str(self.home))
        times = []
        data = ""
        for _ in range(6):
            start = time.monotonic()
            data = self.cmd("jmux", "list")
            times.append(round(1000*(time.monotonic()-start)))
        self.assertIn("s:renamed\t", data)
        self.assertIn("w:" + str(self.repo), data)
        self.assertIn("detached@", data)
        self.assertEqual(len(data.splitlines()), 28)
        print("25 worktrees, list median ms", statistics.median(times[1:]))
        (self.home / "pins").write_text("")
        self.assertIn("feat/24", self.cmd("jmux", "list"))
        self.attach(95)
        self.popup("renamed")

    def popup(self, needle):
        start = time.monotonic()
        os.write(self.fd, b"\x01f")
        data = ""
        while time.monotonic() - start < 4 and needle not in data:
            data += self.read()
        self.assertIn(needle, data[-10000:])
        print("popup visible within ms", round(1000*(time.monotonic()-start)))

    def wait_ready(self, pane):
        self.wait(lambda: "ready" in self.tmux("capture-pane", "-p", "-t", pane))

    def event(self, pane, name, **fields):
        data = dict(hook_event_name=name, **fields)
        data.setdefault("session_id", "test")
        before = self.tmux("capture-pane", "-p", "-S", "-", "-t", pane).count("handled")
        self.tmux("send-keys", "-t", pane, "-l", json.dumps(data))
        self.tmux("send-keys", "-t", pane, "Enter")
        self.wait(lambda: self.tmux("capture-pane", "-p", "-S", "-", "-t", pane).count("handled") > before)

    def test_transcripts(self):
        def archive(*args, cwd=self.repo, expected=0):
            return self.cmd("jmux", "transcript", *args, cwd=cwd, expected=expected)

        self.server()
        sub = self.repo / "sub"
        sub.mkdir()
        for task in ("API-42", "API-43"):
            subprocess.run(["jmux", "task", "new", task, "--stdin"], input="private ticket",
                           cwd=self.repo, env=self.env, text=True, capture_output=True, check=True, timeout=5)
        self.cmd("jmux", "run", "--task", "missing", "claude", cwd=sub, expected=1)
        for provider, directory in (("claude", ".claude/projects/api"), ("codex", ".codex/sessions")):
            pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                             "-c", str(sub), f"exec jmux run --task API-42 {provider}")
            self.wait_ready(pane)
            folder = self.home / directory
            folder.mkdir(parents=True)
            original = folder / "original.jsonl"
            prompt = json.dumps({"prompt": "private-%_needle", "provider": provider})
            original.write_text(prompt + "\n")
            self.event(pane, "SessionStart", session_id="original", transcript_path=None)
            self.event(pane, "UserPromptSubmit", session_id="original", transcript_path=str(original))
            reply = json.dumps({"reply": "first answer"})
            original.write_text(f"{prompt}\n{reply}\n")
            self.event(pane, "Stop", session_id="original", transcript_path=str(original))
            original.unlink()
            if provider == "claude":
                self.event(pane, "SessionEnd", reason="clear", session_id="original", transcript_path=str(original))
            new = folder / "new.jsonl"
            new.write_text('{"prompt":"fresh start"}\n')
            self.event(pane, "SessionStart", source="clear", session_id="new", transcript_path=str(new))
            new.write_text('{"prompt":"fresh start"}\n{"reply":"last words"}\n')
            self.event(pane, "SessionEnd", session_id="new", transcript_path=str(new))
            new.unlink()
            self.tmux("kill-pane", "-t", pane)

        self.assertEqual(len(archive("list", "API-42").splitlines()), 4)
        self.assertEqual(archive("list", "API-43"), "")
        self.assertEqual(archive("search", "needle", "API-43"), "")
        self.assertEqual(archive("search", "private-abcneedle"), "")
        matches = archive("search", "%_needle", "API-42", cwd=sub).splitlines()
        self.assertEqual(len(matches), 2)
        for row in matches:
            ident, task, provider = row.split()[:3]
            self.assertEqual(task, "API-42")
            self.assertNotIn("needle", row)
            records = [json.loads(line) for line in archive("show", ident).splitlines()]
            self.assertEqual(records, [{"prompt": "private-%_needle", "provider": provider},
                                       {"reply": "first answer"}])
        self.assertEqual(len(archive("search", "fresh start").splitlines()), 2)
        self.assertEqual(archive("search", "fresh start"), archive("search", "last words"))
        other = self.home / "other"
        self.cmd("git", "worktree", "add", "-q", "--detach", str(other), cwd=self.repo)
        self.assertEqual(archive("list", cwd=other), "")
        archive("show", matches[-1].split()[0], cwd=other, expected=1)
        self.assertEqual(self.cmd("git", "status", "--porcelain", cwd=self.repo), "")
        (self.repo / "change").write_text("public")
        self.cmd("git", "add", "change", cwd=self.repo)
        body = """assert b"needle" not in raw and b"fresh start" not in raw
print('{"findings":[]}')"""
        self.cmd("jmux", "review", "--", self.reviewer("a", body), self.reviewer("b", body), cwd=self.repo)
        self.assertNotIn("needle", self.cmd("jmux", "prepare", "commit", cwd=self.repo))
        self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "commit", "-qm", "public change", cwd=self.repo)
        self.assertNotIn("needle", self.cmd("jmux", "prepare", "pr", "HEAD^", cwd=self.repo))

    def test_transcript_survives_unavailable_review_pane(self):
        self.server()
        subprocess.run(["jmux", "task", "new", "API-42", "--stdin"], input="private ticket",
                       cwd=self.repo, env=self.env, text=True, capture_output=True, check=True, timeout=5)
        transcript = self.home / ".codex/sessions/review.jsonl"
        transcript.parent.mkdir()
        transcript.write_text('{"reply":"private review"}\n')
        pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                         "-c", str(self.repo), "-e", f"JMUX_PREVIEW_BIN={SOURCE}/bin/jmux",
                         'export TMUX="$HOME/missing.sock,1,0"; exec jmux run --task API-42 codex')
        self.wait_ready(pane)
        self.event(pane, "UserPromptSubmit")
        self.event(pane, "Stop", transcript_path=str(transcript), last_assistant_message="private review")
        self.assertTrue(self.cmd("jmux", "transcript", "search", "private review", "API-42", cwd=self.repo))
        log = (self.home / ".local/state/jmux/events.jsonl").read_text()
        events = [json.loads(line) for line in log.splitlines()]
        self.assertTrue(any(e["msg"] == "hook.review_reply" and e["level"] == "ERROR"
                            and e["event"] == "Stop" for e in events))
        self.assertNotIn("private review", log)

    def test_shared_transcript(self):
        self.server()
        subprocess.run(["jmux", "task", "new", "API-42", "--stdin"], input="private ticket",
                       cwd=self.repo, env=self.env, text=True, capture_output=True, check=True, timeout=5)
        sessions = self.home / ".codex/sessions"
        sessions.mkdir()
        short, long = sessions / "short.jsonl", sessions / "long.jsonl"
        short.write_text('{"prompt":"hello"}\n')
        long.write_text(short.read_text() + '{"reply":"more"}\n')
        panes = []
        for _ in range(2):
            pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                             "-c", str(self.repo), "exec jmux run --task API-42 codex")
            self.wait_ready(pane)
            self.event(pane, "SessionStart", source="resume", session_id="shared")
            self.event(pane, "UserPromptSubmit", session_id="shared")
            panes.append(pane)

        with ThreadPoolExecutor(max_workers=2) as pool:
            stops = [pool.submit(self.event, pane, "Stop", session_id="shared", transcript_path=str(path))
                     for pane, path in zip(panes, (short, long))]
            for stop in stops:
                stop.result()
        self.assertEqual(self.cmd("jmux", "status"), "2 replies")
        self.event(panes[0], "SessionEnd", session_id="shared", transcript_path=str(short))
        self.tmux("kill-pane", "-t", panes[0])
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")
        rows = self.cmd("jmux", "transcript", "list", "API-42", cwd=self.repo).splitlines()
        self.assertEqual(len(rows), 1)
        ident = rows[0].split()[0]
        self.assertEqual(self.cmd("jmux", "transcript", "show", ident, cwd=self.repo), long.read_text().strip())

    def preview(self, kind="preview"):
        launcher = self.home / "integrations"
        launcher.mkdir()
        for file in (kind, kind + ".conf"):
            (launcher / file).symlink_to(SOURCE / "integrations" / file)
        if kind == "modal":
            (launcher / "controller.conf").symlink_to(SOURCE / "integrations/controller.conf")
        if kind in ("controller", "modal"):
            (launcher / "sidebar.conf").symlink_to(SOURCE / "integrations/sidebar.conf")
        binary = self.home / ("bin/jmux-preview" if kind == "preview" else f"bin/{kind}/jmux")
        binary.parent.mkdir(exist_ok=True)
        binary.symlink_to(SOURCE / "bin/jmux")
        self.socket = str(self.home / f".local/state/jmux-{kind}/{kind}.sock")
        self.start_preview(kind)

    def start_preview(self, kind):
        launcher = self.home / "integrations"
        child, self.fd = pty.fork()
        if not child:
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 38, 144, 0, 0))
            os.chdir(self.repo)
            os.execve(str(launcher / kind), [kind], self.env)
        self.addCleanup(os.waitpid, child, 0)
        self.addCleanup(os.close, self.fd)
        self.addCleanup(subprocess.run, ["tmux", "-S", self.socket, "kill-server"],
                        env=self.env.copy(), stderr=subprocess.DEVNULL, timeout=5)
        self.wait(lambda: self.preview_clients())
        if kind == "preview":
            self.wait(lambda: "workspace" in self.read())

    def preview_clients(self):
        return subprocess.run(["tmux", "-S", self.socket, "list-clients"], env=self.env,
                              check=False, capture_output=True, timeout=5).stdout.strip()

    def test_controller_restore(self):
        self.preview("controller")
        exe = str(self.home / "bin/controller/jmux")
        editor = self.home / "bin/nvim"
        editor.write_text('#!/bin/sh\necho opened >> "$HOME/editors"\nexec /bin/bash --norc\n')
        editor.chmod(0o755)
        session = "api/restore me"
        self.tmux("new-window", "-d", "-t", "home:", "-n", "Unknown", "-c", str(self.repo), exe, "run", "claude")
        self.wait_ready("home:Unknown")
        self.tmux("new-session", "-ds", session, "-c", str(self.repo), "-n", "Editor", "exec nvim")
        codex = self.tmux("new-window", "-P", "-F", "#{pane_id}", "-t", session + ":", "-n", "Agents",
                          "-c", str(self.repo), exe, "run", "codex", "do not repeat")
        claude = self.tmux("split-window", "-hP", "-F", "#{pane_id}", "-t", codex,
                           "-c", str(self.repo), exe, "run", "claude", "another private prompt")
        self.tmux("split-window", "-dfv", "-l", "32%", "-t", claude, "-c", str(self.repo))
        self.tmux("switch-client", "-t", claude)
        for pane, name in [(codex, "codex"), (claude, "claude")]:
            self.wait_ready(pane)
            self.event(pane, "SessionStart", session_id=name + "-123")
        def geometry():
            return self.tmux("list-panes", "-s", "-t", session, "-F",
                             "#{window_index} #{window_name} #{window_active} #{pane_active} "
                             "#{pane_left} #{pane_top} #{pane_width} #{pane_height} #{pane_current_path}")
        before = geometry()
        layout = self.home / ".local/state/jmux-controller/layout.json"
        self.tmux("refresh-client", "-S")
        def saved():
            self.read()
            return layout.exists() and all(name in layout.read_text() for name in ("claude-123", "codex-123"))
        self.wait(saved)
        self.assertNotIn("do not repeat", layout.read_text())
        self.assertNotIn("another private prompt", layout.read_text())
        self.assertEqual(layout.stat().st_mode & 0o077, 0)
        self.tmux("kill-server")
        self.wait(lambda: not self.preview_clients())
        self.start_preview("controller")
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_name}"), session)
        self.assertEqual(geometry(), before)
        self.tmux("send-keys", "-t", "home:Unknown", "pwd > shell-fallback", "Enter")
        self.wait(lambda: (self.repo / "shell-fallback").exists())
        self.assertEqual((self.repo / "shell-fallback").read_text().strip(), str(self.repo))
        self.wait(lambda: (self.home / "editors").read_text().count("opened") == 2)
        for provider, option in (("claude", "--resume"), ("codex", "resume")):
            path = self.home / ("args-" + provider)
            self.wait(lambda path=path, expected=[option, provider + "-123"]: json.loads(path.read_text()) == expected)
        self.assertEqual(self.tmux("list-sessions", "-F", "#{session_name}").splitlines(), [session, "home"])
        os.write(self.fd, b"input resumed\r")
        self.wait(lambda: (self.home / "input-claude").exists())
        self.tmux("kill-session", "-t", "home")
        self.wait(lambda: saved() and len(json.loads(layout.read_text())) == 1)
        self.tmux("kill-server")
        self.wait(lambda: not self.preview_clients())
        self.start_preview("controller")
        self.assertEqual(self.tmux("list-sessions", "-F", "#{session_name}"), session)
        self.assertEqual(geometry(), before)
        self.wait_ready(session + ":Agents")

    def test_controller_ghostty(self):
        self.env["TERM_PROGRAM"] = "ghostty"
        opener = self.home / "bin/open"
        opener.write_text("""#!/bin/sh
printf '%s\\n' "$@" >> "$HOME/ghostty-args"
sleep 0.2
touch "$HOME/opened"
""")
        opener.chmod(0o755)
        manager = self.home / "bin/aerospace"
        manager.write_text("""#!/bin/sh
echo "$@" >> "$HOME/manager"
case "$*" in
    "list-windows --monitor all --app-bundle-id com.mitchellh.ghostty "*)
        if [ -f "$HOME/opened" ]; then
            echo "102 $(sed -n 's/^--title=//p' "$HOME/ghostty-args" | tail -1)"
        fi ;;
    "close --window-id 102") rm "$HOME/opened" ;;
    "list-windows --focused "*) echo '101 com.mitchellh.ghostty' ;;
    "list-windows --workspace focused "*) printf '101\\n102\\n' ;;
esac
""")
        manager.chmod(0o755)
        self.preview("controller")
        log = self.home / "manager"
        self.wait(lambda: log.exists() and "resize --window-id 102 width 320" in log.read_text())
        self.assertIn("move --window-id 102 --boundaries workspace left", log.read_text())
        client = self.tmux("list-clients", "-F", "#{client_pid}")
        args = (self.home / "ghostty-args").read_text().splitlines()
        self.assertIn(f"HOME={self.home}", args)
        self.assertIn("--confirm-close-surface=false", args)
        self.assertIn("--window-padding-x=12,0", args)
        self.assertIn(f"XDG_STATE_HOME={self.home}/.local/state", args)
        self.assertTrue(any(value.startswith("PATH=") and str(self.home / "bin") in value for value in args))
        self.assertEqual(args[-3:], ["--sidebar", client, "101"])
        os.write(self.fd, b"\x01f")
        self.wait(lambda: not (self.home / "opened").exists())
        self.assertEqual((self.home / "ghostty-args").read_text().splitlines(), args)
        # Press again before Ghostty has registered the new sidebar.
        os.write(self.fd, b"\x01f\x01f")
        self.wait(lambda: log.read_text().count("close --window-id 102") == 2)
        self.assertEqual((self.home / "ghostty-args").read_text().splitlines(), args * 2)
        self.assertEqual(self.tmux("list-panes", "-a", "-F", "#{pane_id}"), "%0")

    def test_controller_switch_sessions(self):
        tree = self.home / "billing"
        self.cmd("git", "-C", str(self.repo), "worktree", "add", "-qb", "fix/refunds", str(tree))
        self.cmd("git", "-C", str(self.repo), "worktree", "add", "-qb", "closed-tree", str(self.home / "closed"))
        self.preview("controller")
        self.tmux("new-session", "-ds", "api/payments team", "-c", str(tree))
        self.tmux("new-window", "-t", "api/payments team:", "-n", "tests", "-c", str(tree))
        target = self.tmux("split-window", "-hP", "-t", "api/payments team:tests", "-F", "#{pane_id}")
        self.tmux("new-session", "-ds", "aaa")

        def active():
            return self.tmux("list-clients", "-F", "#{pane_id}")

        screen = self.popup_text("fix/refunds", b"\x01m")
        self.assertIn("api/payments team", screen)
        self.assertNotIn("closed-tree", screen)
        self.popup_text("No matches", b"closed-tree")
        os.write(self.fd, b"\x15rfnds\r")
        self.wait(lambda: active() == target)
        self.assertEqual(self.tmux("list-clients", "-F", "#{client_last_session}"), "home")
        self.popup_text("Sessions", b"\x01m")
        os.write(self.fd, b"\r")
        self.wait(lambda: active() == "%0")
        self.popup_text("home-ready", b"echo home-ready\r")
        self.popup_text("Sessions", b"\x01m")
        self.popup_text("home-ready", b"\x1b")
        os.write(self.fd, b"echo cancelled > still-home\r")
        self.wait(lambda: (self.repo / "still-home").exists())
        self.assertEqual(active(), "%0")
        self.assertEqual(self.tmux("list-panes", "-a", "-F", "#{@jmux_sidebar}"), "")

    def test_controller_close_session(self):
        self.preview("controller")
        self.tmux("new-session", "-ds", "feature", "-c", str(self.repo))
        self.tmux("new-session", "-ds", "feature-2", "-c", str(self.repo))
        dirty = self.repo / "uncommitted"
        dirty.write_text("keep")
        self.popup_text("Ctrl-x Close", b"\x01m")
        self.popup_text("Close feature-2?", b"feature-2\x18")
        self.popup_text("Ctrl-x Close", b"n")
        self.assertIn("feature-2", self.tmux("list-sessions"))
        self.popup_text("Close feature-2?", b"\x18")
        os.write(self.fd, b"y")
        self.wait(lambda: "feature-2" not in self.tmux("list-sessions"))
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_name}"), "home")
        self.popup_text("Sessions", b"\x01m")
        self.popup_text("Close home?", b"home\x18")
        os.write(self.fd, b"y")
        self.wait(lambda: self.tmux("list-sessions", "-F", "#{session_name}") == "feature")
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_name}"), "feature")
        self.assertEqual(dirty.read_text(), "keep")

    @unittest.skipUnless(shutil.which("fish"), "Fish worktree integration")
    def test_controller_setup(self):
        self.cmd("git", "-C", str(self.repo), "remote", "add", "origin", str(self.repo))
        (self.repo / ".env").write_text("sample")
        helper = self.home / ".config/fish/functions/__wt_setup.fish"
        helper.parent.mkdir(parents=True)
        helper.write_text("""function __wt_setup
    ln -s "$argv[1]/.env" "$argv[2]/.env"; or return 1
    echo 'echo installed >> installed'
end
""")
        self.preview("controller")
        self.popup_text("Pinned repositories", b"\x01n")
        self.popup_text("New branch", b"\r\rj\r")
        os.write(self.fd, b"feat/setup\r")
        tree = self.home / "dev/wt/api/feat-setup"
        self.wait(lambda: (tree / "installed").exists())
        self.assertEqual((tree / ".env").resolve(), self.repo / ".env")
        self.assertEqual((tree / "installed").read_text(), "installed\n")
        self.assertEqual(self.tmux("list-panes", "-s", "-F", "#{window_panes}"), "1")

    def test_controller_cycle_windows(self):
        self.preview("controller")
        self.tmux("new-window", "-d", "-n", "second")
        self.tmux("new-window", "-d", "-n", "third")
        for index in ("2", "3", "1"):
            os.write(self.fd, b"\x01\t")
            self.wait(lambda index=index: self.tmux("list-clients", "-F", "#{window_index}") == index)

    def test_dashboard(self):
        self.server()
        self.attach()
        pane = self.tmux("new-session", "-dP", "-F", "#{pane_id}", "-s", "billing",
                         "-c", str(self.repo), "exec jmux run codex")
        self.wait_ready(pane)
        self.event(pane, "UserPromptSubmit", session_id="live")
        sessions = self.home / ".codex/sessions"
        sessions.mkdir()
        for name in ("live", "past"):
            meta = {"id": name, "cwd": str(self.repo)}
            message = {"type": "message", "role": "user", "content": [{"type": "input_text", "text": name + " totals"}]}
            records = [{"type": "session_meta", "payload": meta}, {"type": "response_item", "payload": message}]
            (sessions / f"rollout-{name}.jsonl").write_text("".join(json.dumps(x) + "\n" for x in records))
        self.popup_text("live totals", b"jmux dashboard\r")
        self.popup_text("back", b"\x0c")
        self.popup_text("billing", b"\x08")
        self.popup_text("past totals", b"3")
        self.assertFalse((self.home / "args-codex").exists())
        os.write(self.fd, b"/live\r\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pane)
        self.assertEqual(len(self.tmux("list-panes", "-a").splitlines()), 2)
        self.popup_text("billing", b"\x01g")
        self.popup_text("past totals", b"3")
        os.write(self.fd, b"/past\r\r")
        args = self.home / "args-codex"
        self.wait(args.exists)
        self.assertEqual(json.loads(args.read_text()), ["resume", "past"])
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_name} #{pane_current_path}"),
                         f"billing {self.repo}")
        self.assertIn("Codex working", self.cmd("jmux", "list"))

    def test_dashboard_account_limits(self):
        self.server()
        self.attach()
        sessions = self.home / ".codex/sessions"
        sessions.mkdir()
        reset = int(time.time()) + 3600
        records = [
            {"type": "session_meta", "payload": {"id": "demo", "cwd": str(self.repo)}},
            {"type": "response_item", "payload": {"type": "message", "role": "user", "content": "Sample totals"}},
            {"timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "type": "event_msg",
             "payload": {"type": "token_count", "rate_limits": {"limit_id": "codex", "primary": {
                 "window_minutes": 10080, "used_percent": 23, "resets_at": reset}}}},
        ]
        (sessions / "rollout-demo.jsonl").write_text("".join(json.dumps(x) + "\n" for x in records))
        claude = self.home / ".claude"
        claude.mkdir(exist_ok=True)
        (claude / "jmux-limits.json").write_text(json.dumps({"five_hour": {"used_percentage": 41, "resets_at": reset}}))
        self.popup_text("No tracked agents", b"\x01g")
        screen = self.popup_text("77%", b"3")
        self.assertIn("59%", screen)
        self.popup_text("No local conversations", b"\x0c")
        self.popup_text("Sample totals", b"\x08")
        self.assertFalse((self.home / "args-codex").exists())

    def test_dashboard_agent_worktrees(self):
        self.server()
        self.attach()
        tree = self.home / "checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        for name, path in [("primary", self.repo), ("renamed", tree)]:
            pane = self.tmux("new-session", "-dP", "-F", "#{pane_id}", "-s", name,
                             "-c", str(path), "exec jmux run codex")
            self.wait_ready(pane)
        view = self.popup_text("fix/refunds", b"\x01g")
        self.assertIn("api", view)
        self.assertIn("no hook yet", view)
        os.write(self.fd, b"api refunds\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "renamed")

    def test_dashboard_projects(self):
        self.preview("modal")
        other = self.home / "billing app"
        self.cmd("git", "init", "-q", str(other))
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("Local pins", b"2")
        self.popup_text("Git path", b"\x0e")
        self.popup_text("billing app", b"~/billing app\r")
        pins = self.home / "pins"
        self.wait(lambda: str(other) in pins.read_text())
        self.popup_text("Unpin ", b"\x10")
        self.popup_text("Local pins", b"y")
        self.assertEqual(pins.read_text(), f"{self.repo}\n{self.home}/missing\n")
        self.assertTrue((other / ".git").exists())
        self.popup_text("all projects", b"\x0f")

    def test_dashboard_close_session(self):
        self.server()
        tree = self.home / "refund checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        self.tmux("new-session", "-d", "-s", "root", "-c", str(self.repo))
        self.tmux("new-session", "-d", "-s", "renamed", "-c", str(tree))
        self.tmux("new-window", "-d", "-t", "renamed:", "-c", str(tree))
        (tree / "unsaved").write_text("keep")
        pins = self.home / "pins"
        before = pins.read_text()
        self.attach()
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("fix/refunds", b"2")
        self.popup_text("renamed", b"refunds")
        self.popup_text("Closed", b"\x18")
        self.assertEqual(set(self.tmux("list-sessions", "-F", "#{session_name}").splitlines()), {"desk", "root"})
        self.assertEqual((tree / "unsaved").read_text(), "keep")
        self.assertEqual(pins.read_text(), before)
        self.popup_text("root", b"\x08")
        self.popup_text("Closed", b"\x18")
        self.assertEqual(self.tmux("list-sessions", "-F", "#{session_name}"), "desk")
        self.assertEqual(pins.read_text(), before)

    def test_dashboard_session_guards(self):
        self.server()
        tree = self.home / "checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        self.tmux("new-session", "-d", "-s", "main", "-c", str(self.repo))
        self.tmux("new-session", "-d", "-s", "billing", "-c", str(tree))
        self.attach()
        self.tmux("switch-client", "-t", "main")
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("fix/refunds", b"2")
        self.popup_text("switch away", b"\x18")
        self.popup_text("billing", b"\x0a")
        self.popup_text("Delete worktree and close session", b"\x04")
        self.tmux("kill-session", "-t", "billing")
        self.tmux("new-session", "-d", "-s", "billing", "-c", str(tree))
        self.popup_text("close billing first", b"yes\r")
        self.assertTrue(tree.is_dir())
        self.assertEqual(set(self.tmux("list-sessions", "-F", "#{session_name}").splitlines()),
                         {"main", "desk", "billing"})

    def test_dashboard_detached_worktree(self):
        self.server()
        tree = self.home / "detached"
        self.cmd("git", "worktree", "add", "--detach", "-q", str(tree), cwd=self.repo)
        self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "commit", "-qm", "only here", "--allow-empty", cwd=tree)
        sha = self.cmd("git", "rev-parse", "HEAD", cwd=tree)
        self.tmux("new-session", "-d", "-s", "local", "-c", str(tree))
        self.attach()
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("detached@", b"2")
        self.popup_text(sha[:7], b"\x0a")
        self.popup_text("Delete worktree", b"\x04")
        self.popup_text("create a branch", b"yes\r")
        self.assertEqual(self.cmd("git", "rev-parse", "HEAD", cwd=tree), sha)
        self.assertIn("local", self.tmux("list-sessions", "-F", "#{session_name}"))
        self.cmd("git", "branch", "saved", cwd=tree)
        self.popup_text("Delete worktree", b"\x04")
        self.popup_text("Local pins", b"yes\r")
        self.assertFalse(tree.exists())
        self.assertEqual(self.cmd("git", "rev-parse", "saved", cwd=self.repo), sha)

    def test_dashboard_delete_worktree(self):
        self.server()
        tree = self.home / "refund checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        self.tmux("new-session", "-d", "-s", "billing", "-c", str(tree))
        history = self.home / ".codex/sessions"
        history.mkdir()
        records = [
            {"type": "session_meta", "payload": {"id": "refunds", "cwd": str(tree)}},
            {"type": "response_item", "payload": {"type": "message", "role": "user", "content": "Refund history"}},
        ]
        saved = history / "rollout-refunds.jsonl"
        saved.write_text("".join(json.dumps(r) + "\n" for r in records))
        before = saved.read_bytes()
        self.attach()
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("fix/refunds", b"2")
        self.popup_text("Select a linked worktree", b"\x04")
        self.popup_text("billing", b"\x0a")
        self.popup_text("Delete worktree and close session", b"\x04")
        self.popup_text("Local pins", b"\x1b")
        self.assertTrue(tree.is_dir())
        dirty = tree / "keep"
        dirty.write_text("local changes")
        self.popup_text("Delete worktree", b"\x04")
        self.popup_text("git:", b"yes\r")
        self.assertEqual(dirty.read_text(), "local changes")
        self.assertIn("billing", self.tmux("list-sessions", "-F", "#{session_name}"))
        dirty.unlink()
        (self.repo / ".git/info/exclude").write_text("ignored.txt\n")
        (tree / "ignored.txt").write_text("local files")
        self.popup_text("ignored files", b"\x04")
        self.popup_text("Local pins", b"yes\r")
        self.assertFalse(tree.exists())
        self.assertEqual(self.tmux("list-sessions", "-F", "#{session_name}"), "desk")
        self.cmd("git", "show-ref", "--verify", "refs/heads/fix/refunds", cwd=self.repo)
        self.assertEqual(saved.read_bytes(), before)
        self.popup_text("Refund history", b"3")
        self.popup_text("original directory unavailable", b"\r")
        self.assertFalse((self.home / "args-codex").exists())

    def test_dashboard_worktrees(self):
        self.server()
        tree = self.home / "refund checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        self.tmux("new-session", "-d", "-s", "renamed", "-c", str(tree))
        sessions = self.home / ".codex/sessions"
        sessions.mkdir()
        records = [
            {"type": "session_meta", "payload": {"id": "fix", "cwd": str(tree)}},
            {"type": "response_item", "payload": {"type": "message", "role": "user",
                                                  "content": [{"type": "input_text", "text": "Check invoice totals"}]}},
            {"type": "event_msg", "payload": {"type": "token_count", "info": {
                "total_token_usage": {"input_tokens": 321, "output_tokens": 54}}}},
        ]
        (sessions / "rollout-fix.jsonl").write_text("".join(json.dumps(x) + "\n" for x in records))
        self.attach()
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("fix/refunds", b"2")
        self.popup_text("▸", b"\x08")
        self.popup_text("fix/refunds", b"\x0c")
        info = self.popup_text("Check invoice totals", b"\x0a")
        self.assertIn("renamed", info)
        self.assertIn("Created", info)
        self.assertIn("321", info)
        self.popup_text("api", b"\x0b")
        self.popup_text("No matches", b"xyz")
        self.popup_text("Check invoice totals", b"\x15fix/refunds")
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "renamed")
        self.assertEqual((self.home / "pins").read_text(), f"{self.repo}\n{self.home}/missing\n")

    def test_dashboard_resume_without_workspace(self):
        self.server()
        self.attach()
        projects = self.home / ".claude/projects/-api"
        projects.mkdir(parents=True)
        source = projects / "saved.jsonl"
        record = {"type": "user", "message": {"content": "Investigate rounding"},
                  "sessionId": "saved", "cwd": str(self.repo)}
        source.write_text(json.dumps(record) + "\n")
        self.popup_text("No tracked agents", b"jmux dashboard\r")
        self.popup_text("Investigate rounding", b"3")
        moved = self.home / "moved"
        self.repo.rename(moved)
        self.popup_text("original directory unavailable", b"\r")
        self.assertFalse((self.home / "args-claude").exists())
        moved.rename(self.repo)
        os.write(self.fd, b"\r")
        self.wait_ready_after_launch("api")
        self.assertEqual(json.loads((self.home / "args-claude").read_text()), ["--resume", "saved"])
        self.assertEqual(self.cmd("jmux", "transcript", "list", cwd=self.repo), "")

    def test_picker_follows_codex(self):
        self.server()
        pane = self.tmux("new-window", "-dP", "-F", "#{pane_id}", "-t", "desk:",
                         "-c", str(self.repo), "exec jmux run codex")
        self.wait_ready(pane)
        self.attach()
        self.popup("no hook yet")
        self.event(pane, "UserPromptSubmit", turn_id="first")
        self.assertIn("Codex working", self.cmd("jmux", "list"))
        self.popup_text("working")

    def test_modal_follows_codex(self):
        hooks = self.home / ".codex/hooks.json"
        hooks.write_text(hooks.read_text().replace("$JMUX_RUN", "$FLEET_RUN"))
        self.preview("modal")
        pane = self.tmux("new-window", "-dP", "-F", "#{pane_id}", "-c", str(self.repo),
                         str(self.home / "bin/modal/jmux"), "run", "codex")
        self.wait_ready(pane)
        self.popup_text("no hook yet", b"\x01f")
        self.event(pane, "UserPromptSubmit", turn_id="first")
        self.popup_text("working")

    def test_codex_hook_environment(self):
        hooks = self.home / ".codex/hooks.json"
        hooks.write_text(hooks.read_text().replace("$JMUX_RUN", "$FLEET_RUN"))
        self.preview("controller")
        pane = self.tmux("new-window", "-P", "-F", "#{pane_id}", "-c", str(self.repo),
                         str(self.home / "bin/controller/jmux"), "run", "codex")
        self.wait_ready(pane)
        db = sqlite3.connect(Path(self.socket).parent / "fleet.db")
        self.addCleanup(db.close)
        def state():
            return db.execute("SELECT state FROM runs WHERE pane=?", (pane,)).fetchone()[0]
        self.assertEqual(state(), "unconfirmed")
        self.event(pane, "SessionStart", source="startup", session_id="codex-1")
        self.assertEqual(state(), "idle")
        self.event(pane, "UserPromptSubmit", session_id="codex-1", turn_id="first")
        self.assertEqual(state(), "working")
        self.event(pane, "Stop", session_id="codex-1", turn_id="first")
        self.assertIn(state(), ("reply", "idle"))

    def test_controller_classic(self):
        self.cmd("git", "-C", str(self.repo), "remote", "add", "origin", str(self.repo))
        editor = self.home / "bin/nvim"
        editor.write_text("#!/bin/sh\nexec /bin/bash --norc\n")
        editor.chmod(0o755)
        self.preview("controller")
        self.popup_text("Pinned repositories", b"\x01n")
        self.popup_text("Codex first", b"\r\r")
        self.popup_text("Claude first", b"a")
        self.popup_text("New branch", b"\r")
        self.popup_text("2:Agents", b"feat/classic\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api/feat-classic")
        self.assertEqual(self.tmux("list-windows", "-F", "#{window_index} #{window_name} #{window_panes}"),
                         "1 Editor 1\n2 Agents 2\n3 Shell 1")
        for name in ("Agents", "Shell", "Editor", "Agents"):
            os.write(self.fd, b"\x01\t")
            self.wait(lambda name=name: self.tmux("list-clients", "-F", "#{window_name}") == name)
        panes = self.tmux("list-panes", "-F", "#{pane_id} #{pane_top} #{pane_width}").splitlines()
        for row in panes:
            pane, top, width = row.split()
            self.assertEqual(top, "0")
            self.assertIn(width, ("71", "72"))
            self.wait_ready(pane)
        os.write(self.fd, b"\x01linput right\r")
        self.wait(lambda: (self.home / "input-claude").exists())
        os.write(self.fd, b"\x01h")
        os.write(self.fd, b"input classic\r")
        self.wait(lambda: (self.home / "input-codex").exists())

    def test_modal_navigation(self):
        self.preview("modal")
        target = self.tmux("new-session", "-dP", "-F", "#{pane_id}", "-s", "billing", "-c", str(self.home))
        before = self.tmux("list-panes", "-a", "-F", "#{pane_id} #{window_layout}")
        self.popup_text("q Hide", b"\x01f")
        self.popup_text("Navigate", b"?")
        self.popup_text("q Hide", b"\x1b")
        self.popup_text("Pinned repositories", b"n")
        self.popup_text("q Hide", b"\x1b")
        self.assertEqual(before, self.tmux("list-panes", "-a", "-F", "#{pane_id} #{window_layout}"))
        os.write(self.fd, b"/billing\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == target)
        self.popup_text("echo switched", b"echo switched > switched\r")
        self.wait(lambda: (self.home / "switched").exists())
        self.popup_text("q Hide", b"\x01f")
        self.popup_text("echo switched", b"\x1b")
        os.write(self.fd, b"touch cancelled\r")
        self.wait(lambda: (self.home / "cancelled").exists())
        self.assertEqual(self.tmux("list-panes", "-a", "-F", "#{@jmux_sidebar}"), "")

    def test_modal_unpinned(self):
        other = self.home / "other repo"
        self.cmd("git", "clone", "-q", str(self.repo), str(other))
        (other / "sub").mkdir()
        (self.home / "pins").unlink()
        self.preview("modal")
        self.popup_text("Open path", b"\x01n")
        self.popup_text("Repository path", b"o")
        self.popup_text("Enter a Git worktree", b"~/missing\r")
        self.popup_text("Classic", b"\x15~/other repo/sub\r")
        os.write(self.fd, b"j\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "other repo")
        self.assertEqual(self.tmux("list-clients", "-F", "#{pane_current_path}"), str(other))
        self.popup_text("q Hide", b"\x01f")
        self.popup_text("Repository path", b"o")
        os.write(self.fd, b"../api\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "home")
        self.assertEqual(len(self.tmux("list-sessions").splitlines()), 2)
        self.assertFalse((self.home / "pins").exists())

    def test_controller_workspace(self):
        self.cmd("git", "-C", str(self.repo), "remote", "add", "origin", str(self.repo))
        manager = self.home / "bin/aerospace"
        manager.write_text('#!/bin/sh\necho "$@" >> "$HOME/focus"\n')
        manager.chmod(0o755)
        editor = self.home / "bin/nvim"
        editor.write_text("#!/bin/sh\nexec /bin/bash --norc\n")
        editor.chmod(0o755)
        self.preview("controller")
        client = self.tmux("list-clients", "-F", "#{client_pid}")
        command = str(self.home / "integrations/controller")
        child, fd = pty.fork()
        if not child:
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 38, 36, 0, 0))
            os.chdir(self.repo)
            os.execve(command, [command, "--sidebar", client, "101"], self.env)
        def reap_controller():
            try:
                os.waitpid(child, 0)
            except ChildProcessError:
                pass
        self.addCleanup(reap_controller)
        self.addCleanup(os.close, fd)

        def controller_text(needle):
            data = b""
            until = time.monotonic() + 5
            while needle not in data and time.monotonic() < until:
                if select.select([fd], [], [], 0.1)[0]:
                    data += os.read(fd, 65536)
            self.assertIn(needle, data, data[-700:])

        controller_text(b"home")
        self.assertEqual(self.tmux("list-panes", "-a", "-F", "#{pane_id}"), "%0")
        os.write(fd, b"\t")
        focus = self.home / "focus"
        self.wait(focus.exists)
        self.assertEqual(focus.read_text().strip(), "focus --window-id 101")
        os.write(fd, b"n")
        self.popup_text("Pinned repositories")
        self.popup_text("Studio", b"\r\r")
        self.popup_text("New branch", b"jjjjj\r")
        os.write(self.fd, b"feat/controller\r")
        session = "api/feat-controller"
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == session)
        self.assertEqual(self.tmux("list-windows", "-F", "#{window_index} #{window_name} #{window_panes}"),
                         "1 Editor 1\n2 Agents 3")
        controller_text(b"Claude")
        os.write(self.fd, b"\x012")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{window_name}") == "Agents")
        panes = self.tmux("list-panes", "-F", "#{pane_id} #{pane_left} #{pane_top} #{pane_width}").splitlines()
        first, second, shell = (line.split() for line in panes)
        self.assertEqual(first[1:3], ["0", "0"])
        self.assertGreater(int(second[1]), 0)
        self.assertEqual(second[2], "0")
        self.assertEqual(shell[1], "0")
        self.assertGreater(int(shell[2]), 0)
        self.assertEqual(shell[3], "144")
        def layout():
            return self.tmux("list-panes", "-s", "-F",
                             "#{window_id} #{pane_id} #{pane_width} #{pane_height} #{pane_left} #{pane_top}")
        before = layout()
        os.write(fd, b"/home\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "home")
        self.wait(lambda: len(focus.read_text().splitlines()) == 3)
        controller_text(b"home")
        os.write(fd, b"/claude\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == second[0])
        self.wait(lambda: len(focus.read_text().splitlines()) == 4)
        controller_text(b"Claude")
        os.write(fd, b"\x01f")
        controller_text(b"\x1b[?1049l")
        def exited():
            if select.select([fd], [], [], 0.05)[0]:
                os.read(fd, 65536)
            return os.waitpid(child, os.WNOHANG)[0] == child
        self.wait(exited)
        self.assertEqual(layout(), before)
        self.popup_text("Pinned repositories", b"\x01n")
        os.write(self.fd, b"\x1b")
        self.assertEqual(self.tmux("list-clients", "-F", "#{client_pid}"), client)

    def sidebar(self):
        self.cmd("git", "-C", str(self.repo), "remote", "add", "origin", str(self.repo))
        self.preview("sidebar")
        self.wait(lambda: self.tmux("list-panes", "-F", "#{@jmux_sidebar}") == "1")
        pane = self.tmux("list-clients", "-F", "#{pane_id}")
        self.wait(lambda: "main" in self.tmux("capture-pane", "-pt", pane))
        return pane

    def popup_text(self, needle, keys=b""):
        if keys:
            self.read()
            os.write(self.fd, keys)
        data = ""
        until = time.monotonic() + 5
        while time.monotonic() < until and needle not in data:
            data += self.read()
        self.assertIn(needle, data, repr(data[-800:]))
        return data

    def test_sidebar_popup(self):
        pane = self.sidebar()
        os.write(self.fd, b"h")
        self.wait(lambda: "bash" not in self.tmux("capture-pane", "-pt", pane))
        before = self.tmux("capture-pane", "-pt", pane)
        self.popup_text("Pinned repositories", b"\x01n")
        self.assertEqual(self.tmux("capture-pane", "-pt", pane), before)
        options = self.popup_text("home", b"\r")
        self.assertIn("New worktree", options)
        self.assertNotIn("Bug fix", options)
        self.popup_text("Classic", b"\r")
        self.assertEqual(self.tmux("capture-pane", "-pt", pane), before)
        self.popup_text("Worktrees", b"\x1b")
        self.popup_text("Pinned repositories", b"\x1b")
        self.popup_text("q Hide", b"\x1b")
        self.assertEqual(self.tmux("capture-pane", "-pt", pane), before)
        os.write(self.fd, b"\t")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == "%0")
        self.popup_text("Pinned repositories", b"\x01n")
        self.popup_text("q Hide", b"\x1b")
        self.assertEqual(self.tmux("list-clients", "-F", "#{pane_id}"), "%0")
        self.assertEqual(self.tmux("capture-pane", "-pt", pane), before)

    def test_sidebar_navigation(self):
        pane = self.sidebar()
        def screen():
            return self.tmux("capture-pane", "-pt", pane)

        self.popup_text("Pinned repositories", b"n")
        os.write(self.fd, b"\r\rj\rfeat/rail\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api/feat-rail")
        self.assertEqual(self.tmux("display", "-pt", pane, "#{pane_left}"), "0")
        self.wait(lambda: "feat/rail" in screen())
        os.write(self.fd, b"echo native-input > native\r")
        tree = self.home / "dev/wt/api/feat-rail"
        self.wait(lambda: (tree / "native").exists())
        os.write(self.fd, b"\x01f")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pane)
        os.write(self.fd, b"/home\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "home")
        self.assertEqual(self.tmux("list-panes", "-a", "-F", "#{@jmux_sidebar}"), "1")

        os.write(self.fd, b"\x01f")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pane)
        self.wait(lambda: "feat/rail" in screen())
        self.popup_text("Remove tree", b"Gkd")
        self.popup_text("q Hide", b"y es\r")
        self.assertTrue(tree.exists())
        self.popup_text("Remove tree", b"d")
        self.popup_text("git:", b"yes\r")
        self.popup_text("q Hide", b"\x1b")
        self.assertTrue((tree / "native").exists())
        self.popup_text("Confirm close", b"x")
        os.write(self.fd, b"yes\r")
        self.wait(lambda: self.tmux("list-sessions", "-F", "#{session_name}") == "home")
        self.wait(lambda: "feat/rail" not in screen())
        self.assertNotIn("closed", screen())
        (tree / "native").unlink()
        self.popup_text("Pinned repositories", b"n")
        self.popup_text("feat/rail", b"\rjj")
        os.write(self.fd, b"dyes\r")
        self.wait(lambda: not tree.exists())

    def test_sidebar_launcher(self):
        other = self.home / "storefront"
        self.cmd("git", "clone", "-q", str(self.repo), str(other))
        self.cmd("git", "worktree", "add", "-q", "-b", "refunds",
                 str(self.home / "some tree"), cwd=other)
        (self.home / "pins").write_text(f"{other}\n{self.repo}\n")
        editor = self.home / "bin/nvim"
        editor.write_text("#!/bin/sh\nexec /bin/bash --norc\n")
        editor.chmod(0o755)
        pane = self.sidebar()

        def screen():
            return self.tmux("capture-pane", "-pt", pane)

        self.assertNotIn("storefront", screen())
        os.write(self.fd, b"q")
        self.wait(lambda: self.tmux("list-panes", "-F", "#{pane_id}") == "%0")
        os.write(self.fd, b"\x01n")
        self.wait(lambda: self.tmux("list-panes", "-F", "#{@jmux_sidebar}") == "1")
        pane = self.tmux("list-clients", "-F", "#{pane_id}")
        pins = self.popup_text("storefront")
        self.assertLess(pins.index("storefront"), pins.rindex("api"))
        self.assertNotIn("storefront", screen())
        trees = self.popup_text("refunds", b"\r")
        self.assertNotIn("home · main", trees)
        self.popup_text("Classic", b"jj\r")
        os.write(self.fd, b"\r")
        target = "storefront/some tree"
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == target)
        self.assertEqual(self.tmux("list-windows", "-t", target, "-F", "#{window_name}").splitlines(),
                         ["Editor", "Agents", "Shell"])
        self.wait_ready(target + ":Agents")
        self.assertEqual(self.tmux("list-windows", "-t", target, "-F", "#{window_panes}"), "2\n2\n1")
        self.wait(lambda: "refunds" in screen())
        self.popup_text("Pinned repositories", b"\x01n")
        os.write(self.fd, b"j\rj\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "home")
        self.assertEqual(len(self.tmux("list-sessions").splitlines()), 2)

    def test_sidebar_task_branch(self):
        pane = self.sidebar()
        self.popup_text("Task branch", b"t")
        self.popup_text("enter a branch name", b"\r")
        self.popup_text("valid branch name", b"bad name\r")
        self.popup_text("already exists", b"\x15main\r")
        self.popup_text("Ctrl+J", b"\x15feat/totals\r")
        extra = "Check partial refunds on invoices with multiple items and different currencies."
        self.popup_text("currencies.", b"Update totals\n" + extra.encode())
        preview = self.popup_text("Send to Claude?", b"\r")
        self.assertIn("feat/totals", preview)
        self.assertFalse((self.home / "dev/wt/api/feat-totals").exists())
        os.write(self.fd, b"y")
        self.wait_ready_after_launch("api/feat-totals")
        prompt, = json.loads((self.home / "args-claude").read_text())
        for phrase in ("Update totals\n" + extra, "jmux check", "jmux task handoff", "Draft a PR", "Stop before committing"):
            self.assertIn(phrase, prompt)
        self.assertNotIn("--review", prompt)
        self.assertNotIn("JMUX_ASSIGNMENT=", self.tmux("show-environment", "-t", "api/feat-totals"))
        self.assertEqual(self.tmux("list-clients", "-F", "#{pane_id}"), pane)
        tree = self.home / "dev/wt/api/feat-totals"
        self.assertEqual(self.cmd("git", "branch", "--show-current", cwd=tree), "feat/totals")

    def task_command(self, worker, *args, expected=0):
        def output():
            return self.tmux("capture-pane", "-p", "-S", "-", "-t", worker)
        before = output().count("task exit")
        self.tmux("send-keys", "-t", worker, "-l", "task-command " + json.dumps(args))
        self.tmux("send-keys", "-t", worker, "Enter")
        self.wait(lambda: output().count("task exit") > before)
        self.assertIn(f"task exit {expected}", output().splitlines()[-1], output())

    def test_sidebar_review_retry(self):
        self.server()
        subprocess.run(["jmux", "task", "new", "fix", "--stdin"], input="Refunds",
                       text=True, env=self.env, cwd=self.repo, check=True, capture_output=True)
        shim = self.home / "shim"
        shim.mkdir()
        wrapper = shim / "tmux"
        wrapper.write_text('#!/bin/sh\nif [ "$1" = new-window ] && [ -f "$HOME/fail-window" ]; then exit 1; fi\n'
                           'PATH="${PATH#*:}" exec tmux "$@"\n')
        wrapper.chmod(0o755)
        worker = self.tmux("new-window", "-dP", "-F", "#{pane_id}", "-c", str(self.repo),
                           "env", f"PATH={shim}:{self.env['PATH']}", "jmux", "run", "--assignment", "auto:fix", "claude")
        self.wait_ready(worker)
        (self.repo / "fixed").write_text("fix")
        self.task_command(worker, "check", "--", "test", "-s", "fixed")
        handoff = ("task", "handoff", "fix", "--stdin", "--review")
        (self.home / "fail-window").touch()
        self.task_command(worker, *handoff, expected=1)
        (self.home / "fail-window").unlink()
        db = sqlite3.connect(self.home / ".local/state/jmux/fleet.db")
        self.addCleanup(db.close)
        db.execute("""CREATE TRIGGER reject_review BEFORE UPDATE OF reviewer ON delegations
                      WHEN NEW.reviewer <> '' BEGIN SELECT RAISE(ABORT, 'test'); END""")
        self.task_command(worker, *handoff, expected=1)
        db.execute("DROP TRIGGER reject_review")
        codex = self.home / "bin/codex"
        original = codex.read_text()
        codex.write_text("#!/missing-test-interpreter\n")
        self.task_command(worker, *handoff, expected=1)
        codex.write_text(original)
        self.task_command(worker, *handoff)
        self.wait(lambda: (self.home / "args-codex").exists())
        self.task_command(worker, *handoff, expected=1)

    def test_sidebar_task_evidence(self):
        hooks = self.home / ".codex/hooks.json"
        hooks.write_text(hooks.read_text().replace("$JMUX_RUN", "$FLEET_RUN"))
        pane = self.sidebar()

        def screen():
            return self.tmux("capture-pane", "-pt", pane)

        self.popup_text("Task branch", b"t")
        self.popup_text("Send to Claude?", b"feat/totals\rUpdate totals\r")
        self.popup_text("Auto review with Codex", b"r")
        os.write(self.fd, b"y")
        self.wait(lambda: (self.home / "args-claude").exists())
        prompt, = json.loads((self.home / "args-claude").read_text())
        task = prompt.split()[1].rstrip(".")
        self.assertIn("--review", prompt)
        self.assertNotIn("regression test", prompt)
        session = "api/feat-totals"
        worker = self.tmux("display", "-pt", session + ":", "#{pane_id}")
        tree = Path(self.tmux("display", "-pt", worker, "#{session_path}"))

        def run(*args, expected=0):
            self.task_command(worker, *args, expected=expected)

        self.wait(lambda: "Update totals" in screen())
        self.popup_text("No recorded checks", b"G\r")
        self.event(worker, "UserPromptSubmit")
        self.event(worker, "Stop", last_assistant_message="All tests passed")
        handoff = ("task", "handoff", task, "--stdin", "--review")
        run(*handoff, expected=1)
        update = self.popup_text("Saved the fix")
        self.assertIn("missing checks", update)
        run("check", "--", "true")
        run(*handoff, expected=1)
        self.popup_text("no local changes")
        self.event(worker, "UserPromptSubmit")
        run("check", "--", "test", "-f", "fixed", expected=1)
        run("check", "--", "true")
        run(*handoff, expected=1)
        self.popup_text("failed")
        self.wait(lambda: "Check failed" in " ".join(screen().split()))
        sidebar = screen().expandtabs()
        for label in ("feat/totals", "Claude", "Update totals"):
            self.assertRegex(sidebar, label + r" +working")
        self.assertEqual(sidebar.count("failed"), 1)
        self.assertIn("1 check alert", sidebar)
        self.event(worker, "Stop")
        self.wait(lambda: "Update totals blocked" in " ".join(screen().split()))
        self.assertIn("1 needs me", screen())
        self.event(worker, "UserPromptSubmit")
        (tree / "fixed").write_text("fix")
        run(*handoff, expected=1)
        self.popup_text("stale checks")
        self.assertFalse((self.home / "args-codex").exists())
        run("check", "--", "test", "-s", "fixed")
        run(*handoff)
        self.wait(lambda: "Check" not in screen())
        self.wait(lambda: (self.home / "args-codex").exists())
        run(*handoff, expected=1)
        review, = json.loads((self.home / "args-codex").read_text())
        self.assertIn("Do not modify", review)
        panes = self.tmux("list-panes", "-st", session, "-F", "#{pane_id}").splitlines()
        self.assertEqual(len(panes), 2)
        panes.remove(worker)
        reviewer, = panes
        self.event(reviewer, "UserPromptSubmit")
        self.wait(lambda: "Codex working" in " ".join(screen().split()))
        self.event(reviewer, "Stop", last_assistant_message="Approved")
        self.assertNotIn("Approved", self.popup_text("replied · inspect feedback"))
        self.event(reviewer, "SessionEnd")
        self.popup_text("q Hide", b"q")
        self.wait(lambda: "feedback" in screen())
        self.assertIn("Codex replied", self.popup_text("offline", b"\r"))
        self.assertEqual(self.tmux("list-clients", "-F", "#{pane_id}"), pane)

    def test_sidebar_setups(self):
        pane = self.sidebar()
        self.popup_text("Edit setup", b"pe")
        os.write(self.fd, b"34\t\rWorkbench\r")
        self.wait(lambda: "Workbench" in self.tmux("capture-pane", "-pt", pane))
        os.write(self.fd, b"q")
        self.wait(lambda: self.tmux("list-panes", "-F", "#{pane_id}") == "%0")
        os.write(self.fd, b"\x01f")
        self.wait(lambda: self.tmux("list-panes", "-F", "#{@jmux_sidebar}") == "1")
        pane = self.tmux("list-clients", "-F", "#{pane_id}")
        self.wait(lambda: "main" in self.tmux("capture-pane", "-pt", pane))
        os.write(self.fd, b"ppppppw")
        self.wait(lambda: len(self.tmux("list-panes", "-F", "#{pane_id}").splitlines()) == 4)
        self.wait(lambda: "Codex" in self.tmux("capture-pane", "-pt", pane))
        self.assertIn("Claude", self.tmux("capture-pane", "-pt", pane))
        os.write(self.fd, b"\x01f")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pane)
        os.write(self.fd, b"/codex\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") != pane)
        os.write(self.fd, b"input direct\r")
        self.wait(lambda: (self.home / "input-codex").exists())

    def test_sidebar_task(self):
        pane = self.sidebar()
        self.popup_text("Task branch", b"t")
        self.popup_text("Task for Claude", b"quick\r")
        self.popup_text("Keep the tests", b"\x1b[200~Fix $(touch bad)\r\n\r\nKeep the tests\x1b[201~")
        self.popup_text("Send to Claude?", b"\r")
        tree = self.home / "dev/wt/api/quick"
        self.assertFalse(tree.exists())
        os.write(self.fd, b"y")
        self.wait_ready_after_launch("api/quick")
        prompt, = json.loads((self.home / "args-claude").read_text())
        self.assertIn("Fix $(touch bad)\n\nKeep the tests", prompt)
        self.assertIn("Draft a PR", prompt)
        self.assertFalse((tree / "bad").exists())
        self.assertEqual(self.tmux("list-clients", "-F", "#{pane_id}"), pane)
        self.wait(lambda: "Fix $(touch bad)" in self.tmux("capture-pane", "-pt", pane))
        self.assertIn("task-", self.popup_text("Latest handoff", b"G\r"))
        self.popup_text("q Hide", b"q")
        self.popup_text("Ask Codex", b"ar")
        os.write(self.fd, b"y")
        self.wait(lambda: (self.home / "args-codex").exists())
        review, = json.loads((self.home / "args-codex").read_text())
        self.assertIn("Do not modify", review)
        self.assertEqual(len(self.tmux("list-panes", "-st", "api/quick").splitlines()), 2)

    def wait_ready_after_launch(self, name):
        self.wait(lambda: name in self.tmux("list-sessions", "-F", "#{session_name}"))
        self.wait_ready(name + ":")

    def test_preview_pins_and_changes(self):
        self.cmd("git", "worktree", "add", "-q", "-b", "second", str(self.home / "second"), cwd=self.repo)
        for name in ("a.txt", "b.txt"):
            (self.repo / name).write_text(name)
        self.preview()
        self.wait(lambda: "a.txt" in self.read())
        os.write(self.fd, b"\x1b[C")
        self.wait(lambda: "sidebar" in self.read())
        os.write(self.fd, b"\x1b[B")
        self.wait(lambda: "b.txt" in self.read())
        os.write(self.fd, b"\x1b[D")
        self.wait(lambda: "select" in self.read())
        os.write(self.fd, b"/second\r")
        self.wait(lambda: "Working tree clean" in self.read())
        os.write(self.fd, b"\x02")
        self.wait(lambda: "Pins" in self.read())
        os.write(self.fd, b"\x1b")
        self.wait(lambda: "second" in self.read())
        os.write(self.fd, b"\x02")
        self.wait(lambda: "Pins" in self.read())
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_path}") == str(self.repo))

    def test_preview_vim_keys(self):
        (self.repo / "a.txt").write_text("first block\n" * 28 + "second block\n" * 72)
        self.cmd("git", "add", "a.txt", cwd=self.repo)
        (self.repo / "b.txt").write_text("untracked")
        self.preview()
        self.wait(lambda: "first block" in self.read())
        for key, expected in (
            (b"l", "sidebar"),
            (b"j", "Untracked"),
            (b"k", "first block"),
            (b"h", "select"),
            (b"\x0c", "sidebar"),
            (b"\x04", "second block"),
            (b"\x15", "@@"),
            (b"\x0a", "Untracked"),
            (b"\x0b", "first block"),
            (b"\x08", "select"),
            (b"/mainx", "No matches"),
            (b"\x7f", "first block"),
            (b"\r", "Filter"),
            (b"\x17", "Launcher"),
        ):
            with self.subTest(key=key):
                os.write(self.fd, key)
                self.wait(lambda expected=expected: expected in self.read())

    def test_preview_pull_request(self):
        self.cmd("git", "remote", "add", "origin", str(self.repo), cwd=self.repo)
        head = self.cmd("git", "rev-parse", "HEAD", cwd=self.repo)
        self.cmd("git", "update-ref", "refs/pull/42/head", head, cwd=self.repo)
        request = {"number": 42, "title": "Fix backoff", "headRefOid": head,
                   "headRefName": "feature", "baseRefName": "main", "author": {"login": "test"}}
        (self.home / "requests").write_text(json.dumps([request]))
        gh = self.home / "bin/gh"
        gh.write_text("""#!/bin/sh
set -eu
test "$PWD" = "$HOME/api"
case "$1 $2" in
    'pr list') cat "$HOME/requests";;
    'pr create') touch "$HOME/created";;
    *) exit 1;;
esac
""")
        gh.chmod(0o755)
        editor = self.home / "bin/nvim"
        editor.write_text('#!/bin/sh\nprintf "%s" "$*" > "$HOME/reviewed"\n')
        editor.chmod(0o755)
        self.preview()
        os.write(self.fd, b"\x0f")
        self.wait(lambda: "Fix backoff" in self.read())
        os.write(self.fd, b"q")
        self.wait(lambda: "workspace" in self.read())
        os.write(self.fd, b"\x0f")
        self.wait(lambda: "Fix backoff" in self.read())
        os.write(self.fd, b"\r")
        self.wait(lambda: (self.home / "reviewed").exists())
        self.assertEqual((self.home / "reviewed").read_text(), "-c CodeDiff pr 42")
        self.wait(lambda: "Fix backoff" in self.read())
        os.write(self.fd, b"\x0e")
        self.wait(lambda: (self.home / "created").exists())
        self.wait(lambda: "Fix backoff" in self.read())
        os.write(self.fd, b"\x17")
        self.wait(lambda: "Detached checkout ready" in self.read())
        tree = self.home / "dev/wt/api/pr-42"
        self.assertEqual(self.cmd("git", "rev-parse", "HEAD", cwd=tree), head)
        self.assertEqual(self.cmd("git", "branch", "--show-current", cwd=tree), "")
        self.assertEqual(self.cmd("git", "branch", "--show-current", cwd=self.repo), "main")
        self.assertEqual(self.tmux("list-sessions", "-F", "#{session_name}"), "home")

    def test_preview_draft(self):
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        pane = self.tmux("display", "-p", "-t", "api:Agents", "#{pane_id}")
        self.wait_ready(pane)
        self.tmux("set-buffer", "failure\n\x1b[31mretry\x1b[0m\r")
        self.read()
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "workspace" in self.read())
        os.write(self.fd, b"\x19")
        self.wait(lambda: "Draft for Claude" in self.read())
        self.assertNotIn("failure", self.tmux("capture-pane", "-p", "-t", pane))
        os.write(self.fd, b"\r")
        self.wait(lambda: "Terminal output: failure  /  retry" in self.tmux("capture-pane", "-p", "-t", pane))
        self.assertIn("ready", self.tmux("capture-pane", "-p", "-t", pane))

    def preview_panes(self):
        return dict(line.split(" ", 1) for line in self.tmux(
            "list-panes", "-t", "api:Agents", "-F", "#{@jmux_role} #{pane_id}").splitlines())

    def test_preview_handoff(self):
        received = self.home / "received"
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        os.write(self.fd, b"\x01r")
        self.wait(lambda: "review-shell" in self.preview_panes())
        panes = self.preview_panes()
        main, reviewer = panes["implement"], panes["reviewer"]
        for pane in (main, reviewer):
            self.wait_ready(pane)
            self.event(pane, "SessionStart")
        self.event(reviewer, "UserPromptSubmit", turn_id="r1")
        self.event(reviewer, "Stop", turn_id="r1", last_assistant_message="Fix retry delay.\nAdd a test.")
        self.assertTrue(self.tmux("show-options", "-pqv", "-t", reviewer, "@jmux_findings"))
        self.read()
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "Preview feedback" in self.read())

        def preview():
            os.write(self.fd, b"H")
            self.wait(lambda: "Fix retry delay" in self.read())

        preview()
        os.write(self.fd, b"q")
        self.wait(lambda: "workspace" in self.read())
        preview()
        self.event(main, "UserPromptSubmit", turn_id="m1")
        os.write(self.fd, b"y")
        self.wait(lambda: "workspace" in self.read())
        self.assertFalse(received.exists())
        self.event(main, "Stop", turn_id="m1")
        preview()
        os.write(self.fd, b"yy")
        self.wait(received.exists)
        os.write(self.fd, b"H")
        self.wait(lambda: "no pending review" in self.read())
        lines = received.read_text().splitlines()
        self.assertEqual(len(lines), 1)
        self.assertTrue(lines[0].endswith("Fix retry delay. Add a test."))
        log = (Path(self.socket).parent / "events.jsonl").read_text()
        self.assertNotIn("Fix retry delay", log)
        self.assertIn("handoff.send", log)

    def test_concurrent_reviewer_views_use_default_state(self):
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        client = self.tmux("list-clients", "-F", "#{client_name}")
        state = self.home / "state"
        self.env.update(TMUX=f"{self.socket},{self.tmux('display', '-p', '#{pid}')},0",
                        XDG_STATE_HOME=str(state))
        with ThreadPoolExecutor(max_workers=2) as pool:
            switches = [pool.submit(self.cmd, "jmux", "view", "reviewer", client) for _ in range(2)]
            for switch in switches:
                switch.result()
        roles = self.tmux("list-panes", "-s", "-t", "api:", "-F", "#{@jmux_role}").splitlines()
        self.assertEqual(roles.count("reviewer"), 1)
        self.assertTrue((state / "jmux/views.lock").is_file())

    def test_preview_view_reuse(self):
        git = self.home / "bin/lazygit"
        git.write_text("#!/bin/sh\necho git-ready\nexec sleep 120\n")
        git.chmod(0o755)
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        client = self.tmux("list-clients", "-F", "#{client_name}")
        self.env.update(TMUX=f"{self.socket},{self.tmux('display', '-p', '#{pid}')},0",
                        JMUX_STATE_DIR=str(Path(self.socket).parent),
                        JMUX_PREVIEW_BIN=str(self.home / "bin/jmux-preview"))

        def open_git(_):
            self.cmd("jmux", "view", "lazygit", client)

        def git_panes():
            return [line for line in self.tmux("list-panes", "-s", "-t", "api:",
                    "-F", "#{@jmux_role} #{pane_id} #{pane_pid}").splitlines() if line.startswith("lazygit ")]

        with ThreadPoolExecutor(max_workers=6) as pool:
            list(pool.map(open_git, range(6)))
        first = git_panes()
        self.assertEqual(len(first), 1)
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "workspace" in self.read())
        os.write(self.fd, b"\r")
        self.wait(lambda: "git-ready" in self.read())
        open_git(0)
        self.assertEqual(git_panes(), first)
        git_pid = first[0].split()[-1]
        self.read()
        os.write(self.fd, b"\x01p")
        self.wait(lambda: f"PID {git_pid}" in self.read())
        os.write(self.fd, b"x")
        self.wait(lambda: "Stop PID" in self.read())
        os.write(self.fd, b"n")
        self.wait(lambda: "refresh" in self.read())
        self.assertEqual(git_panes(), first)
        os.write(self.fd, b"x")
        self.wait(lambda: f"Stop PID {git_pid}" in self.read())
        os.write(self.fd, b"y")
        self.wait(lambda: not git_panes())
        os.write(self.fd, b"q")
        self.wait(lambda: "Tests" in self.read())
        self.assertEqual(set(self.preview_panes()), {"implement", "shell"})
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "workspace" in self.read())
        os.write(self.fd, b"P")
        self.wait(lambda: "Processes" in self.read())
        os.write(self.fd, b"q")
        self.wait(lambda: "workspace" in self.read())

    def test_preview_quick_review(self):
        self.cmd("git", "switch", "-c", "feature", cwd=self.repo)
        change = self.repo / "client.go"
        change.write_text("committed cap\n")
        self.cmd("git", "add", ".", cwd=self.repo)
        self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "commit", "-qm", "retry", cwd=self.repo)
        change.write_text("local retry\n")
        gh = self.home / "bin/gh"
        gh.write_text('#!/bin/sh\nset -eu\ntest "$PWD" = "$HOME/api"\ntest "$*" = "pr create"\ntouch "$HOME/pr-wizard"\n')
        gh.chmod(0o755)
        self.preview()
        self.wait(lambda: "local retry" in self.read())
        os.write(self.fd, b"b")
        self.wait(lambda: "Branch · main" in self.read())
        os.write(self.fd, b"l")
        self.wait(lambda: "sidebar" in self.read())
        os.write(self.fd, b"b")
        self.wait(lambda: "local retry" in self.read())
        os.write(self.fd, b"c")
        self.wait(lambda: (self.home / "pr-wizard").exists())
        self.wait(lambda: "GitHub CLI finished" in self.read())
        self.assertEqual(self.tmux("list-sessions", "-F", "#{session_name}"), "home")
        self.assertEqual(change.read_text(), "local retry\n")

    def test_preview_agent_navigation(self):
        (self.repo / "file.txt").write_text("changed")
        fake = self.home / "bin/claude"
        fake.write_text(fake.read_text().replace(
            'print("ready", flush=True)', 'for n in range(80): print(f"output {n}", flush=True)'))
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        main = self.preview_panes()["implement"]
        self.wait(lambda: "output 79" in self.tmux("capture-pane", "-p", "-t", main))
        self.read()
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "output 79" in self.read())
        for key, expected in (
            (b"l", "scroll"),
            (b"k", "lines up"),
            (b"j", "output 79"),
            (b"l", "hunk"),
            (b"h", "output 79"),
            (b"h", "select"),
            (b"l", "scroll"),
            (b"\r", "INPUT"),
        ):
            with self.subTest(key=key, expected=expected):
                os.write(self.fd, key)
                self.wait(lambda expected=expected: expected in self.read())
        os.write(self.fd, b"input only this\r")
        received = self.home / "input-claude"
        self.wait(received.exists)
        self.assertEqual(received.read_text(), "input only this\n")

    def test_preview_agent_paste(self):
        fake = self.home / "bin/claude"
        fake.write_text(r'''#!/usr/bin/env python3
import os, pathlib, tty
tty.setraw(0)
os.write(1, b"\x1b[?2004hready")
with (pathlib.Path.home() / "paste").open("wb", buffering=0) as output:
    while data := os.read(0, 4096):
        output.write(data)
''')
        self.preview()
        os.write(self.fd, b"i")
        self.wait(lambda: "INPUT" in self.read())
        main = self.preview_panes()["implement"]
        self.wait_ready(main)
        self.assertEqual(self.tmux("display", "-p", "-t", main, "#{bracket_paste_flag}"), "1")
        start, end = b"\x1b[200~", b"\x1b[201~"
        code = "if ready:\n\tprint('café')\n\n".encode()
        os.write(self.fd, start + code + b"\x03\x07\x1b\x7f" + end)
        received = self.home / "paste"
        self.wait(lambda: received.exists() and received.read_bytes().endswith(end))
        self.assertEqual(received.read_bytes(), start + code + end)
        self.assertNotIn("café", (Path(self.socket).parent / "events.jsonl").read_text())

    def test_preview_unbracketed_multiline_paste(self):
        self.preview()
        os.write(self.fd, b"i")
        self.wait(lambda: "INPUT" in self.read())
        main = self.preview_panes()["implement"]
        self.wait_ready(main)
        os.write(self.fd, b"\x1b[200~input first\ninput second\x1b[201~")
        self.wait(lambda: "bracketed paste" in self.read())
        self.assertNotIn("input first", self.tmux("capture-pane", "-p", "-t", main))
        self.assertFalse((self.home / "input-claude").exists())
        self.assertEqual(self.tmux("list-buffers"), "")

    def test_preview_agent_input(self):
        (self.repo / "file.txt").write_text("one")
        self.preview()
        os.write(self.fd, b"i")
        self.wait(lambda: "INPUT" in self.read())
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_name}"), "home")
        main = self.preview_panes()["implement"]
        self.wait_ready(main)
        self.wait(lambda: "ready" in self.read())
        line = "input hjkl /? X q Café ;"
        os.write(self.fd, line.encode() + b"\x1b[200~ pasted\x1b[201~\r")
        first = self.home / "input-claude"
        self.wait(first.exists)
        self.assertEqual(first.read_text(), line + " pasted\n")
        os.write(self.fd, b"\x1b")
        self.wait(lambda: "select" in self.read())
        os.write(self.fd, b"r")
        self.wait(lambda: "INPUT" in self.read())
        self.wait(lambda: "ready" in self.read())
        os.write(self.fd, b"input review this\r")
        second = self.home / "input-codex"
        self.wait(second.exists)
        self.assertEqual(second.read_text(), "input review this\n")
        self.assertEqual(self.preview_panes()["implement"], main)
        reviewer = self.tmux("display", "-p", "-t", "api:Review", "#{pane_id}")
        self.tmux("set-option", "-w", "-t", reviewer, "synchronize-panes", "on")
        os.write(self.fd, b"input must not send\r")
        self.wait(lambda: "Input paused" in self.read())
        self.assertNotIn("must not send", self.tmux("capture-pane", "-p", "-t", reviewer))
        self.tmux("set-option", "-w", "-t", reviewer, "synchronize-panes", "off")
        os.write(self.fd, b"\x1b")
        self.wait(lambda: "select" in self.read())
        os.write(self.fd, b"\x12")
        self.wait(lambda: self.preview_panes().get("reviewer") == reviewer)
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == reviewer)
        os.write(self.fd, b"\x011")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == main)
        os.write(self.fd, b"input partial ")
        self.wait(lambda: "input partial" in self.tmux("capture-pane", "-p", "-t", main))
        self.read()
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "input partial" in self.read())
        os.write(self.fd, b"i")
        self.wait(lambda: "INPUT" in self.read())
        draft = "continued" * 10
        os.write(self.fd, draft.encode() + b"\x1b")
        self.wait(lambda: "select" in self.read())
        os.write(self.fd, b"q")
        self.wait(lambda: "continued" in self.read())
        self.assertEqual(self.preview_panes()["implement"], main)
        os.write(self.fd, b" done\r")
        self.wait(lambda: first.read_text().endswith(f"input partial {draft} done\n"))
        log = (Path(self.socket).parent / "events.jsonl").read_text()
        self.assertNotIn("continued", log)
        self.assertNotIn("review this", log)
        self.assertNotIn("Café", log)

    def test_preview_close(self):
        self.preview()
        self.assertIn("#1a1b26", self.tmux("show-options", "-gv", "popup-style"))
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        main = self.preview_panes()["implement"]
        self.wait_ready(main)
        os.write(self.fd, b"\x01l")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") != main)
        os.write(self.fd, b"\x01x")
        self.wait(lambda: "Close pane" in self.read())
        os.write(self.fd, b"y")
        self.wait(lambda: self.preview_panes() == {"implement": main})
        os.write(self.fd, b"\x01X")
        self.wait(lambda: "Close session" in self.read())
        os.write(self.fd, b"n")
        self.assertEqual(self.preview_panes()["implement"], main)
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "ready" in self.read())
        os.write(self.fd, b"X")
        self.wait(lambda: "Stop all panes" in self.read())
        os.write(self.fd, b"n")
        self.wait(lambda: "close session" in self.read())
        self.assertEqual(self.preview_panes()["implement"], main)
        os.write(self.fd, b"Xy")
        self.wait(lambda: self.tmux("list-sessions", "-F", "#{session_name}") == "home")
        self.assertTrue((self.repo / ".git").is_dir())

    def test_preview_slow_diff(self):
        init = self.home / ".config/nvim/init.lua"
        init.parent.mkdir(parents=True)
        init.write_text("""
vim.opt.shadafile = "NONE"
vim.api.nvim_create_user_command("CodeDiff", function()
    vim.uv.sleep(4400)
    vim.api.nvim_buf_set_lines(0, 0, -1, false, {"slow diff opened"})
end, {})
""")
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")
        self.read()
        os.write(self.fd, b"\x013")
        self.wait(lambda: "Neovim" in self.tmux("list-windows", "-t", "api"))
        self.wait(lambda: self.tmux("list-clients", "-F", "#{window_name}") == "Neovim")
        os.write(self.fd, b"\x011")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{window_name}") == "Agents")
        self.assertNotIn("slow diff opened", self.tmux("capture-pane", "-p", "-t", "api:Neovim"))
        self.wait(lambda: "slow diff opened" in self.tmux("capture-pane", "-p", "-t", "api:Neovim"))
        journal = Path(self.socket).parent / "events.jsonl"
        self.wait(lambda: self.tmux("show-options", "-wqv", "-t", "api:Neovim", "@jmux_view") == "diff")
        self.assertNotIn("deadline exceeded", self.read())
        self.assertEqual(self.tmux("list-clients", "-F", "#{window_name}"), "Agents")
        events = [json.loads(line) for line in journal.read_text().splitlines()]
        slow = next(e for e in events if e.get("operation") == "--remote-expr")
        self.assertGreater(slow["duration_ms"], 4000)
        self.assertEqual(slow["level"], "WARN")
        self.assertTrue(any(e["msg"] == "view.focus" and e["invocation"] == slow["invocation"] for e in events))
        self.assertNotIn("slow diff opened", journal.read_text())

    def test_preview_workspace(self):
        (self.repo / "one.txt").write_text("untracked")
        init = self.home / ".config/nvim/init.lua"
        init.parent.mkdir(parents=True)
        init.write_text("""
vim.opt.shadafile = "NONE"
local review
package.loaded["codediff.ui.lifecycle"] = {
    get_session = function(tab) if tab == review then return {} end end,
}
vim.api.nvim_create_user_command("CodeDiff", function()
    vim.cmd("tabnew")
    review = vim.api.nvim_get_current_tabpage()
    vim.api.nvim_buf_set_lines(0, 0, -1, false, {"review tab"})
end, {})
""")
        self.preview()
        os.write(self.fd, b"\x14")
        self.wait(lambda: "Task ID" in self.read())
        os.write(self.fd, b"API-42 Cap retry delays\r")
        self.wait(lambda: "Cap retry delays" in self.read())
        os.write(self.fd, b"\x10")
        self.wait(lambda: "Codex" in self.read())
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")

        pair = self.preview_panes()
        self.assertEqual(set(pair), {"shell", "implement"})
        self.wait_ready(pair["implement"])
        self.assertEqual(self.tmux("show", "-t", "api:", "-v", "@jmux_implementer"), "codex")
        self.assertIn("API-42", self.tmux("show", "-t", "api:", "-v", "@jmux_task"))
        self.assertFalse((self.home / ".local/state/jmux/fleet.db").exists())

        def layout():
            return self.tmux("display", "-p", "-t", pair["implement"], "#{window_layout}")

        self.tmux("resize-pane", "-t", pair["implement"], "-x", "81")
        solo = layout()
        os.write(self.fd, b"\x01r")
        self.wait(lambda: "review-shell" in self.preview_panes())
        review = self.preview_panes()
        self.wait_ready(review["reviewer"])
        self.assertEqual(set(review), {"implement", "reviewer", "shell", "review-shell"})
        self.assertIn("Claude", self.tmux("display", "-p", "-t", review["reviewer"], "#{@jmux_label}"))
        for role in ("implement", "reviewer", "shell", "review-shell"):
            width = self.tmux("display", "-p", "-t", review[role], "#{pane_width}")
            self.assertIn(int(width), (71, 72))
        self.tmux("send-keys", "-t", review["review-shell"], "echo kept-output", "Enter")
        self.wait(lambda: "kept-output" in self.tmux("capture-pane", "-p", "-t", review["review-shell"]))
        self.tmux("resize-pane", "-t", pair["shell"], "-y", "12")
        paired = layout()
        os.write(self.fd, b"\x01r")
        self.wait(lambda: self.preview_panes() == pair and layout() == solo)
        os.write(self.fd, b"\x01r")
        self.wait(lambda: self.preview_panes() == review and layout() == paired)
        self.assertIn("kept-output", self.tmux("capture-pane", "-p", "-t", review["review-shell"]))
        self.read()
        os.write(self.fd, b"\x012")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{window_name}") == "Neovim")
        editor = self.tmux("list-clients", "-F", "#{pane_id}")
        self.tmux("send-keys", "-t", editor, "ieditor draft", "Escape")
        self.wait(lambda: "editor draft" in self.tmux("capture-pane", "-p", "-t", editor))
        os.write(self.fd, b"\x013")
        self.wait(lambda: "review tab" in self.tmux("capture-pane", "-p", "-t", editor))
        self.wait(lambda: self.tmux("show-options", "-wqv", "-t", editor, "@jmux_view") == "diff")
        os.write(self.fd, b"\x012")
        self.wait(lambda: "editor draft" in self.tmux("capture-pane", "-p", "-t", editor))
        self.wait(lambda: self.tmux("show-options", "-wqv", "-t", editor, "@jmux_view") == "nvim")
        os.write(self.fd, b"\x011")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pair["implement"])
        self.assertEqual(layout(), solo)
        os.write(self.fd, b"\x01r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == review["reviewer"])
        self.assertEqual(self.preview_panes(), review)
        self.read()
        os.write(self.fd, b"\x01f")
        self.wait(lambda: "workspace" in self.read())
        os.write(self.fd, b"\x1b")
        self.wait(lambda: "Shell  /  Tests" in self.read())
        self.assertEqual(self.preview_panes(), review)

    def test_preview_existing_reviewer(self):
        self.preview()
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api")

        solo = self.preview_panes()
        main, shell = solo["implement"], solo["shell"]
        reviewer = self.tmux("split-window", "-d", "-h", "-t", main, "-P", "-F", "#{pane_id}")
        self.tmux("set-option", "-p", "-t", reviewer, "@jmux_role", "reviewer")
        self.tmux("move-pane", "-d", "-f", "-v", "-l", "26%", "-s", shell, "-t", main)
        os.write(self.fd, b"\x01r")
        self.wait(lambda: self.preview_panes() == solo and self.tmux("display", "-p", "-t", shell, "#{pane_left}") != "0")
        self.assertEqual(self.tmux("display", "-p", "-t", shell, "#{pane_width}"), "54")
        os.write(self.fd, b"\x01r")
        self.wait(lambda: "review-shell" in self.preview_panes())
        self.assertEqual(self.preview_panes()["reviewer"], reviewer)
        self.tmux("send-keys", "-t", reviewer, "exit", "Enter")
        self.wait(lambda: "reviewer" not in self.preview_panes())
        os.write(self.fd, b"\x011")
        self.wait(lambda: self.preview_panes() == solo)
        os.write(self.fd, b"\x01r")
        self.wait(lambda: len(self.preview_panes()) == 4)
        self.wait_ready(self.preview_panes()["reviewer"])

    def test_overview_branch(self):
        self.server()
        self.attach()
        self.cmd("git", "remote", "add", "origin", str(self.repo), cwd=self.repo)
        self.tmux("bind-key", "o", "run-shell", "-b", "jmux overview")
        os.write(self.fd, b"\x01o")
        self.wait(lambda: "workspace" in self.read())
        os.write(self.fd, b"/api\r")
        self.wait(lambda: "Working tree clean" in self.read())
        os.write(self.fd, b"\x0e")
        self.wait(lambda: "New branch" in self.read())
        os.write(self.fd, b"fix/retry\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api/fix-retry")
        self.wait_ready("api/fix-retry:Agents")
        self.assertEqual(self.tmux("list-panes", "-t", "desk:", "-F", "#{pane_id}"), "%0")
        self.assertEqual(self.tmux("show", "-A", "-t", "desk:", "-v", "status-position"), "bottom")
        self.assertIn("jmux picker", self.tmux("list-keys", "-T", "prefix", "f"))

    def test_actions(self):
        self.server()
        self.tmux("new-session", "-d", "-s", "work", "-c", str(self.repo), "exec jmux run claude")
        second = self.tmux("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", "work:",
                           "-c", str(self.repo), "exec jmux run codex")
        first = self.tmux("display", "-p", "-t", "work:", "#{pane_id}")
        self.attach()
        for pane in (first, second):
            self.wait_ready(pane)
            self.event(pane, "SessionStart")
            self.event(pane, "UserPromptSubmit", turn_id="new")
        self.event(second, "Stop", turn_id="old")
        self.event(first, "SubagentStop")
        self.event(first, "Stop", agent_id="child")
        self.assertEqual(self.cmd("jmux", "status"), "")
        self.event(first, "Stop")
        self.event(second, "PermissionRequest")
        time.sleep(1.1)
        self.assertEqual(self.cmd("jmux", "status"), "1 need me · 1 reply")
        preview = self.cmd("jmux", "preview", "s:work").splitlines()
        self.assertTrue(preview[0].startswith(f"{second}  Codex permission"))
        self.assertTrue(preview[1].startswith(f"{first}  Claude reply"))
        self.assertEqual(self.cmd("jmux", "preview", "s:desk"), "")
        self.popup("permission")
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == second)
        self.event(second, "PostToolUse")
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")
        os.write(self.fd, b"\x01a")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == first)
        self.event(first, "Stop")
        self.assertEqual(self.cmd("jmux", "status"), "")
        self.event(second, "Stop")
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")
        self.tmux("kill-pane", "-t", second)
        self.assertEqual(self.cmd("jmux", "status"), "")

    def test_check_jump(self):
        self.server()
        self.attach()
        pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                         "jmux check -- sh -c 'exit 31'; exec /bin/bash --norc")
        self.wait(lambda: self.cmd("jmux", "status") == "1 need me")
        self.wait(lambda: "need me" in self.read())
        os.write(self.fd, b"\x01a")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pane)
        os.write(self.fd, b"\x01A")
        self.wait(lambda: not self.cmd("jmux", "status"))
        self.assertIn("exit=31", self.cmd("jmux", "log"))

    def test_restart(self):
        self.server()
        pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                         "exec jmux run claude")
        self.wait_ready(pane)
        self.event(pane, "UserPromptSubmit")
        self.event(pane, "Stop")
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")
        self.tmux("kill-server")
        self.env.pop("TMUX")
        self.env.pop("TMUX_PANE")
        self.server()
        restored = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:")
        self.assertEqual(pane, restored)
        self.assertEqual(self.cmd("jmux", "status"), "")

    def test_retry(self):
        self.server()
        args = ("jmux", "check", "--", "test", "-f", "fixed")
        self.cmd(*args, expected=1)
        self.assertEqual(self.cmd("jmux", "status"), "1 need me")
        (self.home / "fixed").touch()
        self.cmd(*args)
        self.assertEqual(self.cmd("jmux", "status"), "")
        self.assertIn("exit=1", self.cmd("jmux", "log"))

    def test_new_branch_from_picker(self):
        self.server()
        nvim = self.home / "bin/nvim"
        nvim.write_text("#!/bin/sh\nexit 0\n")
        nvim.chmod(0o755)
        self.attach()
        self.cmd("git", "-C", str(self.repo), "remote", "add", "origin", str(self.repo))
        self.popup("api")
        os.write(self.fd, b"api")
        time.sleep(0.2)
        os.write(self.fd, b"\x0e")
        self.wait(lambda: "new branch in api" in self.read())
        os.write(self.fd, b"feat/example\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "api/feat-example")
        self.wait_ready("api/feat-example:claude")
        self.assertIn("Claude unconfirmed", self.cmd("jmux", "list"))
        self.cmd("jmux", "new", "feat-example", expected=1, cwd=self.repo)
        self.assertEqual(self.cmd("git", "branch", "--show-current", cwd=self.home / "dev/wt/api/feat-example"), "feat/example")

    def test_child_permission(self):
        self.server()
        pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                         "exec jmux run claude")
        self.wait_ready(pane)
        self.event(pane, "UserPromptSubmit")
        self.event(pane, "PermissionRequest", agent_id="child")
        self.event(pane, "PostToolUse", tool_use_id="parent")
        self.wait(lambda: self.cmd("jmux", "status") == "1 need me")
        self.event(pane, "SubagentStop", agent_id="child")
        self.assertEqual(self.cmd("jmux", "status"), "")

    def test_resume_and_failure(self):
        self.server()
        pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                         "exec jmux run claude")
        self.wait_ready(pane)
        self.event(pane, "SessionStart")
        self.event(pane, "SessionEnd", reason="resume")
        self.event(pane, "SessionStart", source="resume", session_id="second")
        self.event(pane, "UserPromptSubmit", session_id="second")
        self.event(pane, "StopFailure", session_id="second")
        self.assertEqual(self.cmd("jmux", "status"), "1 need me")
        self.cmd("jmux", "ack", pane)
        self.assertIn("Claude idle", self.cmd("jmux", "list"))
        self.event(pane, "SessionStart", source="resume", session_id="third")
        self.event(pane, "SessionEnd", reason="resume", session_id="second")
        self.event(pane, "UserPromptSubmit", session_id="third")
        self.event(pane, "Stop", session_id="third")
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")

    def test_interrupted_retry(self):
        self.server()
        args = ["jmux", "check", "--", "sh", "-c", "test -f retry || exit 19; touch ready; sleep 5"]
        self.cmd(*args, expected=19)
        (self.home / "retry").touch()
        with subprocess.Popen(args, cwd=self.home, env=self.env, stdout=subprocess.DEVNULL) as proc:
            self.wait((self.home / "ready").exists)
            proc.terminate()
            self.assertEqual(proc.wait(timeout=3), 130)
        self.assertEqual(self.cmd("jmux", "status"), "1 need me")

    def test_killed_runner(self):
        args = ["jmux", "check", "--", "sh", "-c", "trap '' TERM; touch ready; sleep 1; touch survived"]
        with subprocess.Popen(args, cwd=self.home, env=self.env, stdout=subprocess.DEVNULL) as proc:
            self.wait((self.home / "ready").exists)
            proc.kill()
            proc.wait(timeout=3)
        time.sleep(1.2)
        self.assertFalse((self.home / "survived").exists())
        self.assertIn("interrupted", self.cmd("jmux", "log"))

    def test_busy_database(self):
        database = self.home / ".local/state/jmux/fleet.db"
        for code in (17, 0):
            gate = self.home / f"finish-{code}"
            args = ["jmux", "check", "--", "sh", "-c",
                    f"touch ready-{code}; while ! test -f {gate.name}; do sleep 0.05; done; exit {code}"]
            with subprocess.Popen(args, cwd=self.home, env=self.env, stdout=subprocess.PIPE,
                                  stderr=subprocess.PIPE, text=True) as proc:
                self.wait((self.home / f"ready-{code}").exists)
                with sqlite3.connect(database) as db:
                    db.execute("BEGIN IMMEDIATE")
                    gate.touch()
                    out, err = proc.communicate(timeout=6)
                self.assertEqual(proc.returncode, code, (out, err))
                self.assertIn("locked", err)
            self.assertIn(f"exit={code}", self.cmd("jmux", "log").splitlines()[1])

    def test_slow_git(self):
        real_git = self.cmd("sh", "-c", "command -v git")
        shim = self.home / "bin/git"
        shim.write_text(f'#!/bin/sh\nif [ ! -e "$HOME/slow" ]; then touch "$HOME/slow"; sleep 4.2; fi\nexec "{real_git}" "$@"\n')
        shim.chmod(0o755)
        self.assertIn("inputs match", self.cmd("jmux", "check", "--", "true", cwd=self.repo))
        shim.write_text("#!/bin/sh\nexec sleep 2\n")
        self.env["JMUX_INPUT_TIMEOUT"] = "50ms"
        proc = subprocess.run(["jmux", "check", "--", "true"], cwd=self.repo, env=self.env,
                              capture_output=True, text=True, timeout=3, check=True)
        self.assertIn("inputs unknown", proc.stdout)
        self.assertIn("timed out", proc.stderr)

    def test_nested_inputs(self):
        nested = self.repo / "nested"
        self.cmd("git", "clone", "-q", str(self.repo), str(nested))
        for tracked in (False, True):
            if tracked:
                self.cmd("git", "add", "nested", cwd=self.repo)
                self.cmd("git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                         "commit", "-qm", "link", cwd=self.repo)
            (nested / "file").write_text("a")
            self.cmd("jmux", "check", "--", "true", cwd=self.repo)
            history = self.cmd("jmux", "log", cwd=self.repo)
            self.assertIn("inputs match", history.splitlines()[1])
            (nested / "file").write_text("b")
            self.assertIn("inputs changed", self.cmd("jmux", "log", history[:8], cwd=self.repo))

    def test_bare_and_colliding_sessions(self):
        self.server()
        self.attach()
        nvim = self.home / "bin/nvim"
        nvim.write_text("#!/bin/sh\nexit 0\n")
        nvim.chmod(0o755)
        bare = self.home / "api.git"
        self.cmd("git", "clone", "--bare", "-q", str(self.repo), str(bare))
        linked = self.home / "linked"
        self.cmd("git", "worktree", "add", "--detach", "-q", str(linked), cwd=bare)
        self.cmd("jmux", "new", "issue", cwd=linked)
        self.assertTrue((self.home / "dev/wt/api.git/issue/.git").exists())
        self.tmux("new-session", "-d", "-s", "api/issue", "-c", str(self.home))
        self.cmd("git", "remote", "add", "origin", str(self.repo), cwd=self.repo)
        self.cmd("jmux", "new", "issue", cwd=self.repo)
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_path}"), str(self.home / "dev/wt/api/issue"))
        self.assertEqual(self.tmux("display", "-p", "-t", "=api/issue:", "#{session_path}"), str(self.home))

        other = self.home / "other/api"
        self.cmd("git", "clone", "-q", str(self.repo), str(other))
        self.cmd("jmux", "new", "issue", cwd=other)
        second = self.tmux("list-clients", "-F", "#{session_path}")
        self.assertNotEqual(second, str(self.home / "dev/wt/api/issue"))
        self.assertEqual(self.cmd("git", "rev-parse", "--git-common-dir", cwd=second), str(other / ".git"))

    def test_picker_error_stays_visible(self):
        self.server()
        self.attach()
        self.popup("api")
        os.write(self.fd, b"api")
        time.sleep(0.2)
        os.write(self.fd, b"\x0e")
        self.wait(lambda: "new branch in api" in self.read())
        os.write(self.fd, b"bad..branch\r")
        self.wait(lambda: "jmux: git:" in self.read())
        time.sleep(0.3)
        os.write(self.fd, b"hidden")
        time.sleep(0.1)
        self.assertNotIn("hidden", self.tmux("capture-pane", "-p", "-t", "desk:"))
        os.write(self.fd, b"\x03")
        time.sleep(0.2)
        os.write(self.fd, b"visible")
        self.wait(lambda: "visible" in self.tmux("capture-pane", "-p", "-t", "desk:"))

    def test_agent_end(self):
        self.server()
        pane = self.tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "desk:",
                         "-c", str(self.repo), "exec jmux run codex")
        self.wait_ready(pane)
        source = self.home / ".codex/sessions/session.jsonl"
        source.parent.mkdir()
        source.write_text('{"prompt":"unarchived"}\n')
        self.event(pane, "UserPromptSubmit")
        self.event(pane, "Stop", transcript_path=str(source))
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")
        self.event(pane, "SessionEnd")
        self.assertEqual(self.cmd("jmux", "status"), "")
        self.assertEqual(self.cmd("jmux", "transcript", "list", cwd=self.repo), "")


if __name__ == "__main__":
    unittest.main(verbosity=2)
