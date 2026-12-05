# CQIE dual-route pagination pilot closure

Date: 2026-11-19. This closes the current backend comparison for the bound Chongqing Institute of Engineering template and two development documents. It does not claim production accuracy or human final approval.

## Inputs and authority

- Template SHA-256: `cb409502ed259bef95c268e38a67aa6688c1d93b1bbd6985118516476be41793`.
- Qin converted development paper SHA-256: `170f3b6433ff87796f5c8e5473b680c92c619267af6bbf35df13bff567c4687c`.
- Lu native development reference SHA-256: `a2c6cfeb949f57f05102aeb48b273bdd54598b90a11ee8eb9cd187c96fca3838`.
- Reviewed rule pack SHA-256: `3a722b079f8855722afbdfb09dc9bb48b032edec6ef44723103a068c700608fe`. User-requested layout quality supplements are separately identified and are not school-issued rules.
- The frozen pagination checker remains SHA-256 `41888d4aac8eb514850b627eca8d360dcf3c5e9a612f52f47269ca63d612fa00`.

## Repairs and validation

The formatter now supports source-bound, opt-in remedies for empty section-tail geometry and binding a single inline figure to its unique adjacent caption. It validates the combined page-fit before atomic write. For Lu, all 14 data-table header rows repeat; five conservative table-tail groups are bound, while nine overlarge groups remain split. Fourteen of 17 figure pairs passed strict automatic applicability; three remain for review (the E-R and login image chains contain unbounded empty paragraphs, and one caption has proofing markers). No image bytes, research text, table cells, or headings changed. Two existing blank section-tail paragraphs use 20-twip exact line spacing; the section itself remains.

The independent RED-capable PDF signal reproduced the V3 Lu blank physical page 24 and Figure 4.5 split across pages 33–34. Single-property native probes isolated each cause. The V4 native output has 57 pages; both targeted symptoms pass, and the strict per-page empty-body census flags no empty page. The independent TOC checker confirms 61/61 entries on each Qin route and 51/51 on Lu in-place; 173 rows total across generated routes.

Both Qin routes and Lu in-place passed content preservation, role-plan, native pagination and machine rendering. Embedded media SHA inventories remained unchanged. Lu template assembly remains unsupported because the source contains a direct body `bookmarkEnd`; this route is not counted as a pass. Whole-page independent AI review of the final Lu PDF covers all 57 pages: 31 changed pages freshly viewed, 26 byte-identical pages inherited from bound V2 reviews. The existing tiny Figure 3.1 source image remains a review limitation. Qin pages are byte-identical to the fully reviewed V2 pages and those observations are rebound to the V4 candidates. All human final approvals remain pending.

## Evidence and limits

Exact outputs, tests, independent review, page hashes, the native TOC row proofs and source lineage are sealed in `output/layout-closure-20261116/final-provenance.json`. Affected Go packages passed 520 top-level tests and 716 nested test cases with 37 skips; vet passed. Overlapping counts are not added to the earlier full-suite results. An independent code review found no remaining actionable issues in the scoped code change.

This is an engineering pilot on a converted Qin document and a development-reference Lu paper, not an independent representative production corpus. The school template current official version is unverified, Lu assembly is unsupported, three figure scopes and nine table-tail groups remain outside automatic fixes, source image quality remains limited, and human final review is pending. Production accuracy and its confidence interval therefore remain null; no 95% or 99% claim is made.
