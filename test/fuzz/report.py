#!/usr/bin/env python3
"""Write a report of a failed fuzz run.

    BOMBADIL=/path/to/bombadil [FUZZ_URL=...] report.py tui|web OUT_DIR REASON

Reads OUT_DIR/<mode>.trace and writes OUT_DIR/report-<mode>.html, one page with
every picture embedded, and report-<mode>.md, the same without pictures for logs.
A TUI screen is drawn as HTML. The web trace holds screenshots, but they lag a
resize by a step or more, so the failing page is also opened again at FUZZ_URL,
taken through the last resize, and photographed.
"""

import base64
import fcntl
import html
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unicodedata

# States shown, counted back from the violation. Layout properties need up to 20
# bad states in a row, so the earlier ones show the screen before it broke.
OFFSETS = (0, 1, 12, 25)
CHROMES = (
    "google-chrome",
    "chromium",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
)
# The page shows text the fuzzer typed, so nothing in it may run or load.
HEAD = """<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'">
<title>{title}</title>
<style>
body {{ max-width: 1400px; margin: 24px auto; padding: 0 16px; background: #0e0e11; color: #e8e8e8; font: 15px/1.5 system-ui, sans-serif }}
h1, h2 {{ line-height: 1.2 }} h2 {{ margin-top: 40px; border-bottom: 1px solid #3a3e49; padding-bottom: 6px }}
code, pre {{ font: 13px/1.45 Menlo, Consolas, "DejaVu Sans Mono", monospace }}
pre {{ overflow-x: auto; padding: 12px; background: #17171c; border: 1px solid #3a3e49 }}
figure {{ margin: 20px 0 }} figcaption {{ margin-bottom: 8px }} .warn {{ color: #e0b070 }}
img {{ max-width: 100%; border: 1px solid #3a3e49 }}
.screen {{ overflow-x: auto; padding: 8px; border: 1px solid #3a3e49; font: 13px/17px Menlo, Consolas, "DejaVu Sans Mono", monospace }}
.screen div {{ white-space: pre; height: 17px }}
.screen i {{ display: inline-block; height: 17px; overflow: hidden; vertical-align: top; font-style: normal }}
</style>
"""


def trace(path, *args):
    cmd = [os.environ["BOMBADIL"], "trace", str(path), *args]
    return subprocess.run(cmd, check=True, capture_output=True, text=True, timeout=120).stdout


def redact(text):
    return re.sub(r"k=v1\.[A-Za-z0-9._-]+", "k=REDACTED", text)


def cells(char):
    if unicodedata.combining(char) or unicodedata.category(char) in ("Cf", "Mn", "Me"):
        return 0
    return 2 if unicodedata.east_asian_width(char) in "WF" else 1


def screen_html(screen):
    """Draw an ANSI screen. Non-ASCII gets a fixed-width box so columns line up
    whatever fonts the machine has."""
    fg = bg = ""
    bold = inverse = False
    rows = []
    for line in screen.split("\n"):
        row = []
        for part in re.split(r"(\x1b\[[0-9;]*[A-Za-z])", line):
            if part.startswith("\x1b["):
                codes = [int(c or 0) for c in part[2:-1].split(";")] if part.endswith("m") else []
                while codes:
                    c = codes.pop(0)
                    if c == 0:
                        fg, bg, bold, inverse = "", "", False, False
                    elif c == 1:
                        bold = True
                    elif c == 7:
                        inverse = True
                    elif c in (38, 48) and codes[:1] == [2] and len(codes) >= 4:
                        rgb = "rgb({},{},{})".format(*codes[1:4])
                        fg, bg = (rgb, bg) if c == 38 else (fg, rgb)
                        codes = codes[4:]
                continue
            if not part:
                continue
            text = "".join(
                html.escape(ch)
                if " " <= ch <= "~"
                else f'<i style="width:{cells(ch)}ch">{html.escape(ch)}</i>'
                for ch in part
            )
            if inverse:
                fg_bg = (bg or "#0e0e11", fg or "#e8e8e8")
            else:
                fg_bg = (fg, bg)
            style = f"color:{fg_bg[0]};" * bool(fg_bg[0]) + f"background:{fg_bg[1]};" * bool(fg_bg[1]) + "font-weight:bold" * bold
            row.append(f'<span style="{style}">{text}</span>')
        rows.append("<div>" + "".join(row) + "</div>")
    return '<div class="screen">' + "".join(rows) + "</div>"


def find_chrome():
    return next(filter(None, map(shutil.which, CHROMES)), None)


def live_screenshot(url, states):
    """Reopen the failing page, replay its last resize and photograph it. Talks to
    Chrome over --remote-debugging-pipe (fd 3 in, fd 4 out, NUL-separated JSON)."""
    chrome = find_chrome()
    if not chrome:
        return None
    sizes = [{"width": 1024, "height": 768}]  # Bombadil's default viewport
    sizes += [a["SetViewport"] for s in states if isinstance(a := s["metadata"].get("action"), dict) and "SetViewport" in a]
    page_hash = states[-1]["metadata"]["state"]["url"].partition("#")[2]
    to_chrome, send = (fcntl.fcntl(fd, fcntl.F_DUPFD, 10) for fd in os.pipe())
    recv, from_chrome = (fcntl.fcntl(fd, fcntl.F_DUPFD, 10) for fd in os.pipe())

    def wire():
        os.dup2(to_chrome, 3)
        os.dup2(from_chrome, 4)

    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as profile:
        cmd = [chrome, "--headless", "--no-first-run", "--disable-gpu", "--remote-debugging-pipe", f"--user-data-dir={profile}"]
        proc = subprocess.Popen(cmd, preexec_fn=wire, pass_fds=(3, 4), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        os.close(to_chrome)
        os.close(from_chrome)
        watchdog = threading.Timer(60, proc.kill)
        watchdog.start()
        buffer, ids, session = b"", 0, None

        def call(method, **params):
            nonlocal buffer, ids
            ids += 1
            message = {"id": ids, "method": method, "params": params} | ({"sessionId": session} if session else {})
            os.write(send, json.dumps(message).encode() + b"\0")
            while True:
                while b"\0" in buffer:
                    raw, buffer = buffer.split(b"\0", 1)
                    reply = json.loads(raw)
                    if reply.get("id") == ids:
                        if "error" in reply:
                            raise RuntimeError(f"{method}: {reply['error']}")
                        return reply["result"]
                chunk = os.read(recv, 1 << 20)
                if not chunk:
                    raise RuntimeError("Chrome exited")
                buffer += chunk

        def resize(size):
            call("Emulation.setDeviceMetricsOverride", width=size["width"], height=size["height"], deviceScaleFactor=1, mobile=False)
            time.sleep(0.5)

        try:
            target = call("Target.createTarget", url="about:blank")["targetId"]
            session = call("Target.attachToTarget", targetId=target, flatten=True)["sessionId"]
            resize(sizes[-2] if len(sizes) > 1 else sizes[-1])
            call("Page.navigate", url=url)
            time.sleep(2)
            call("Runtime.evaluate", expression=f"location.hash = {json.dumps('#' + page_hash)}")
            time.sleep(1)
            resize(sizes[-1])
            return base64.b64decode(call("Page.captureScreenshot", format="png")["data"])
        finally:
            watchdog.cancel()
            proc.kill()
            proc.wait()
            os.close(send)
            os.close(recv)


def stale(data, states):
    """True when a JPEG is not the size of the window it should show."""
    views = [a["SetViewport"] for s in states if isinstance(a := s["metadata"].get("action"), dict) and "SetViewport" in a]
    if not views or data[:2] != b"\xff\xd8":
        return False
    i = 2
    while not 0xC0 <= data[i + 1] <= 0xC3:
        i += 2 + int.from_bytes(data[i + 2 : i + 4], "big")
    height, width = (int.from_bytes(data[i + n : i + n + 2], "big") for n in (5, 7))
    scale = min(1, 1024 / views[-1]["width"])  # Bombadil shrinks to 1024 wide
    return abs(views[-1]["width"] * scale - width) > 2 or abs(views[-1]["height"] * scale - height) > 2


class Report:
    """The same content as an HTML page and as Markdown."""

    def __init__(self, title):
        self.html = [HEAD.format(title=html.escape(title)), f"<h1>{html.escape(title)}</h1>"]
        self.md = [f"## {title}\n"]

    def heading(self, text):
        self.html.append(f"<h2>{html.escape(text)}</h2>")
        self.md.append(f"### {text}\n")

    def text(self, text):
        self.html.append(f"<p>{html.escape(text)}</p>")
        self.md.append(text + "\n")

    def code(self, text):
        self.html.append(f"<pre>{html.escape(text)}</pre>")
        self.md.append("~~~~~~text\n" + text.rstrip() + "\n~~~~~~\n")

    def write(self, path):
        # Redacted here, once, so no heading, caption or screen can be missed.
        for suffix, parts in ((".html", self.html), (".md", self.md)):
            path.with_name(path.name + suffix).write_text(redact("\n".join(parts)), encoding="utf-8")

    def figure(self, caption, body, warning=""):
        warn = f'<div class="warn">{html.escape(warning)}</div>' if warning else ""
        self.html.append(f"<figure><figcaption>{html.escape(caption)}{warn}</figcaption>{body}</figure>")


def image(data, kind):
    return f'<img alt="" src="data:image/{kind};base64,{base64.b64encode(data).decode()}">'


def action(state):
    return json.dumps(state["metadata"].get("action"), ensure_ascii=True)


def web_screenshot(trace_file, i):
    with tempfile.TemporaryDirectory() as tmp:
        trace(trace_file, "--screenshots", tmp, "--state", str(i))
        return next((p.read_bytes() for p in pathlib.Path(tmp).iterdir()), b"")


def tui_screen(trace_file, i, *args):
    return json.loads(trace(trace_file, "--json", "--screen", "--state", str(i), *args))["screen"] or ""


def add_trace(report, mode, trace_file):
    states = [json.loads(line) for line in trace(trace_file, "--json").splitlines()]
    bad = next((i for i, s in enumerate(states) if s["metadata"]["violations"]), len(states) - 1)
    violations = states[bad]["metadata"]["violations"]
    for v in violations:
        report.text(f"Violated: {v['name']}")
        seen = re.findall(r'"snapshots": (\[.*?\}\])', json.dumps(v))
        for snap in json.loads(seen[0]) if seen else []:
            report.code(f"{snap['name']} = {json.dumps(snap['value'])}")

    report.heading("Screens")
    url = os.environ.get("FUZZ_URL")
    if mode == "web" and url:
        try:
            png = live_screenshot(url, states[: bad + 1])
            if png:
                report.figure("Failing page, opened again and taken through the last resize", image(png, "png"))
        except (OSError, RuntimeError, subprocess.SubprocessError) as e:
            report.text(f"Could not open the failing page again: {e}")
    if mode == "tui":
        report.md.append("~~~~~~text\n" + tui_screen(trace_file, bad).rstrip() + "\n~~~~~~\n")
    for i in sorted({max(0, bad - o) for o in OFFSETS}, reverse=True):
        when = ("The violation" if violations else "Last state") if i == bad else f"{bad - i} actions earlier"
        caption, warning = f"{when}: state {i}, after {action(states[i])}", ""
        if mode == "tui":
            body = screen_html(tui_screen(trace_file, i, "--color"))
        else:
            data = web_screenshot(trace_file, i)
            body = image(data, "jpeg") if data else "<p>No screenshot.</p>"
            if stale(data, states[: i + 1]):
                warning = "This screenshot predates the last resize."
        report.figure(caption, body, warning)
    report.md.append(f"Pictures are in `report-{mode}.html`.\n")

    report.heading("Last actions")
    report.code("\n".join(f"{i:5d}  {action(states[i])}" for i in range(max(0, bad - 20), bad + 1)))


def main():
    mode, out, reason = sys.argv[1], pathlib.Path(sys.argv[2]), sys.argv[3]
    report = Report(f"Fuzz failure: {mode}")
    report.text(reason)
    try:
        if (out / f"{mode}.trace").exists():
            add_trace(report, mode, out / f"{mode}.trace")
        stderr = out / f"{mode}.stderr"
        if stderr.exists() and stderr.stat().st_size:
            report.heading("Stack")
            report.code("\n".join(stderr.read_text(errors="replace").splitlines()[:40]))
    finally:  # a partial report beats none
        report.write(out / f"report-{mode}")


if __name__ == "__main__":
    main()
