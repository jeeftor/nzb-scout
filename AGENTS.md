# Repository instructions

## Spec-first development

- Start with the [spec index](spec/README.md). Update the affected spec before implementing a change to behavior, configuration, the API, or deployment. Keep the implementation, tests, and spec consistent in the same change.
- Build in the order defined in [milestones](spec/milestones.md). Record design decisions in the [decision log](spec/decisions.md), and record milestone acceptance in the pull request.
- Parallelize independent milestone work when useful. Give sub-agents distinct ownership, then review and verify the integrated change before delivery.
- Pipeline releases: once a milestone's pull request is in CI, start the next milestone immediately rather than waiting for publish. Keep 2–4 milestones in flight when work is queued — a milestone in CI, one being reviewed, one being implemented, and the release publishing. Dependent milestones stack their branch on the unmerged dependency and rebase after it merges; independent milestones branch from master. Revert or rebase freely if an earlier change fails review — the queue order is a convenience, not a commitment.

## Milestone delivery and releases

- Work on a dedicated branch. When a milestone meets its acceptance criteria, squash-merge its pull request into `master` as one commit labeled with the milestone, such as `M1: Service skeleton`, `M2: NZBIndex and SABnzbd`, or `M3: Easynews and NZBLNK`.
- Do not publish a release per milestone. Keep implementation pipelined and publish in batches when a coherent set of milestones lands or the user asks; choose the SemVer bump by content — patch for fixes, minor for features (pre-1.0 minors may break config/API per spec/release.md), major for breaking changes. Include a user-facing entry in `CHANGELOG.md` for every versioned release, carried inside the release milestone's pull request so the tagged tree is the CI-tested tree (see spec/release.md fast path).
- Use CI for automated checks and container smoke tests. Run acceptance that needs real providers or SABnzbd on a deployed test host. Record which checks ran and their results. Keep site-specific deployment files and credentials outside this repository.
- Follow the [release spec](spec/release.md) for publishing. Publish container images from SemVer tags on `master`. Reuse the successful PR check only when its tested tree matches the tree being published. Milestone numbers label commits. SemVer tags identify versioned releases starting at M7.

## Project conventions

- When a Makefile is present, plain `make` prints help.
- Keep account passwords, API keys, setup keys, and other deployment credentials out of tracked files, fixtures, and logs. Use placeholders for these credentials in examples.
- Usenet archive passwords are non-secret release metadata and may appear in documentation and screenshots.
