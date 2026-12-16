# Maintainer Guide

This document describes the branching model used in KubeNDT and how external contributions are integrated.

## Branch Model

KubeNDT follows a simple trunk-based model (GitHub Flow):

| Branch | Purpose |
| --- | --- |
| `main` | Always stable and deployable. This is what users see and clone. It is protected: no direct pushes, changes land only through reviewed pull requests with green CI. |
| short-lived branches | One branch per change, branched off `main` and deleted after merge. |

Name working branches by intent, e.g. `feat/ospf-redistribution`, `fix/namespace-409`, `docs/vyos-example`. There is no long-lived integration branch.

Releases are tagged on `main` using semantic versioning. Git tags carry the leading `v` (`v1.0.0`, `v1.1.0`, …); the published container images drop it and use plain semver (`1.0.0`), see [Releasing a New Version](#releasing-a-new-version).

## Handling External Contributions

Contributors open pull requests from their fork targeting `main` (as documented in [CONTRIBUTING.md](../CONTRIBUTING.md)). They cannot push to the repository directly, so every external change arrives as a PR.

Your review checklist:

- [ ] CLA confirmation is present in the PR description
- [ ] Code follows project style
- [ ] No unrelated changes bundled in
- [ ] CI is green (lint, format, build, tests)
- [ ] Docs updated if the change affects them

Once approved and CI is green, merge the PR into `main` and delete the branch.

## Releasing a New Version

A release is a pull request and then a tag. The version is written in several files, and `.github/scripts/check-versions.sh` fails the CI when they disagree.

1. On a branch `release/vX.Y.Z`:
   - `CITATION.cff`: `version` and `date-released`. The `doi` is the concept DOI and stays.
   - `deploy/k8s/kustomization.yaml`: `newTag` of both images, without the `v`.
   - `CHANGELOG.md`: `## [Unreleased]` becomes `## [X.Y.Z] - YYYY-MM-DD` under a new empty `## [Unreleased]`, and the compare links at the end follow.
   - `?ref=vX.Y.Z` in `README.md`, `doc/DEPLOYMENT.md` and `doc/How-to-deploy-a-K8s-cluster.md`, and the `KUBENDT_TAG` examples in `README.md`, `doc/DEPLOYMENT.md` and `deploy/compose/compose.yaml`.
2. Merge it into `main`, so the tag carries those files.
3. Tag `main` and push the tag, which is what starts `.github/workflows/release.yml`:

   ```bash
   git checkout main && git pull
   git tag -a v1.2.0 -m "v1.2.0"
   git push origin v1.2.0
   ```

   The workflow builds the backend, UI and toolbox images and publishes them to GHCR without the leading `v`, so `v1.2.0` is `ghcr.io/emigcm98/kubendt-backend:1.2.0`, and moves `:latest`.
4. Create the GitHub release from that tag: the generated notes, with the release's block of the CHANGELOG above them. Publishing it has Zenodo mint the version's DOI.

### A tag is not moved

Once pushed, a tag is what `?ref=vX.Y.Z` installs fetch, what the images are named after and what Zenodo archived under a DOI. Deleting it and making it again leaves those pointing at something else, so a mistake in a release goes out as the next patch release.

If `release.yml` fails on a network error while downloading modules, run its failed jobs again: the tag and the release stay as they are.

## Keeping `main` Clean

- Never commit directly to `main`; use a branch and a pull request.
- Rely on branch protection to require green CI before merge.
- `main` should always be in a state that someone can clone and deploy.
