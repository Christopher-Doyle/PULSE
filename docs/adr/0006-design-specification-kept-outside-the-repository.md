# 0006 — Design specification kept outside the repository

## Context

PULSE was built against a written design specification that assigns the
requirement IDs used throughout the docs (PU-F01 … PU-N03) and the
acceptance checks. Besides the product design, the document covers how the
build itself was organised, which is not product documentation and would
date quickly.

## Decision

The specification document is not committed. What the repository needs from
it is carried in the repository itself:

- each requirement, with its ID, priority and wording, in
  [requirements-traceability.md](../requirements-traceability.md), together
  with where it is implemented and how it is tested;
- the acceptance checklist in the same file;
- design decisions that go beyond the specification in these ADRs.

## Consequences

- A reader cannot consult the original document from the repository; the
  traceability matrix is the reference for what was required.
- Changes to requirements are made by editing the matrix and, where a
  decision is involved, adding an ADR.
