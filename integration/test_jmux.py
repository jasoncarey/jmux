"""Run with python3 integration/test_jmux.py. No live tmux server, agents or network."""
import fcntl
import json
import os
import pty
import select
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
            data += os.read(self.fd, 65536)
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
            print("list", self.cmd("jmux", "list"))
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

    def test_worktree_notes(self):
        tree = self.home / "refund checkout"
        self.cmd("git", "worktree", "add", "-q", "--detach", str(tree), cwd=self.repo)
        sub = tree / "src"
        sub.mkdir()
        editor = self.home / "bin" / "edit"
        editor.write_text('#!/bin/sh\necho "Check totals" >> "$1"\n')
        editor.chmod(0o755)
        self.env.update(VISUAL=str(editor))
        self.cmd("jmux", "notes", cwd=sub)
        self.assertEqual(self.cmd("jmux", "notes", "show", cwd=tree), "Check totals")
        self.assertEqual(self.cmd("jmux", "notes", "show", cwd=self.repo), "")
        self.assertEqual(self.cmd("jmux", "task", "list", cwd=tree), "")
        self.assertEqual(self.cmd("git", "status", "--porcelain", cwd=tree), "")
        editor.write_text('#!/bin/sh\necho newer | jmux notes --stdin\necho unsaved > "$1"\n')
        self.cmd("jmux", "notes", cwd=tree, expected=1)
        self.assertEqual(self.cmd("jmux", "notes", "show", cwd=sub), "newer")
        draft, = (self.home / ".local/state/jmux").glob("unsaved-*.md")
        self.assertEqual(draft.read_text(), "unsaved\n")
        editor.write_text('#!/bin/sh\n: > "$1"\n')
        self.cmd("jmux", "notes", cwd=tree)
        self.assertEqual(self.cmd("jmux", "notes", "show", cwd=sub), "")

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
        os.write(self.fd, b"\x01F")
        data = ""
        while time.monotonic() - start < 4 and needle not in data:
            data += self.read()
        self.assertIn(needle, data[-10000:])
        print("popup visible within ms", round(1000*(time.monotonic()-start)))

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

    def wait_ready_after_launch(self, name):
        self.wait(lambda: name in self.tmux("list-sessions", "-F", "#{session_name}"))
        self.wait_ready(name + ":")

    def test_dashboard_notes(self):
        tree = self.home / "refund checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        editor = self.home / "bin" / "edit"
        editor.write_text("""#!/bin/sh
cat "$1"
echo "Editor ready"
read -r line && echo "$line" >> "$1"
""")
        editor.chmod(0o755)
        self.env.update(EDITOR=str(editor))
        self.server()
        pane = self.tmux("new-session", "-dP", "-F", "#{pane_id}", "-s", "refunds",
                         "-c", str(tree), "exec jmux run codex")
        self.wait_ready(pane)
        self.attach()
        self.popup_text("fix/refunds", b"\x06")
        self.popup_text("Local pins", b"2")
        self.popup_text("Editor ready", b"\x05")
        self.popup_text("Main reminder", b"Main reminder\r")
        self.popup_text("fix/refunds", b"\x0a")
        self.popup_text("Editor ready", b"\x05")
        self.popup_text("Check refunds", b"Check refunds\r")
        self.popup_text("Main reminder", b"\x0b")
        self.popup_text("Check refunds", b"1")
        os.write(self.fd, b"\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "refunds")
        before = self.tmux("list-panes", "-a", "-F", "#{pane_id}")
        view = self.popup_text("Editor ready", b"\x01N")
        self.assertIn("Check refunds", view)
        self.assertEqual(self.tmux("list-panes", "-a", "-F", "#{pane_id}"), before)
        os.write(self.fd, b"Verify tax\r")
        self.wait(lambda: self.cmd("jmux", "notes", "show", cwd=tree) == "Check refunds\nVerify tax")
        self.assertEqual(self.cmd("jmux", "notes", "show", cwd=self.repo), "Main reminder")
        self.popup_text("Verify tax", b"\x06")

    def test_dashboard_shortcuts(self):
        self.server()
        self.attach()
        view = self.popup_text("No tracked agents", b"\x06")
        self.assertIn("Projects", view)
        self.assertIn("ctrl+a n/p", view)
        self.popup_text("Local pins", b"2")
        self.popup_text("scroll", b"3")
        self.popup_text("read", b"4")
        self.popup_text("ask", b"1")
        self.popup_text("▶All", b"\x01n")
        self.popup_text("[1]", b"\x01p")
        self.popup_text("[desk]", b"\x1b")
        self.popup_text("No tracked agents", b"\x01f")

    def test_dashboard_question(self):
        self.server()
        tree = self.home / "feature"
        self.cmd("git", "worktree", "add", "-qb", "feature", str(tree), cwd=self.repo)
        (self.home / "pins").write_text(f"{tree}\n")
        self.tmux("new-session", "-d", "-s", "base", "-c", str(self.repo))
        self.attach()
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("Ask Claude", b"\x0e")
        self.popup_text("No matches", b"zzz")
        self.popup_text("api", b"\x15api")
        self.popup_text("ready", b"\r")
        option, instruction = json.loads((self.home / "args-claude").read_text())
        self.assertEqual(option, "--append-system-prompt")
        self.assertIn("Do not edit", instruction)
        pane = self.tmux("list-panes", "-a", "-F", "#{pane_id}", "-f", "#{==:#{@jmux_role},question}")
        self.assertEqual(self.tmux("display", "-p", "-t", pane, "#{pane_current_path}"), str(self.repo))
        self.assertEqual(self.tmux("display", "-p", "-t", pane, "#{session_windows}"), "1")
        event = {"hook_event_name": "UserPromptSubmit", "session_id": "ask", "turn_id": "one"}
        self.popup_text("handled", json.dumps(event).encode() + b"\r")
        self.popup_text("working", b"\x1b")
        self.assertEqual(self.tmux("list-clients", "-F", "#{session_name}"), "desk")
        self.popup_text("[desk]", b"\x1b")
        history = self.home / ".claude/projects/api"
        history.mkdir(parents=True)
        records = [
            {"type": role, "cwd": str(self.repo), "sessionId": "ask",
             "message": {"role": role, "content": text}}
            for role, text in [("user", "Which limit?"), ("assistant", "Daily limit")]
        ]
        saved = history / "ask.jsonl"
        saved.write_text("".join(json.dumps(r) + "\n" for r in records))
        self.event(pane, "Stop", session_id="ask", turn_id="one")
        self.assertEqual(self.cmd("jmux", "status"), "1 reply")
        self.popup_text("Daily limit", b"\x06")
        self.popup_text("ready", b"\r")
        self.popup_text("Question", b"\x1b")
        self.assertEqual(self.cmd("jmux", "status"), "")
        self.popup_text("base", b"2")
        self.popup_text("Question", b"1")
        self.popup_text("No tracked agents", b"\x18")
        self.popup_text("Which limit?", b"\x01n")
        self.assertEqual(set(self.tmux("list-sessions", "-F", "#{session_name}").splitlines()),
                         {"desk", "base"})

    def test_dashboard_question_isolation(self):
        self.server()
        regular = self.tmux("new-session", "-dP", "-F", "#{pane_id}", "-s", "base",
                            "-c", str(self.repo), "exec jmux run claude")
        self.wait_ready(regular)
        self.attach()
        self.popup_text("base", b"\x06")
        self.popup_text("Ask Claude", b"\x18\x0e")
        self.popup_text("ready", b"\r")
        self.popup_text("Question", b"\x1b")
        first = self.tmux("list-panes", "-a", "-F", "#{pane_id}", "-f", "#{==:#{@jmux_role},question}")
        self.popup_text("Ask Claude", b"\x0e")
        self.popup_text("ready", b"\r")
        self.popup_text("Question", b"\x1b")
        self.assertEqual(len(self.tmux("list-panes", "-a").splitlines()), 4)
        os.write(self.fd, b"\x18")
        self.wait(lambda: len(self.tmux("list-panes", "-a").splitlines()) == 3)
        remaining = self.tmux("list-panes", "-a", "-F", "#{pane_id}").splitlines()
        self.assertIn(first, remaining)
        self.assertIn(regular, remaining)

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
        self.popup_text("past totals", b"\x01n")
        self.assertFalse((self.home / "args-codex").exists())
        os.write(self.fd, b"/live\r\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{pane_id}") == pane)
        self.assertEqual(len(self.tmux("list-panes", "-a").splitlines()), 2)
        self.popup_text("billing", b"\x01g")
        self.popup_text("past totals", b"\x01n")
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
        screen = self.popup_text("77%", b"\x01n")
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
            subprocess.run(["jmux", "notes", "--stdin"], input=f"Reminder for {name}",
                           text=True, check=True, cwd=path, env=self.env, timeout=10)
            pane = self.tmux("new-session", "-dP", "-F", "#{pane_id}", "-s", name,
                             "-c", str(path), "exec jmux run codex")
            self.wait_ready(pane)
        view = self.popup_text("Reminder for renamed", b"\x01g")
        self.assertIn("[5]", view)
        self.assertIn("fix/refunds", view)
        self.assertIn("api", view)
        self.assertIn("no hook yet", view)
        self.popup_text("Reminder for primary", b"\x0a")
        self.popup_text("Reminder for renamed", b"\x0b")
        os.write(self.fd, b"api refunds\r")
        self.wait(lambda: self.tmux("list-clients", "-F", "#{session_name}") == "renamed")

    def test_dashboard_projects(self):
        self.server()
        self.attach()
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
        self.tmux("new-session", "-d", "-s", "base", "-c", str(self.repo))
        self.tmux("new-session", "-d", "-s", "renamed", "-c", str(tree))
        self.tmux("new-window", "-d", "-t", "renamed:", "-c", str(tree))
        (tree / "unsaved").write_text("keep")
        pins = self.home / "pins"
        before = pins.read_text()
        self.attach()
        self.popup_text("No tracked agents", b"\x01g")
        self.popup_text("Local pins", b"2")
        self.popup_text("renamed", b"refunds")
        self.popup_text("Closed", b"\x18")
        self.assertEqual(set(self.tmux("list-sessions", "-F", "#{session_name}").splitlines()), {"desk", "base"})
        self.assertEqual((tree / "unsaved").read_text(), "keep")
        self.assertEqual(pins.read_text(), before)
        self.popup_text("base", b"\x08")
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
        self.popup_text("Local pins", b"2")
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
        self.popup_text("Local pins", b"2")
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
        self.popup_text("Local pins", b"2")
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
        self.popup_text("Refund history", b"\x01n")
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
        self.popup_text("Local pins", b"2")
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
        self.popup_text("Investigate rounding", b"\x01n")
        moved = self.home / "moved"
        self.repo.rename(moved)
        self.popup_text("original directory unavailable", b"\r")
        self.assertFalse((self.home / "args-claude").exists())
        moved.rename(self.repo)
        os.write(self.fd, b"\r")
        self.wait_ready_after_launch("api")
        self.assertEqual(json.loads((self.home / "args-claude").read_text()), ["--resume", "saved"])
        self.assertEqual(self.cmd("jmux", "transcript", "list", cwd=self.repo), "")

    def test_picker_remove_worktree(self):
        self.server()
        tree = self.home / "checkout"
        self.cmd("git", "worktree", "add", "-qb", "fix/refunds", str(tree), cwd=self.repo)
        self.tmux("new-session", "-d", "-s", "billing", "-c", str(tree))
        self.attach()
        self.popup("billing")
        self.popup_text("ignored files", b"billing\x04")
        os.write(self.fd, b"yes\r")
        self.wait(lambda: self.tmux("list-sessions", "-F", "#{session_name}") == "desk")
        self.assertFalse(tree.exists())
        self.cmd("git", "show-ref", "--verify", "refs/heads/fix/refunds", cwd=self.repo)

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
