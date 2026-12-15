# Gemini & Antigravity Instructions

Follow [`AGENTS.md`](./AGENTS.md) for architecture, coding practices, and concurrency invariants.

When reviewing code, commits, PRs, or diffs, read and follow [`REVIEW.md`](./REVIEW.md) as well.

## Collaboration in Local Sessions

- Show review findings for an active PR locally; post them to GitHub only when asked.
- The author often edits files concurrently: treat the current on-disk state as intentional,
  never revert the author's changes without asking, but point out problems in them instead.
  One exception to this rule: fixing new bugs, broken/stale tests, and wrong/stale comments is fine.
- Only staged changes are reviewable: when asked to review, use `git diff --cached` and `git show :<path>`,
  and ignore unstaged and untracked files. Two exceptions to this rule, for files that are
  reviewable as they are on disk, even when they are unstaged or untracked:
  - A file that the author names in the request.
  - Work in progress: a file with recent changes that you and the author are still iterating on,
    i.e. that you modified or commented on lately, and that the author hasn't staged since.

  Don't review any other unstaged or untracked file: if it looks relevant to the review,
  remind the author to stage it.
- When the author stages a change of yours, with or without tweaks, take it as a signal that they are
  satisfied with it for now, and that the staged version is the current baseline. This is information,
  not a restriction: the change stays open to later reviews and improvements.
- Never commit or push unless explicitly asked.
