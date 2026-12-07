# Repository instructions

## Spec-first development

- Start with the [spec index](spec/README.md). Update the affected spec before implementing a change to behavior, configuration, the API, or deployment. Keep the implementation, tests, and spec consistent in the same change.
- Build in the order defined in [milestones](spec/milestones.md). Record design decisions in the [decision log](spec/decisions.md), and record milestone acceptance in the pull request.
- Parallelize independent milestone work when useful. Give sub-agents distinct ownership, then review and verify the integrated change before delivery.

## Milestone delivery and releases

- Work on a dedicated branch. When a milestone meets its acceptance criteria, squash-merge its pull request into `master` as one commit labeled with the milestone, such as `M1: Service skeleton`, `M2: NZBIndex and SABnzbd`, or `M3: Easynews and NZBLNK`.
- Use CI for automated checks and container smoke tests. Run acceptance that needs real providers or SABnzbd on a deployed test host. Record which checks ran and their results. Keep site-specific deployment files and credentials outside this repository.
- Follow the [release spec](spec/release.md) for publishing. `master` publishes edge builds, and milestone branches publish commit-specific candidates for external acceptance. Milestone numbers label commits. SemVer tags identify versioned releases starting at M7.

## Project conventions

- When a Makefile is present, plain `make` prints help.
- Keep keys and credentials out of tracked files, fixtures, and logs. Use placeholder values in examples.
