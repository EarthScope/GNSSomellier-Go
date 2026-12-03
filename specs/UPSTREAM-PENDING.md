# Specs pending upstream

These specs are a vendored copy of gpm-specs (see `SOURCE`; base commit
`a9e685bd5decc6e7cde1bfe45e93a7557d129fd1`). The additions below are local and
have not yet been contributed upstream.

| Schema | Added key |
| --- | --- |
| local layout collection (`local/*.yaml`) | `keep_compressed` (keep a collection's files as published, compressed) |
| center server (`centers/*.yaml`, `servers[]`) | `max_connections` (most connections to hold open to the server at once; 4 when absent) |

The JPL native GipsyX specs that used it are no longer vendored here; they ship
with the GipsyX processing engine (and, for tests, `internal/testspecs`).

One value is also changed locally:

| File | Change |
| --- | --- |
| `products/product_spec.yaml` | every `PRODUCT` binding pins `V: "0"`. Centers publish version 0 for all but the IGS real-time combinations, which no center spec offers; binding it lets a search name the whole file stem. |
