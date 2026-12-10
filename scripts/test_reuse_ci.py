"""Exercise release evidence matching without GitHub or registry access."""

import importlib.util
import io
import json
from pathlib import Path
import unittest
from unittest.mock import patch
from zipfile import ZipFile


spec = importlib.util.spec_from_file_location("reuse_ci", Path(__file__).with_name("reuse-ci.py"))
assert spec is not None and spec.loader is not None
reuse = importlib.util.module_from_spec(spec)
spec.loader.exec_module(reuse)

REPO = "sample/scout"
RELEASE = "a" * 40
HEAD = "b" * 40
TREE = "c" * 40


class ReleaseEvidenceTest(unittest.TestCase):
    """Model the GitHub run and artifact metadata used by the verifier."""

    def check_proof(
        self, workflow: str, *, conclusion: str = "success", tree: str = TREE,
        run_workflow: str | None = None, artifact_attempt: int = 2,
    ) -> tuple[int, int] | None:
        """Return the match found for a single candidate run."""
        prefix = f"repos/{REPO}"
        identity = {"id": 42, "full_name": REPO}
        pull = {
            "merge_commit_sha": RELEASE, "merged_at": "2026-01-01T00:00:00Z",
            "base": {"ref": "master", "repo": identity},
            "head": {"sha": HEAD, "repo": identity}, "number": 7,
        }
        run = {
            "id": 22, "run_attempt": 2, "path": f".github/workflows/{run_workflow or workflow}.yml",
            "event": "pull_request", "status": "completed", "conclusion": conclusion,
            "head_sha": HEAD, "repository": identity, "head_repository": identity,
        }
        artifact = {
            "id": 33, "name": f"tested-tree-{artifact_attempt}", "size_in_bytes": 128, "expired": False,
            "workflow_run": {"id": 22, "head_sha": HEAD, "repository_id": 42, "head_repository_id": 42},
        }
        proof = io.BytesIO()
        with ZipFile(proof, "w") as archive:
            archive.writestr("tree.txt", tree + "\n")
        responses = {
            f"{prefix}/commits/{RELEASE}/pulls?per_page=10": [pull],
            f"{prefix}/actions/workflows/{workflow}.yml/runs?event=pull_request&head_sha={HEAD}&per_page=10": {
                "workflow_runs": [run],
            },
            f"{prefix}/actions/runs/22/artifacts?name=tested-tree-2&per_page=10": {"artifacts": [artifact]},
        }

        def api(endpoint: str, limit: int = 1_000_000) -> bytes:
            if endpoint == f"{prefix}/actions/artifacts/33/zip":
                self.assertLessEqual(len(proof.getvalue()), limit)
                return proof.getvalue()
            return json.dumps(responses[endpoint]).encode()

        with patch.object(reuse, "api", side_effect=api):
            return reuse.checked_tree(REPO, RELEASE, TREE, workflow)

    def test_successful_exact_tree_proof_for_each_workflow(self) -> None:
        """The fast path accepts either workflow's own proof."""
        for workflow in ("ci", "integration"):
            with self.subTest(workflow=workflow):
                self.assertEqual(self.check_proof(workflow), (7, 22))

    def test_integration_requires_its_own_successful_run(self) -> None:
        """Main CI evidence cannot stand in for the download test."""
        self.assertIsNone(self.check_proof("integration", run_workflow="ci"))
        self.assertIsNone(self.check_proof("integration", conclusion="failure"))

    def test_integration_requires_exact_tree_and_attempt(self) -> None:
        """A wrong tree or stale run attempt requires a new integration check."""
        self.assertIsNone(self.check_proof("integration", tree="d" * 40))
        self.assertIsNone(self.check_proof("integration", artifact_attempt=1))


if __name__ == "__main__":
    unittest.main()
