import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location(
    "ci_code_changes", Path(__file__).with_name("ci_code_changes.py")
)
filter_changes = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(filter_changes)


class CodeChangeFilterTests(unittest.TestCase):
    def test_docs_and_markdown_only_changes_are_not_code(self):
        for path in [
            "docs/api.md",
            "docs/images/diagram.png",
            "CHANGELOG.md",
            "README.md",
        ]:
            with self.subTest(path=path):
                self.assertFalse(filter_changes.is_code_change(path))

    def test_code_and_documentation_changes_run_validation(self):
        changes = ["CHANGELOG.md", "internal/server.go"]
        self.assertTrue(any(filter_changes.is_code_change(path) for path in changes))

    def test_non_documentation_changes_are_code(self):
        for path in [
            "internal/server/server.go",
            "web/src/App.tsx",
            ".github/workflows/ci.yml",
        ]:
            with self.subTest(path=path):
                self.assertTrue(filter_changes.is_code_change(path))

    def test_installer_dependencies_are_included(self):
        for path in [
            "cmd/loom/main.go", "cmd/loom-msi-setup/main_windows.go",
            "cmd/loom/service_windows.go", "cmd/loom/tray-icon.png",
            "cmd/loom/serve.go", "internal/kernel/config/config.go",
            "internal/appconfig/config.go", "internal/storage/migrate.go",
            "internal/updater/check.go", "internal/buildinfo/version.go",
            "internal/other/helper_windows.go", "go.mod", "go.sum",
            "packaging/windows/loom.wxs", "packaging/windows/msi-smoke-test.ps1",
            ".github/workflows/windows-msi-test.yml", ".github/workflows/ci.yml",
            "scripts/ci_code_changes.py", "scripts/test_ci_code_changes.py",
            "scripts/test_windows_msi.py",
        ]:
            with self.subTest(path=path):
                self.assertTrue(filter_changes.is_installer_change(path))
                self.assertTrue(filter_changes.is_candidate_change(path))

    def test_application_changes_build_candidate_without_full_installer_checks(self):
        for path in [
            "web/src/App.tsx", "web/package.json", "web/pnpm-lock.yaml", "api/openapi.yaml",
            "internal/series/series.go", "internal/metadata/metadata.go", "cmd/loom/movies.go",
        ]:
            with self.subTest(path=path):
                self.assertTrue(filter_changes.is_candidate_change(path))
                self.assertFalse(filter_changes.is_installer_change(path))

    def test_unrelated_changes_do_not_trigger_installer(self):
        for path in [
            "README.md", "docs/api.md", "internal/README.md",
            "Dockerfile.test", "docker-compose.yml", "deploy/helm/values.yaml",
            "website/index.html", "android-tv/build.gradle", "scripts/go-ci.py",
        ]:
            with self.subTest(path=path):
                self.assertFalse(filter_changes.is_installer_change(path))
                self.assertFalse(filter_changes.is_candidate_change(path))

    @patch.object(filter_changes.subprocess, "run")
    def test_pull_request_diff_uses_merge_base(self, run):
        run.return_value = subprocess.CompletedProcess([], 0, "docs/api.md\0")
        self.assertEqual(
            filter_changes.changed_files(
                "pull_request", "", "", "base-sha", "head-sha"
            ),
            ["docs/api.md"],
        )
        self.assertEqual(
            run.call_args.args[0],
            ["git", "diff", "--no-renames", "--name-only", "-z", "base-sha...head-sha"],
        )

    @patch.object(filter_changes.subprocess, "run")
    def test_push_diff_uses_before_and_after_shas(self, run):
        run.return_value = subprocess.CompletedProcess([], 0, "internal/server.go\0")
        self.assertEqual(
            filter_changes.changed_files(
                "push", "refs/heads/topic", "before-sha", "", "head-sha"
            ),
            ["internal/server.go"],
        )
        self.assertEqual(
            run.call_args.args[0],
            ["git", "diff", "--no-renames", "--name-only", "-z", "before-sha", "head-sha"],
        )

    @patch.object(filter_changes.subprocess, "run")
    def test_new_pushes_and_release_tags_run_full_validation(self, run):
        self.assertIsNone(
            filter_changes.changed_files(
                "push", "refs/heads/topic", filter_changes.ZERO_SHA, "", "head-sha"
            )
        )
        self.assertIsNone(
            filter_changes.changed_files(
                "push", "refs/tags/v1.2.3", filter_changes.ZERO_SHA, "", "head-sha"
            )
        )
        run.assert_not_called()

    @patch.object(filter_changes.subprocess, "run")
    def test_renamed_installer_file_keeps_both_paths_and_unusual_names(self, run):
        run.return_value = subprocess.CompletedProcess(
            [], 0, "packaging/windows/old name.ps1\0web/new\nname.ts\0"
        )
        files = filter_changes.changed_files("push", "refs/heads/topic", "old", "", "new")
        self.assertEqual(files, ["packaging/windows/old name.ps1", "web/new\nname.ts"])
        self.assertTrue(any(filter_changes.is_installer_change(path) for path in files))
        self.assertIn("--no-renames", run.call_args.args[0])

    def test_outputs_are_fail_closed_for_unknown_and_filtered_for_unrelated(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output"
            for files, code, installer, candidate in [
                (None, True, True, True),
                (["deploy/example.yaml"], True, False, False),
                (["docs/example.md"], False, False, False),
                (["web/src/App.tsx"], True, False, True),
                (["internal/series/series.go"], True, False, True),
                (["internal/kernel/config/config.go"], True, True, True),
                (["web/src/App.tsx", "go.sum"], True, True, True),
            ]:
                with self.subTest(files=files):
                    output.write_text("")
                    with patch.dict(os.environ, {"GITHUB_OUTPUT": str(output)}), \
                         patch.object(filter_changes, "changed_files", return_value=files):
                        filter_changes.main()
                    values = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    self.assertEqual(values["code"], str(code).lower())
                    self.assertEqual(values["installer"], str(installer).lower())
                    self.assertEqual(values["candidate"], str(candidate).lower())
                    expected_suites = ["virtual", "localservice", "tray"]
                    if installer:
                        expected_suites.extend(["core", "accounts"])
                    self.assertEqual(json.loads(values["suites"]), expected_suites)

    @patch.object(filter_changes.subprocess, "run")
    def test_dispatch_is_full_validation_without_a_diff(self, run):
        self.assertIsNone(filter_changes.changed_files("workflow_dispatch", "", "", "", ""))
        run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
