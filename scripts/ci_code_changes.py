#!/usr/bin/env python3
"""Determine whether a push or pull request changes code rather than docs only."""

import json
import os
from pathlib import Path
import subprocess
import sys


ZERO_SHA = "0" * 40


def is_code_change(path):
    normalized = path.replace("\\", "/")
    return not (
        normalized.startswith("docs/")
        or normalized.lower().endswith(".md")
    )


def is_installer_change(path):
    """Installer authoring, service, account and machine-state dependencies."""
    path = path.replace("\\", "/")
    if path.lower().endswith(".md") or path.startswith("docs/"):
        return False
    name = path.rsplit("/", 1)[-1]
    return (
        path.startswith(("cmd/loom-msi-setup/", "packaging/windows/",
                         "internal/kernel/config/", "internal/kernel/logging/",
                         "internal/appconfig/", "internal/storage/", "internal/safety/",
                         "internal/updater/", "internal/updates/", "internal/buildinfo/",
                         "internal/systemlogs/"))
        or (path.startswith(("cmd/", "internal/")) and
            ("_windows." in name or "_windows_" in name or "/windows/" in path))
        or (path.startswith("cmd/loom/") and
            (name.startswith(("service_", "tray_")) or
             name in {"main.go", "serve.go", "wire_infra.go", "tray-icon.png"}))
        or path in {
            "go.mod", "go.sum", "sqlc.yaml",
            ".github/workflows/ci.yml", ".github/workflows/windows-msi-test.yml",
            "scripts/ci_code_changes.py", "scripts/test_ci_code_changes.py",
            "scripts/test_windows_msi.py",
        }
    )


def is_candidate_change(path):
    """Application, frontend and installer inputs to the downloadable MSI."""
    path = path.replace("\\", "/")
    if path.lower().endswith(".md") or path.startswith("docs/"):
        return False
    return is_installer_change(path) or path.startswith(
        ("cmd/loom/", "internal/", "api/", "web/")
    )


def changed_files(event_name, ref, before, base_sha, head_sha):
    if event_name == "push" and ref.startswith("refs/tags/"):
        return None
    if event_name == "pull_request":
        revisions = [f"{base_sha}...{head_sha}"]
    elif event_name == "push":
        if not before or before == ZERO_SHA:
            return None
        revisions = [before, head_sha]
    else:
        return None

    result = subprocess.run(
        ["git", "diff", "--no-renames", "--name-only", "-z", *revisions],
        check=True,
        capture_output=True,
        text=True,
    )
    return result.stdout.split("\0")[:-1]


def main():
    files = changed_files(
        os.environ.get("EVENT_NAME", ""),
        os.environ.get("REF", ""),
        os.environ.get("BEFORE", ""),
        os.environ.get("BASE_SHA", ""),
        os.environ.get("HEAD_SHA", ""),
    )
    code_changed = files is None or any(is_code_change(path) for path in files)
    installer_changed = files is None or any(is_installer_change(path) for path in files)
    candidate_changed = files is None or any(is_candidate_change(path) for path in files)
    suites = ["virtual", "localservice", "tray"]
    if installer_changed:
        suites.extend(["core", "accounts"])

    output_path = os.environ.get("GITHUB_OUTPUT")
    if not output_path:
        raise ValueError("GITHUB_OUTPUT is required")
    with Path(output_path).open("a", encoding="utf-8") as output:
        output.write(f"code={str(code_changed).lower()}\n")
        output.write(f"installer={str(installer_changed).lower()}\n")
        output.write(f"candidate={str(candidate_changed).lower()}\n")
        output.write(f"suites={json.dumps(suites, separators=(',', ':'))}\n")


if __name__ == "__main__":
    try:
        main()
    except (OSError, subprocess.CalledProcessError, ValueError) as error:
        print(f"Unable to detect code changes: {error}", file=sys.stderr)
        raise SystemExit(1) from error
