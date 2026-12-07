## What Problem This Solves

Discrawl's PR template still uses the November guidance. Contributors should get the same problem, impact, rationale, and evidence prompts as the frozen December 7 core template.

## User Impact

PR authors get the synchronized guidance. There is no runtime change, and the rendered template headings and layout are unchanged. Discrawl's existing requirement to allow maintainer edits is preserved in its existing `AGENTS.md`.

## Why This Change Was Made

Copy the requested core template byte for byte rather than maintain another local variant. The filename and case stay unchanged. No author guide, enforcement, workflow, or tests are added. The frozen comment refers to `CONTRIBUTING.md`; Discrawl has no such file, so the existing local mandatory rule remains in `AGENTS.md` rather than introducing a guide.

## Evidence

- The active template matches frozen core commit `71409ad27f1212c5682f4e7f3e0191f50639e35a`, Git blob `845062eb5dae8101e67cf428923310aa316fd3ed`.
- Verified the bytes outside HTML comments are identical before and after; there is no visible template layout change to illustrate.
- Searched tracked scripts, workflows, and docs: no literal template consumers conflict with the replacement.
- Existing documentation checks pass: 20 tests, zero failures. No tests were added.
- `git diff --check` passes; only the template and `AGENTS.md` are committed. Scratch verification files stay untracked.
- The November template changes (#439 and #444) are already merged; no open overlapping template PR was found.

Requested by @hannesrudolph; implemented by @roboclaw-bot.

## Work sessions

Linked for team reference; these sessions aren’t public.

- [Discussion, implementation and verification](https://team.openclaw.ai/chat/roboclaw/~key/dashboard/e084f59f-e5af-4911-82b5-c018cb1f26f6)
