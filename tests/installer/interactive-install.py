#!/usr/bin/env python3
"""Exercise the real interactive installer in a disposable system container."""
import errno
import os
import pty
import secrets
import select
import sys
import time

# The caller supplies the container command. Never use real credentials.
secret = secrets.token_urlsafe(24).encode()
answers = [
    (b"LAN panel IP", b"\n"),
    (b"Administrator login", b"installerlab\n"),
    (b"Administrator password", secret + b"\n"),
    (b"Confirm password", secret + b"\n"),
]
args = sys.argv[1:]
if args[0] == "--local-only":
    args = args[1:]
    answers = answers[1:]
if args[0] == "--docker":
    args = args[1:]
    answers = [(b"Administrator [hydraroutecore]:", b"\n"),
               (b"Password (12", secret + b"\n"),
               (b"Confirm password:", secret + b"\n")]
if args[0] == "--default-login":
    args = args[1:]
    answers[1] = (b"Administrator login [hydraroutecore]:", b"\n")
if args[0] in ("--reinstall", "--cancel-reinstall", "--cancel-menu", "--update-current"):
    mode = args.pop(0)
    if mode == "--cancel-menu":
        answers = [(b"Choose action [0]:", b"\n")]
    elif mode == "--update-current":
        answers = [(b"Choose action [0]:", b"1\n")]
    else:
        answers = [(b"Choose action [0]:", b"2\n")] + answers + [
            (b"Confirm clean reinstall? Type yes:", b"yes\n" if mode == "--reinstall" else b"no\n")]
if args[0] == "--uninstall":
    args = args[1:]
    answers = [(b"Type yes:", b"yes\n")]
# Test-harness limit only; real installer deadlines remain unchanged.
timeout_seconds = int(os.environ.get("HRCORE_TEST_INTERACTIVE_TIMEOUT", "600"))
if not 1 <= timeout_seconds <= 3600:
    raise SystemExit("invalid test harness timeout")
pid, fd = pty.fork()
if pid == 0:
    os.execvp(args[0], args)
buf = b""
deadline = time.monotonic() + timeout_seconds
try:
    while time.monotonic() < deadline:
        if not select.select([fd], [], [], 1)[0]:
            continue
        try:
            chunk = os.read(fd, 4096)
        except OSError as exc:
            if exc.errno == errno.EIO:
                break
            raise
        if not chunk:
            break
        buf += chunk
        # Avoid printing any interactive output while handling password prompts.
        if len(answers) > 2 or not answers:
            sys.stdout.buffer.write(chunk.replace(secret, b"[redacted]"))
            sys.stdout.flush()
        if answers and answers[0][0] in buf:
            prompt, reply = answers.pop(0)
            os.write(fd, reply)
            buf = b""
    else:
        os.kill(pid, 15)
        raise SystemExit("installer timed out")
    _, status = os.waitpid(pid, 0)
    if answers:
        raise SystemExit("installer did not complete all expected prompts")
    sys.exit(os.waitstatus_to_exitcode(status))
finally:
    os.close(fd)
