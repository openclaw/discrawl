# AGENTS.md

## Independent review

Use a native OpenClaw isolated, read-only subagent for independent P0–P3 review
of the complete pinned candidate. Supply its exact base and candidate identity,
all task-owned changes, and the necessary unchanged context. Resolve findings
and review any resulting changes before delivery. Do not use scripted review
wrappers or automated review-dispatch workflows. Keep ordinary tests, static
analysis, and secret scanning enabled; they do not replace independent review.

## Pull request authoring

**MUST:** Keep **Allow edits from maintainers** enabled for this PR so maintainers
can help update the branch when needed.

## Source comments

- Omit explanatory source comments by default. Use clear names, types and focused tests instead of prose.
- Do not add PR-history notes (`#12345`, "removed old code"), test step narration, regex restatements, or fake/detached `// SAFETY:` labels.
- Never add `@ts-ignore` or `@ts-nocheck` (use `@ts-expect-error` only for negative type tests). Lint disables must name explicit rule(s); never add blanket disables.
- Preserve legal notices, shebangs, consumer-verified machine directives, type tags and public API contract docs. External OS, vendor or protocol constraints that cannot be encoded in code or tests require reviewer verification — do not invent comment tag bypasses.
