"""Find GitHub Actions proof that a successful PR run tested the release tree."""

import io
import json
import re
import subprocess
import sys
from typing import cast
from zipfile import BadZipFile, ZipFile

SHA = re.compile(r"[0-9a-f]{40}")
REPOSITORY = re.compile(r"[A-Za-z0-9-]+/[A-Za-z0-9_.-]+")
MAX_ARCHIVE_BYTES = 4096
WORKFLOWS = {"ci", "integration"}


def api(endpoint: str, limit: int = 1_000_000) -> bytes:
    """Read a bounded GitHub API response without forwarding diagnostics."""
    response = subprocess.run(
        ["gh", "api", endpoint],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        timeout=10,
    ).stdout
    if len(response) > limit:
        raise ValueError("GitHub response exceeded its expected size")
    return response


def record(value: object) -> dict[str, object]:
    """Treat missing or unexpected API objects as empty."""
    return cast(dict[str, object], value) if isinstance(value, dict) else {}


def records(value: object) -> list[dict[str, object]]:
    """Read an API list of records."""
    return [record(item) for item in value] if isinstance(value, list) else []


def repository_id(value: object, expected: str) -> int:
    """Identify the named repository using GitHub's numeric ID."""
    repo = record(value)
    name, identifier = repo.get("full_name"), repo.get("id")
    if isinstance(name, str) and name.casefold() == expected.casefold() and type(identifier) is int:
        return identifier
    return 0


def artifact_matches(archive: bytes, tree: str) -> bool:
    """Validate the entire artifact without extracting it."""
    with ZipFile(io.BytesIO(archive)) as proof:
        files = proof.infolist()
        if len(files) != 1 or files[0].filename != "tree.txt" or files[0].file_size not in (40, 41):
            return False
        return proof.read(files[0]) in (tree.encode(), (tree + "\n").encode())


def checked_tree(repo: str, release_commit: str, tree: str, workflow: str) -> tuple[int, int] | None:
    """Match a successful CI attempt and its exact checkout tree to the release."""
    prefix = f"repos/{repo}"
    prs = records(json.loads(api(f"{prefix}/commits/{release_commit}/pulls?per_page=10")))
    for pr in prs:
        if pr.get("merge_commit_sha") != release_commit or not pr.get("merged_at"):
            continue
        base, head = record(pr.get("base")), record(pr.get("head"))
        repo_id = repository_id(base.get("repo"), repo)
        head_sha, number = head.get("sha"), pr.get("number")
        if (
            not repo_id
            or base.get("ref") != "master"
            or repository_id(head.get("repo"), repo) != repo_id
            or not isinstance(head_sha, str)
            or not SHA.fullmatch(head_sha)
            or type(number) is not int
        ):
            continue

        # The API success filter can omit completed runs that report success.
        workflow_url = (
            f"{prefix}/actions/workflows/{workflow}.yml/runs"
            f"?event=pull_request&head_sha={head_sha}&per_page=10"
        )
        runs = record(json.loads(api(workflow_url))).get("workflow_runs")
        for run in records(runs):
            run_id, attempt = run.get("id"), run.get("run_attempt")
            if (
                type(run_id) is not int
                or type(attempt) is not int
                or run.get("path") != f".github/workflows/{workflow}.yml"
                or run.get("event") != "pull_request"
                or run.get("status") != "completed"
                or run.get("conclusion") != "success"
                or run.get("head_sha") != head_sha
                or repository_id(run.get("repository"), repo) != repo_id
                or repository_id(run.get("head_repository"), repo) != repo_id
            ):
                continue

            artifact_name = f"tested-tree-{attempt}"
            listing = f"{prefix}/actions/runs/{run_id}/artifacts?name={artifact_name}&per_page=10"
            artifacts = record(json.loads(api(listing))).get("artifacts")
            for artifact in records(artifacts):
                artifact_id, size = artifact.get("id"), artifact.get("size_in_bytes")
                origin = record(artifact.get("workflow_run"))
                if (
                    type(artifact_id) is not int
                    or type(size) is not int
                    or not 0 < size <= MAX_ARCHIVE_BYTES
                    or artifact.get("name") != artifact_name
                    or artifact.get("expired") is not False
                    or origin.get("id") != run_id
                    or origin.get("head_sha") != head_sha
                    or origin.get("repository_id") != repo_id
                    or origin.get("head_repository_id") != repo_id
                ):
                    continue
                if artifact_matches(api(f"{prefix}/actions/artifacts/{artifact_id}/zip", MAX_ARCHIVE_BYTES), tree):
                    return number, run_id
    return None


def main(arguments: list[str]) -> int:
    """Exit successfully only when matching release evidence exists."""
    if len(arguments) != 4:
        return 1
    repo, release_commit, tree, workflow = arguments
    if not (
        REPOSITORY.fullmatch(repo)
        and repo.split("/")[1] not in (".", "..")
        and SHA.fullmatch(release_commit)
        and SHA.fullmatch(tree)
        and workflow in WORKFLOWS
    ):
        return 1
    try:
        match = checked_tree(repo, release_commit, tree, workflow)
    except (BadZipFile, OSError, RuntimeError, ValueError, subprocess.SubprocessError):
        return 1
    if match is None:
        return 1
    pr_number, run_id = match
    print(f"Release tree passed {workflow} in PR #{pr_number}, run {run_id}.")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
