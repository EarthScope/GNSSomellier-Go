# GNSSomellier-Go — domain glossary

The words this codebase uses for its domain. Code, docs and reviews use these
terms with these meanings.

## Dependencies

**Dependency** — a named list of the products one processing task needs
together for a date, plus the order of preference used to choose between
sources. Each dependency is one YAML file under `dependencies/`, used as it is
and never compiled.

**Requirement** — one product in a Dependency, with optional **constraints**
(`TTT: FIN`). A requirement is *required* unless it is marked optional.

**Preference** — a ranking of one field's values (`TTT: FIN, RAP, ULT`). A
preference orders candidates and never excludes them. A value that is not in
the list ranks after every value that is, and values compare without regard
to case. Only the first preference *cascades*, meaning it is tried one value at
a time to narrow which servers are contacted.

**Bundle** — a set of requirements that must all come from one Family, such
as PRIDE-PPPAR's ORBIT, CLOCK, ERP, BIA and ATTOBX. A bundle resolves whole
or not at all.

**Coherence** — the fields that members of a bundle must agree on. The default
is `AAA, TTT, PPP` (analysis center, solution type, project). A bundle may add
fields, for example `V`.

**Family** — one assignment of values to a bundle's coherence fields, such as
`COD/FIN/OPS`. A file belongs to the family given by its values for those
fields. A bundle resolves to exactly one family: the best one, by the
dependency's preferences, in which every required member can be had. Only a
preference on a coherence field can tell two families apart.

**Closest family** — when no family is complete, the best-ranked family that
was seen, together with the required members it **lacks**. It explains why the
bundle failed.

## Storage

**Local storage** — the directory that resolved products are kept in. It is
searched first, and a file already there satisfies its requirement without
contacting a server. It has no type of its own: it is a directory argument.
