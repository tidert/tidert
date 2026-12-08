# Governance

This document says who decides what in FluxRT and how someone comes to take part in those decisions. It changes
through a pull request approved by the lead maintainer.

## Areas

The project is split into areas. Each area has its own reviewers and approvers, listed in
[MAINTAINERS.md](MAINTAINERS.md) and enforced by [.github/CODEOWNERS](.github/CODEOWNERS).

| Area | Paths |
|---|---|
| Runtime core | `runtime/` except the paths below |
| Default engine | `runtime/internal/runtime/` (moving to `runtime/harness/`, see issue #3) |
| Gateway | `gateway/` |
| Dashboard | `dashboard/` |
| CLI | `clients/` |
| Documentation | `docs-site/`, `*.md` at the root |
| Release and CI | `.github/`, `deploy/`, `.goreleaser.yaml`, `runtime/Makefile`, `runtime/Dockerfile` |

## Roles

| Role | Can | Becomes one by |
|---|---|---|
| Contributor | Open issues and pull requests, review anything | Contributing |
| Reviewer of an area | Give a review that counts toward approval in that area | Five merged pull requests in the area and regular, useful reviews there; nominated by an approver of the area |
| Approver of an area | Approve and merge pull requests in that area | Three months as a reviewer of the area; nominated by a maintainer, no objection from the others within a week |
| Maintainer | Approve and merge anywhere, triage, cut releases, change this document's processes | Sustained work as an approver across areas; nominated by a maintainer, accepted by the lead maintainer |
| Lead maintainer | Settle a decision when consensus fails; approve changes to this document | Named in MAINTAINERS.md |

A nomination is a pull request to MAINTAINERS.md that links the work behind it. Someone inactive for six months moves to
the emeritus list; they come back by asking.

## How decisions are made

- **Day-to-day changes** go through pull requests. A change is merged once an approver of every area it touches has
  approved it and CI is green. Disagreement in review is settled in the pull request; if it is not, a maintainer decides.
- **Large changes** start as an RFC in `runtime/docs/rfcs/` (or the docs of the area). A change is large when it adds or
  removes a public API, a configuration setting, a database table or a dependency on an outside service, or when it
  changes how data is stored. The RFC is discussed in its pull request. When the discussion has settled, a maintainer
  announces a **final comment period of seven days**; with no new objection, the RFC is accepted and merged.
- **When consensus fails**, the lead maintainer decides and writes down why in the pull request or the RFC.

## Response times

| Event | First answer within |
|---|---|
| Security report ([SECURITY.md](SECURITY.md)) | 5 working days |
| New issue (triaged, see [CONTRIBUTING.md](CONTRIBUTING.md#triage)) | 3 working days |
| Pull request (first review) | 3 working days |

Maintainers rotate the triage duty week by week.

## Code of conduct

Everyone in the project follows the [code of conduct](CODE_OF_CONDUCT.md). Maintainers enforce it.
