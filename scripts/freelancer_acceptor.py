#!/usr/bin/env python3
"""Freelancer Acceptor: deterministic acceptance checker for Builder output.

Checks the latest builder version directory of a project workdir:
- deliverables.json exists and parses; every declared file exists and is
  non-empty
- summary.en.md and summary.zh.md both exist (bilingual output contract)
- run.log contains no FATAL lines (skipped in --light mode for non-code work)

Writes acceptor/vNNN/report.json plus report.en.md and report.zh.md, prints
the JSON verdict on stdout. Exit 0 on pass, 2 on fail.
"""
import argparse
import subprocess
import json
import logging
import os
import re
import sys
import time
from pathlib import Path

from freelancer_execution_guard import ExecutionGuardError, require_execution

LOG = logging.getLogger("freelancer_acceptor")

VERSION_RE = re.compile(r"^v(\d{3,})$")


def log(message: str) -> None:
    print(f"acceptor: {message}", file=sys.stderr)


def next_version_dir(builder_root: Path) -> str:
    if not builder_root.is_dir():
        return "v001"
    max_seen = 0
    for entry in builder_root.iterdir():
        match = VERSION_RE.match(entry.name)
        if match:
            max_seen = max(max_seen, int(match.group(1)))
    return f"v{max_seen + 1:03d}"


def latest_builder_version(project_dir: Path) -> Path | None:
    builder_root = project_dir / "builder"
    if not builder_root.is_dir():
        return None
    candidates = [p for p in builder_root.iterdir() if p.is_dir() and VERSION_RE.match(p.name)]
    if not candidates:
        return None
    return max(candidates, key=lambda p: int(VERSION_RE.match(p.name).group(1)))


def acceptance_problems(version_dir: Path, entries: list) -> list[str]:
    problems: list[str] = []
    for i, entry in enumerate(entries):
        if not isinstance(entry, dict):
            problems.append(f"entry {i} not an object")
            continue
        criterion = str(entry.get("criterion", "")).strip()
        evidence = str(entry.get("evidence", "")).strip()
        # Agents append prose after the path ("output/x.md — the report
        # shows ...", "output/x.mp4 (and its siblings) — details"). The file
        # existence check is the substance: verify the leading path and
        # ignore the prose (2027-01-01 E2E finding).
        while True:
            cuts = [evidence.find(sep) for sep in (" — ", " —", "— ", " -- ", " (") if sep in evidence]
            if not cuts:
                break
            evidence = evidence[:min(cuts)].strip()
        if not criterion:
            problems.append(f"entry {i}: empty criterion")
        if not evidence:
            problems.append(f"entry {i}: empty evidence")
            continue
        try:
            target = (version_dir / evidence).resolve()
            inside = target.is_relative_to(version_dir.resolve())
        except (OSError, ValueError):
            inside = False
        if not inside:
            problems.append(f"entry {i}: evidence escapes version dir: {evidence}")
        elif not target.is_file():
            problems.append(f"entry {i}: evidence missing: {evidence}")
        elif target.stat().st_size == 0:
            problems.append(f"entry {i}: evidence empty: {evidence}")
    return problems


def run_compile_checks(version_dir: Path, files: list[str]) -> tuple[bool, str]:
    """Deterministic syntax/compile gate over the declared code files.

    Covers what compiles offline with no dependency install: python via
    py_compile, javascript via node --check, go via go build when a module
    file is present. Typescript needs node_modules to be meaningful and is
    left to the acceptance evidence; a missing toolchain fails visible so
    the operator judges instead of the gate silently skipping.
    """
    commands: list[tuple[list[str], str]] = []
    for rel in files:
        path = version_dir / rel
        if not path.is_file():
            continue
        suffix = path.suffix
        if suffix == ".py":
            commands.append(([sys.executable, "-m", "py_compile", str(path)], rel))
        elif suffix == ".js":
            commands.append((["node", "--check", str(path)], rel))
        elif suffix == ".go" and (version_dir / "go.mod").is_file():
            commands.append((["go", "build", "./..."], "go package"))
    if not commands:
        return True, "no runnable compile check (no .py/.js files or go.mod)"
    failures: list[str] = []
    for cmd, label in commands:
        try:
            proc = subprocess.run(cmd, capture_output=True, text=True, timeout=120, cwd=str(version_dir))
        except FileNotFoundError:
            failures.append(f"{label}: toolchain missing ({cmd[0]})")
            continue
        except subprocess.TimeoutExpired:
            failures.append(f"{label}: compile timed out")
            continue
        if proc.returncode != 0:
            text = (proc.stderr or proc.stdout).strip()
            first = text.splitlines()[0] if text else f"exit {proc.returncode}"
            failures.append(f"{label}: {first}")
    return not failures, "; ".join(failures) if failures else f"{len(commands)} compiled"


def run_checks(project_dir: Path, light: bool) -> dict:
    checks: list[dict] = []

    def add(name: str, ok: bool, detail: str) -> None:
        checks.append({"name": name, "ok": ok, "detail": detail})

    version_dir = latest_builder_version(project_dir)
    version = version_dir.name if version_dir else ""
    if version_dir is None:
        add("builder_output", False, "no builder version directory found")
        return {"status": "fail", "version": "", "checks": checks}

    deliverables_path = version_dir / "deliverables.json"
    files: list[str] = []
    if deliverables_path.is_file():
        try:
            data = json.loads(deliverables_path.read_text(encoding="utf-8"))
            files = [str(f) for f in data.get("files", [])]
            add("deliverables_manifest", True, f"{len(files)} declared")
        except (json.JSONDecodeError, OSError) as exc:
            add("deliverables_manifest", False, f"unreadable: {exc}")
    else:
        add("deliverables_manifest", False, "deliverables.json missing")

    def escapes_version_dir(rel: str) -> bool:
        try:
            return not (version_dir / rel).resolve().is_relative_to(version_dir.resolve())
        except (OSError, ValueError):
            return True

    escapes = [f for f in files if escapes_version_dir(f)]
    missing = [f for f in files if f not in escapes and not (version_dir / f).is_file()]
    if files and not missing and not escapes:
        add("deliverables_exist", True, "all declared files present")
    else:
        detail = []
        if missing:
            detail.append(f"missing: {missing}")
        if escapes:
            detail.append(f"path escapes version dir: {escapes}")
        add("deliverables_exist", False, "; ".join(detail))

    empty = [f for f in files if f not in escapes and (version_dir / f).is_file() and (version_dir / f).stat().st_size == 0]
    if files and not empty:
        add("deliverables_nonempty", True, "no empty files")
    else:
        add("deliverables_nonempty", False, f"empty: {empty}")

    for summary, label in (("summary.en.md", "summary_english"), ("summary.zh.md", "summary_chinese")):
        ok = (version_dir / summary).is_file() and (version_dir / summary).stat().st_size > 0
        add(label, ok, f"{summary} present" if ok else f"{summary} missing")

    # acceptance.json binds every quoted criterion to an evidence file the
    # operator can open; verdicts stay deterministic (existence checks only).
    if not light:
        acceptance_path = version_dir / "acceptance.json"
        if acceptance_path.is_file():
            try:
                entries = json.loads(acceptance_path.read_text(encoding="utf-8"))
                if isinstance(entries, list) and entries:
                    problems = acceptance_problems(version_dir, entries)
                    add("acceptance_manifest", True, f"{len(entries)} criteria")
                    add("acceptance_evidence", not problems,
                        "; ".join(problems) if problems else "all evidence present")
                else:
                    add("acceptance_manifest", False, "empty or not a list")
                    add("acceptance_evidence", False, "no entries")
            except (json.JSONDecodeError, OSError) as exc:
                add("acceptance_manifest", False, f"unreadable: {exc}")
                add("acceptance_evidence", False, "manifest unreadable")
        else:
            add("acceptance_manifest", False, "acceptance.json missing")
            add("acceptance_evidence", False, "acceptance.json missing")

    if not light:
        ok, detail = run_compile_checks(version_dir, files)
        add("functional_compile", ok, detail)

    if not light:
        run_log = version_dir / "run.log"
        if run_log.is_file():
            text = run_log.read_text(encoding="utf-8", errors="replace")
            fatal_lines = [line for line in text.splitlines() if "FATAL" in line]
            add("run_log_clean", not fatal_lines, "no FATAL lines" if not fatal_lines else fatal_lines[0])
        else:
            add("run_log_clean", False, "run.log missing")

    passed = all(c["ok"] for c in checks)
    return {"status": "pass" if passed else "fail", "version": version, "checks": checks}


def write_reports(project_dir: Path, version: str, result: dict, canonical_id: str = "") -> Path:
    acceptor_root = project_dir / "acceptor"
    version_dir = acceptor_root / next_version_dir(acceptor_root)
    version_dir.mkdir(parents=True, exist_ok=True)

    payload = {
        "schema_version": 1,
        "canonical_id": canonical_id,
        "builder_version": version,
        "status": result["status"],
        "checked_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "checks": result["checks"],
    }
    report_path = version_dir / "report.json"
    tmp = report_path.with_suffix(".json.tmp")
    tmp.write_text(json.dumps(payload, indent=4, ensure_ascii=False) + "\n", encoding="utf-8")
    tmp.replace(report_path)

    lines_en = [f"# Acceptance report (builder {version})",
                "",
                f"Verdict: **{result['status']}**", ""]
    lines_zh = [f"# 验收报告（builder {version}）",
                "",
                f"结论：**{'通过' if result['status'] == 'pass' else '未通过'}**", ""]
    for check in result["checks"]:
        mark = "PASS" if check["ok"] else "FAIL"
        lines_en.append(f"- {mark} {check['name']}: {check['detail']}")
        zh_mark = "通过" if check["ok"] else "未通过"
        lines_zh.append(f"- {zh_mark} {check['name']}: {check['detail']}")
    (version_dir / "report.en.md").write_text("\n".join(lines_en) + "\n", encoding="utf-8")
    (version_dir / "report.zh.md").write_text("\n".join(lines_zh) + "\n", encoding="utf-8")
    LOG.info("acceptor: report written version_dir=%s", version_dir)
    return version_dir


def main() -> int:
    parser = argparse.ArgumentParser(description="Freelancer Acceptor deterministic checks")
    parser.add_argument("--project-dir", required=True, help="project work directory")
    parser.add_argument("--light", action="store_true", help="light rules for non-code work")
    parser.add_argument("--canonical-id", default="", help="canonical lead id recorded in the report")
    parser.add_argument("--console-dir", type=Path, default=Path(os.environ.get("FUSION_CONSOLE_DIR", "~/.fusion/fusion-console")).expanduser())
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")

    project_dir = Path(args.project_dir).expanduser().resolve()
    console_dir = args.console_dir.expanduser()
    try:
        snapshot = require_execution(console_dir, "freelancer_account", "freelancer:authenticated-user", "acceptor.report")
    except ExecutionGuardError as exc:
        LOG.error("acceptor execution denied: %s", exc)
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 1
    if not project_dir.is_dir():
        log(f"project dir not found: {project_dir}")
        return 2
    result = run_checks(project_dir, light=args.light)
    try:
        require_execution(console_dir, "freelancer_account", "freelancer:authenticated-user", "acceptor.report", snapshot=snapshot)
    except ExecutionGuardError as exc:
        LOG.error("acceptor execution denied before report: %s", exc)
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 1
    version_dir = write_reports(project_dir, result["version"], result, canonical_id=args.canonical_id)
    print(json.dumps({
        "status": result["status"],
        "report": str(version_dir / "report.json"),
        "checks": result["checks"],
    }))
    return 0 if result["status"] == "pass" else 2


if __name__ == "__main__":
    sys.exit(main())
