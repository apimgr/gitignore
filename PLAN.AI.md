# AI.md Alignment Plan

## Objective

Bring the whole repository into alignment with the current AI.md and IDEA.md. AI.md is authoritative and read-only. Preserve unrelated user changes and track only remaining project work in TODO.AI.md.

## Completed implementation

- Completed the PART-by-PART requirements comparison across the repository, including configuration, database and backup behavior, server routes and rendered pages, client commands, localization, security, operations, tests, CI, and current documentation.
- Aligned the owner-token cookie name and retained existing sessions through the compatibility path explicitly required by the current AI.md.
- Updated all registered server-rendered pages and shared layout components to meet the page, accessibility, localization, consent, navigation, and responsive requirements.
- Updated IDEA.md, README, and the documentation site to match current behavior and canonical configuration.
- Reworked configuration migration to keep non-secret settings in their source file, use `server.d/` for operator drop-ins, and migrate credentials to canonical paths in `secrets.yml` with byte-preserving backups.
- Aligned FQDN and URL normalization, trusted-proxy URL detection, CORS behavior, and server signal/service-manager package boundaries with the current specification.
- Updated all supported AI instruction mirrors, CI temp/cache locations, generated coverage handling, configuration/security docs, and localized configuration key names.
- Implemented the current backup naming rule: scheduled full backups use the date-based name when available and a timestamped name on same-day collisions; full and manual backups are not overwritten.
- Hardened the E2E cache override so it cannot traverse out of the project temp directory or recursively change ownership of an arbitrary external mount.
- Updated stale project audit and plan material against the current specification. AI.md-only defects were sent to the coordinating session for the shared template inbox; no shared aggregate file was edited here.

## Verification completed

- Wrapped `make test` passed with 62.3% coverage, including stylelint, Go vet, staticcheck, govulncheck, ShellCheck, shfmt, the E2E cache-safety regression, Go tests, and binary/API smoke checks.
- The standalone wrapped lint gate passed (`stylelint`, `go vet`, and `staticcheck`).
- Strict MkDocs build passed in Docker after the final security and configuration documentation corrections.
- All-platform build, browser E2E, Docker smoke tests, and systemd Incus lifecycle checks passed earlier in this alignment run.
- OpenRC Incus remains unverified because the guest cannot reach DNS or the explicitly configured resolver; keep the matching item in TODO.AI.md.

## Remaining work

1. Retry the OpenRC Incus suite when guest network egress is available; its latest retry with `INCUS_DNS_SERVER=1.1.1.1` failed with `Network unreachable`.
2. Finish the diff and instruction review, prepare COMMIT_MESS, and use the prescribed `gitcommit` workflow. Check GitHub CI after push and resolve failures.

## Constraints

- Never edit AI.md. Re-read the applicable AI.md section before making related changes.
- Preserve no-JavaScript form behavior, route contracts, accessibility, locale key and placeholder parity, and supported-language registry parity.
- Do not expose credentials in documentation. Keep execution artifacts in project-scoped temporary storage and remove only artifacts created for this work.
- Keep implementation work in this repository's TODO system. Record only verified AI.md-internal defects in the shared template inbox, after checking for duplicates.
