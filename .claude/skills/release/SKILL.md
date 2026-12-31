---
name: release
description: Releases FoxTerm, the app and the server image, from choosing the version number to the published release. Use when the user asks to release, tag, or publish a version, or asks what the next version is ("rilis", "buat tag", "commit push release", "versi berikutnya apa"). Do not use for only a commit or a push.
argument-hint: "[vX.Y.Z | rc | major]"
---

# Release FoxTerm

A tag such as `v1.2.3` is the only source of the version. Pushing it runs `.github/workflows/build.yml`, which builds and tests everything, then waits for approval. Nothing is public until that approval. After it, installed apps offer the update and `ghcr.io/kimak-lab/foxterm-server:latest` moves, and neither can be taken back.

Arguments: $ARGUMENTS

`release.sh` is next to this file. Run it from the root of the repository: `.claude/skills/release/release.sh`.

If the user only asks for the next version, do step 2 and stop.

## 1. Get `main` ready

- Release from `main`. If the work is on another branch, ask before merging it.
- Commit everything in the working tree, also what another session made, in one commit per feature, as [Conventional Commits](https://www.conventionalcommits.org). The types decide the version. Look at the changes first, and ask about any that look unfinished.
- Fetch. If `origin/main` has commits that are not here, stop and tell the user.
- Run the tests once, only for what has changed since the last release and was not tested since:

| Changed | Run |
|---|---|
| The app or `protocol/` | `wails3 task test` |
| `server/` or `protocol/` | `wails3 task test:server` (needs Docker) |
| `internal/adapter/control` or `internal/adapter/mcpserver` | `scripts/compat.sh <published tag>`, not in a terminal of FoxTerm |

Run those that apply at the same time. Do not start them with `nohup`: it makes the tests of remote access much slower. If a test fails, fix it before you go on.

## 2. Choose the number

Run `release.sh next`, with `--rc` for a prerelease. It counts from the last **published** release:

| Commits since then | Before 1.0 | From 1.0 |
|---|---|---|
| A breaking change: `feat!:`, `fix!:`, or `BREAKING CHANGE:` | minor | major |
| At least one `feat:` | minor | minor |
| Anything else | patch | patch |

- **A number is used once.** If a tag was pushed but its build failed or was cancelled, the next one is a patch higher: `v0.16.0` was cancelled, so its content came out as `v0.16.1`. Never move, delete, or push a tag again.
- `v1.0.0` is a decision of the user. Use `--major` only if they ask for it.
- A prerelease is `v1.2.3-rc.1`, then `-rc.2`. The final release is `v1.2.3`. The workflow refuses any other form.
- If the user names a version, use it if it is higher than all tags. If it differs from what the script says, mention that once.
- Read the commits too. If a type is wrong, such as a new feature called `refactor:`, follow what the change does and say so.

## 3. Ask once

Show the tag with the reason in one line, what users will notice, and what has not been tested. Then ask whether to push `main` and the tag, and to publish when the build passes. That one answer covers steps 4 to 6.

Skip the question if the user already asked for the release itself, such as "commit push release" or `/release v1.2.3`. Still say which tag you will push. Ask anyway if something looks unfinished, or if the release breaks something for users.

## 4. Push the tag

```bash
git push origin main
git tag <tag>
git push origin <tag>
```

Tags are lightweight. Push only this tag, never `--tags`.

Then run `release.sh wait <tag>` in the background. The build takes about 8 to 15 minutes. Write the release notes meanwhile.

If the build fails, read `gh run view <run> --log-failed`. Fix the cause on `main`, and start again from step 2 with the next number. For a job that only failed because of the network or a runner, use `gh run rerun <run> --failed`, which keeps the number.

## 5. Write the notes

GitHub only generates a link to the changes, so write notes for every release that users will notice. In English, in the style of [v0.16.1](https://github.com/kimak-lab/FoxTerm/releases/tag/v0.16.1), in a file outside of the repository:

- One `##` section for each feature: what users can do now, and where to find it. Fixes go together in one short list. Leave out tests, refactoring, and CI.
- Use `> [!IMPORTANT]` for what changes without the user doing anything, breaks something, or concerns security.
- Say if both computers or the server need this version, and what has not been tested, as in `README.md`.
- Link to the documentation at the tag, not at `main`.
- End with `**Full Changelog**: https://github.com/kimak-lab/FoxTerm/compare/<published tag>...<tag>`.

## 6. Publish

When `wait` says that the build waits for approval:

1. Run `release.sh approve <tag>`. It refuses a release that is older than the published one. Do not approve in another way to get around that.
2. Run `release.sh wait <tag>` again, until the run has ended with `success`. This includes the image of the server.
3. `gh release edit <tag> --notes-file <file>`
4. Check with `gh release view <tag> --json isPrerelease,assets,body`. There must be an archive for Linux on amd64 and arm64 (Windows is not released for now, see `build.yml`), and `SHA256SUMS`, `SHA256SUMS.sig`, and `SHA256SUMS.sshsig`. Except for a prerelease, `gh release view --json tagName` without a tag must show this one.

If only the job `Image` failed, the app is already released: run that job again with `gh run rerun <run> --failed`.

## 7. Report

Give the link to the release, and what is in it. Also say:

- If `server/` or `protocol/` changed: servers do not update themselves, and have to be deployed again.
- Which manual tests are still open.
- Which older runs still wait for approval (`gh run list --workflow build.yml --status waiting`). They should be rejected, not approved.
