# AGENTS.md

Rules for any agent or contributor working in this repo.

- **Contract first.** Every endpoint exists in `api/openapi.yaml` before its handler. Spec changes and implementation go in separate commits.
- **Commits:** small, atomic, conventional (`feat(api): …`, `docs(adr): …`). Author is the repo owner's account; no AI co-author trailers. Do not push unless asked.
- **Accepted risks are explicit:** write "accepting <risk> because <reason>" in the relevant ADR or the TSD.
- **Verify before claiming done:** run tests, linters and demos; report the real output.
- **Never log** API keys, session tokens or event `metadata`.

<!-- design-docs:start (managed by the design-docs skill; edit outside these markers) -->
## Design docs and decisions

- Before changing code, configuration, infrastructure or docs, read the ADR index at `docs/adr/README.md` and any ADR related to the area you are touching. Accepted ADRs are binding.
- If a requested change conflicts with an Accepted ADR, the TSD or the PRD, **stop and ask the user before writing anything.** Name the ADR or doc section, quote what it decided, and explain how the request differs.
- Never edit the decision of an Accepted ADR. To change a decision, propose a new ADR that supersedes it, and mark the old one `Superseded by NNNN` only after the user agrees.
- When a change alters behaviour, interfaces, deployment or failure handling, update the affected docs (TSD, diagrams, failure modes, runbook) in the same change.
- Do not write example or hypothetical postmortems. Postmortems record real incidents only.

| Doc | Path |
|---|---|
| ADR index | docs/adr/README.md |
| TSD | docs/TSD.md |
| PRD | docs/PRD.md |
| Failure modes | docs/failure-modes.md |
| Runbook | docs/runbook.md |
<!-- design-docs:end -->
