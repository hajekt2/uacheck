# Syntax/source JSON: objects-1

`uacheck structure FILE.pdf` emits `objects-1`.
Raw structure, navigation and content syntax is included. Explicit content
identity joins do not select an effective accessibility role, language,
structure ownership or finding.

The envelope has `schema_version`, a required `notice` string saying that this is
syntax and not a check, with no results and no verdict, `sha256` of the exact input
bytes and `document`. Its document contains:

- `catalog_ref`, `info_ref`, `encrypt_ref`: parser-selected references or null.
- `pages`: bounded syntactic page order with zero-based index and object reference.
- `objects`: xref entries ordered by object number, including generation, offset,
  free state, object-stream number and object-stream slot. Unknown positions are null.
- `provenance.replacements`: replaced-token object/version, slot path, kind and
  whether the parser consulted the trailer entry.
- `provenance.saturated` and `saturated_trailer_keys`: sources whose detailed
  replacement records exceeded the bounded log.
- `provenance.revision_lineage_known`: false for ordinary syntax reads; a
  certified content request can make it true. Selected source identity is not
  complete recovery, effective-trailer or revision lineage.
  `revision_lineage_reason` is `no_repair_not_requested` for ordinary syntax reads.
- `facts.xref_kind`: `classic`, `stream` or `hybrid`, as observed by the reader.
- `facts.xref_sections_seen`: sections reached through actual xref offsets.
- `facts.revisions_seen`: primary xref revisions reached, or null when the walk
  is incomplete or linearization evidence is inconsistent. A consistent Annex F
  first-page/main pair counts as one revision. Appended linearized inputs leave
  the count null, even when the offset walk completes.
- `facts.xref_chain_complete`: whether the bounded offset walk completed. This
  does not prove revision lineage.
- `facts.revision_chain_physically_verified`: an independent, owned physical
  proof of the followed sections and every declared in-use entry. False includes
  `revision_chain_reason`. This fact does not certify absence of parser repair.
- `facts.revisions`: newest-first revisions, each with `physically_verified` and
  ordered `sections`. Each section has an exact `offset`, `kind` and `trailer`.
  Trailer facts retain typed `size`, `root`, `info`, `encrypt`, `prev`, `xref_stm`,
  and ID presence/string lengths. They never expose ID bytes. A hybrid supplement
  follows its primary table within the same revision. A supported linearized
  first-page/main pair shares one revision. Failed walks retain observed partial
  records with false verification flags; do not treat their count as complete.
- `facts.object_streams_used`: a parser observation. `facts.linearized` records
  the parser observation or a physical first-object linearization dictionary.
- `facts.linearization`, when a parameter dictionary is observed: `consistent`,
  `dictionary_ref`, `dictionary_offset`, copied `dictionary`, `original_length`,
  `first_page_xref_offset`, `main_xref_offset`, `main_entry_offset` (`/T`),
  `first_page_end` (`/E`), and `hints` with `offset`, `length` and `present`.
  `layout_parameters` maps `H`, `E`, `O`, `N` and `P` to `present`, raw `value`
  and shallow `plausible` observations. `value` is omitted for absent parameters.
  These fields are diagnostic only and never determine `consistent`. A plausible
  `/E` means an object boundary, not the verified end of the first-page section.
  A hint's `present` means a physical non-xref stream with a covering extent,
  not verified hint role, membership or payload correctness.
  Inconsistent records include a specific `reason` and only evidence reached
  before refusal; remaining numeric fields are zero. Reasons identify invalid
  dictionary, length, first/main xref, main entry or physical layout. A supported
  single revision needs exact `/L`, two primary sections with first-page/main
  linkage, no `/Prev` beyond main, and exact physical section offsets. Hybrid
  supplements remain part of their owning section. Unrelated sections refuse.
  Classic `/T` names whitespace before entry zero; stream `/T` names the exact
  main object header. `/H`, `/E` and page-layout parameters are not gates.
  `consistent` establishes the supported single-revision identity only, not
  Annex F conformance. `linearized` also records a retained
  parameter dictionary after appended updates, whose revision count stays null.
- `facts.encryption`: `state` is `unencrypted` or `decrypted_empty_password`.
  Decrypted documents also carry `handler: Standard`. Plaintext remains in memory.
  The decrypted state records parser success with empty supplied user and owner
  credentials. It does not certify empty-user authentication. The separate
  `security` record, described below, supplies the owned credential test.
  The reader follows an encryption dictionary only through a reference. ISO 32000-1
  also allows one written directly in the trailer. Such a file is not read: the
  error is `encryption_not_followed`. When no reference was followed and the
  cross-reference data does not match the file exactly, the reader may not know all
  trailers. It then refuses the file as soon as the name `Encrypt` with anything but
  `null` after it stands anywhere in it, also in a string. So a good file with bytes
  after its end and that name in it is refused. A damaged file that has lost the name
  is read as not encrypted.
- `facts.recovery`: parser `repair_offset`, `discard_records`, `saturated_sources`
  and `saturated_trailer_keys` counts. `no_repair_read_verified` remains false unless certification is explicitly requested; zero
  records do not prove that the parser made no repairs. Detailed observed
  records remain in `provenance`. `reason` is `no_repair_not_requested` for ordinary syntax reads.

These additive fields follow [ADR 0006](adr/0006-standard-pdf-syntax-is-platform.md).
The `objects-1` envelope is unchanged.

## Structure and navigation syntax

`document.structure` is additive under
ISO 32000-1 sections 14.7 and 14.8. Only
`ReadStructure` and the explicit `StructureSyntax` accessor perform this walk.
Normal `Read` retains its existing path. Resource stops retain partial syntax observations,
not validation outcomes.

The record contains:

- `catalog` and `root`: verified Catalog and StructTreeRoot source slots.
- `root_fields`: Type, K, ParentTree, ParentTreeNextKey and IDTree syntax.
- `nodes`: unique visited structure dictionaries and every MCID integer
  occurrence in preorder. Direct and indirect integers are content references;
  repeating one indirect integer retains each occurrence without `shared_node`.
  `kind` is `element`, `mcid`, `mcr`, `objr`, or an unexpected `dictionary`.
  An omitted Type is an element candidate in its K context. No S name is
  classified as a standard accessibility role. Fields retain Type, S, K, P,
  Pg, A, C, R, ID, Lang, Alt, ActualText, E, MCID, Stm, StmOwn and Obj.
  S retains the stored type name bytes, not a category or resolved role.
  R is a typed integer source slot, without a default or revision selection.
- `edges`: every visited K slot in order, including arrays, nulls, invalid
  children and repeated references. Each node's `children` lists its ordered
  child slot paths. Repeated container edges retain their slots while each
  container expands once. MCID scalar occurrences always remain in `nodes`.
  Direct dictionaries use their source slot path as identity.
- `role_map` and sorted `role_edges`: decoded key bytes, typed mapping slots
  and name-to-name targets. `terminal_candidate` means the target has no key
  in this RoleMap. Chains remain graph edges. A cycle produces a diagnostic;
  no role class, lookup depth, fallback or effective role is selected.
  `role_map_complete` reports whether every source key and immediate edge slot
  was copied, including a known absent or empty map. False means an absent
  edge cannot establish an unmapped source. True does not validate mapping
  values: their individual slots can still be malformed or unavailable.
  Later cycle checks or unrelated observations do not change this local fact.
- `class_map`: typed dictionary syntax. Element nodes additionally expose
  `attributes.direct` for A occurrences and `attributes.classes` for C occurrences.
  These are source facts, not effective attributes; no precedence, category,
  inheritance, revision selection or owner semantics are applied.
- `parent_tree_nodes`: number-tree dictionaries in traversal order with Nums,
  Kids, Limits and ordered child paths. Each node also retains its full input
  `slot`, including every verified alias hop and physical source, plus its final
  `source`. `parent_tree` retains each encountered key/value pair in order,
  including duplicate keys and an unmatched final key.
  Array values also expose individually verified `targets`; null positions stay
  null. This does not join content or annotations to structure elements.
- `parent_keys`: selected indirect dictionary/stream objects carrying
  StructParent or StructParents. Both keys have explicit typed states.
  The source object reference identifies their namespace; no association is inferred.
- `outlines`, `outline_root` and `outline_nodes`: source and preorder facts
  following First and then Next. Fields include First, Next, Last, Prev, Parent,
  Count, Title, Dest, A, Lang and SE. Count stays a signed integer; it does not
  determine traversal order. Title uses the standard text-string decoder.
- `destinations`: raw Catalog Dests, Names and OpenAction slots. Outline nodes
  additionally expose `destination`, `action_type` and `action_destination`
  when present. Named strings/names, explicit arrays and dictionary forms retain
  their exact syntax. Explicit arrays verify their reference operands. No named
  destination lookup, target correctness or action applicability is inferred.
- `diagnostics` and `complete`: observed graph problems and traversal limits.
  `text_string_invalid` is a value-level unknown that does not clear `complete`.

Each `attributes.direct` entry contains `path`, dictionary `slot`, `revision`,
`fields`, and `headers`. A dictionary is one occurrence. An A array retains
its dictionary order; an immediately following integer is recorded as that
occurrence's revision. No implicit zero is supplied. If the following source
cannot resolve, the revision remains unverified and that source also survives
as an unverified candidate item; the reader does not guess whether it is a
revision or another dictionary/name. Orphan integers, nested arrays and other
malformed items remain individual typed source slots.
Null and unavailable items also remain explicit. An absent A has no entries;
its absent source state remains in the node's fields. Partial traversal never
establishes absence from an empty or shortened occurrence list.

Each `attributes.classes` entry contains `path`, typed class `name`, `revision`,
`mapping`, and `attributes`. C names and optional following integer revisions
retain source order, including repeated class references and malformed items.
A name performs only a byte-exact lookup in the declared ClassMap dictionary.
`mapping` preserves the selected entry's source slot. A missing class or absent
ClassMap is absent; a null, wrong-type or unavailable ClassMap leaves the lookup
unverified. Mapped dictionaries and arrays of dictionaries use the same attribute
record. ClassMap array integers are malformed dictionary slots, not revisions.
The class revision and the attribute revision are separate facts. Mapping paths
use hex-encoded class name bytes; direct paths identify the element's A slot.
Every followed indirect source retains reference hops and physical provenance.

Attribute `fields` retains every dictionary key. O and Scope expect names;
Headers expects an array. All other owner-specific values remain unclassified
syntax. The common slots are explicit even when absent. `headers` retains each
Headers member as a typed string slot, including null, wrong-type and unavailable
members. ID, header strings and Scope names retain byte-exact values without
text decoding, normalization, role lookup, enum conversion or numeric coercion.
Empty byte strings stay distinct from absent values. Attribute extraction and
class lookup spend the existing graph work, depth and cumulative copy budgets.
These fields describe standard syntax
([ADR 0006](adr/0006-standard-pdf-syntax-is-platform.md)), not an accessibility
rule. They add no validation.

Every source slot has `state`: `absent`, `null`, `present`, `wrong_type` or
`unverified`. `form` is `direct` or `reference` when syntax was available.
Each followed reference hop retains its exact number/generation, `verified`
physical identity and selected `source` offset or object-stream/slot location.
An unreadable dictionary can retain verified physical identity while its slot
remains unverified. Identity never certifies complete revision lineage.

`value.kind` identifies preserved syntax. Integers use exact signed 64-bit JSON
values; reals and booleans retain their types. `name_bytes`, string `bytes` and
dictionary entry `name_bytes` use base64 so non-UTF-8 PDF names remain lossless.
Empty values are identified by kind even when their empty payload is omitted.
Dictionary entries sort by decoded bytes; array order is unchanged. Name escapes
are decoded once. Generic values retain nested references as unexpanded syntax;
only followed source-slot `references` carry physical identity certificates.
Container links such as P, Pg, K and outline links use compact dictionary values.
Their fields are represented by the corresponding graph nodes, not recursively
copied into every referring slot.

Declared text fields add `text` with encoding, decoded text and language escapes.
Invalid text retains its bytes, omits decoded text, adds `text_error`, and emits
`text_string_invalid`. That failure is a value-level unknown for the slot alone:
`complete` stays true for the walk, and every consumer that reads the slot must
treat the unknown as unknown instead of an empty or decoded value. Uncompressed encrypted strings use identity-checked
decrypted parser values paired with physical source slots. Compressed strings
use their already decrypted object-stream bytes. Ciphertext is never decoded as
a text string. These are syntax mechanisms, not normalization.

Diagnostics include `cycle`, `reference_cycle`, `shared_node`,
`parent_mismatch`, `parent_identity_unavailable`, `dangling_reference`,
`reference_identity_unverified`, `source_syntax_invalid`,
`source_syntax_unavailable`, `catalog_identity_unavailable`, `duplicate_keys`,
`wrong_type`, `unexpected_child_type`, `role_map_cycle`,
`string_decryption_unavailable`, `text_string_invalid`, `outline_prev_mismatch`,
`outline_last_mismatch`, `number_tree_odd_nums`, `number_tree_duplicate_key`,
`number_tree_key_order`, `number_tree_limits_type`, `depth_limit`, `node_limit`,
`work_limit` and `byte_limit`. They carry source paths and references where
available. No graph is repaired. An unavailable parent identity is not reported
as a proved mismatch. This list describes syntax observations, not findings
or full standard conformance.

The default graph ceilings are depth 64, 10,000 visited nodes across structure,
outline and number-tree graphs, and 800,000 shared work units: eight times the
loading work budget. For scale, a flat tree of 3,500 children spends about 137,000
units and one of 7,000 children about 273,000. MCID nodes and referenced K arrays count
toward the node limit. Physical parsing, syntax copying,
source enumeration and graph edges spend the work budget. The reader's object
and byte limits also apply. Copied scalar bytes share one cumulative byte ceiling,
64 MiB by default, including repeated uses of a cached attribute dictionary.
This prevents shared large strings from multiplying memory without spending a
byte budget. `StructureSyntaxWithLimits` accepts explicit depth and node
ceilings within the loading budgets and work up to eight times the loading work
budget. These limits are platform policy.

## Content syntax and linkage

`document.content` is additive and follows ISO 32000-1 sections 7.8, 8, 9 and
14.6. `ReadStructure`
performs both observations. Normal `Read` keeps its own path and observes no
content; the checks observe it through `ContentSyntax`, so their observations
complete where the reader used to stop. `ContentSyntax(ctx, structure)`
explicitly observes content in an existing document; the supplied structure must
be that document's own snapshot. Nil requests a separate bounded structure
observation. The default observation is shared across consumers of this unchanged
input: a repeated call with the same structure returns the same snapshot, and the
NoRepair certificate releases it. `ContentSyntaxWithoutTrace` observes the same facts without the
operator trace, and `ContentSyntaxWithTrace` retains the typed trace.

- `contexts` retains page order and each invoked Form's occurrence path, page
  reference, Form reference, invocation position, resources and StructParents
  slot. Repeated Form invocations remain distinct. Uninvoked XObjects,
  annotation appearances, patterns and Type 3 glyph procedures are not walked.
- `streams` lists source slots with physical identities, concatenation offsets
  and decoded lengths. Page Contents arrays form one logical input in order.
  Each segment ends a lexical token. Operands, containers between tokens,
  marked sequences and text objects retain their state across segments. Split
  words, literal/hex strings, dictionary delimiters and inline-image data stop
  observation, and so does a brace that stands in no string, comment or inline-image
  data. Forms have their own local stacks. Marked and text pairs must
  nest correctly relative to each other; crossings emit `marked_text_crossing`.
  Text counts describe the local stream's marked context.
- `marked` retains BMC/BDC spans in opening order, decoded tag bytes, immediate
  parent index, property source/name and preserved property values. A null MCID
  entry behaves as absent and does not stop observation. Its `mcid_source` state
  remains `null`, including verified indirect nulls. `mcid_source`
  retains its typed slot; `mcid` is an exact nonnegative integer when available.
  Artifact spans retain Type and Subtype source slots. An unclosed span has
  no `end`; malformed input stops the remaining context.
  Unescaped literal CR, LF and CRLF decode to LF, including in named properties.
  Escaped CRs, octal bytes, line continuations and hex-string bytes stay distinct.
- `text` records Tj, TJ, single-quote and double-quote operators with spans
  and the local marked-stack indices. `text_inside` and `text_outside` count
  operators, not characters, glyphs, words or visible text. Font syntax and code
  mappings are additive observations described below. No ordered text
  extraction, optional-content selection or rendering occurs.
- Every position names a decoded stream reference and zero-based byte offset.
  Its zero-based `segment` indexes `streams`, so repeated references to the
  same physical stream retain distinct page occurrences. An `invoked_at`
  position indexes the caller's streams. End positions are exclusive.
  A span crossing segments names its original
  start stream and actual end stream. Full physical provenance stays in
  `streams[].slot.references`.
  Spans start at the first operand and end after the closing/showing operator.
- `inline_images` counts safely skipped images. Unfiltered extents use image
  dimensions, component count, bit depth and row padding. ASCIIHex, ASCII85,
  RunLength and Flate outer filters use their own end markers. Unsupported
  extents, including inline DCT, LZW and CCITT, stop observation. The reader
  never searches image bytes for EI. It does not validate image samples.
- `links` records marked occurrences and unmatched structure/ParentTree
  occurrences in both directions. `structure_paths` joins integer K values
  or MCR dictionaries through explicit or containing-element Pg and optional
  Stm identities. Pg fallback stops at the containing structure element.
  A Form match must also have the MCR's declared page identity. Stm does not
  replace Pg. An unavailable page/stream identity emits
  `structure_context_unavailable` and makes negative joins inconclusive.
  `parent_tree_paths` joins the owner's StructParents key and
  the MCID array index. References retain every matching syntax path; no
  preferred association or accessible occurrence is selected.
- `diagnostics` retains source paths and decoded positions where available.
  Codes include malformed/unbalanced marked and text objects, unsupported
  operators or images, invalid resources/stream identity, Form cycles,
  `duplicate_mcid`, `duplicate_struct_parents_context`, `mcid_unreferenced`,
  `parent_tree_entry_missing`, `parent_tree_structure_mismatch`,
  `structure_mcid_unobserved` and `parent_tree_mcid_unobserved`.
  Repeated numbers in distinct page/Form namespaces are legitimate. Repeating
  a page segment defines its MCIDs again and emits `duplicate_mcid`. Repeating
  the same physical Form sequence at another invocation is not a duplicate
  definition. Reusing a ParentTree key across owners is explicitly ambiguous.
- `parsed` means every selected content context finished without a source,
  parser or resource stop. `complete` additionally requires no linkage or
  other diagnostic. Each context's `complete` describes its local parsing.
  `links[].conclusive` requires complete content and structure observations
  and an unambiguous owner key. Partial snapshots retain positive matches but
  never use missing matches to establish absence. Neither flag certifies PDF
  conformance or accessibility.

Page resource dictionaries use normal page-tree inheritance. A legacy Form
without Resources uses that page dictionary, including when invoked by another
Form with its own resources. Explicit Form dictionaries do not fall back for
missing names. Null entries use the same standard rules as absent entries.

The default content budget is 30 seconds, depth 64, 10,000 retained events,
100,000 shared work units and 64 MiB cumulative decoded input, including
repeated Form invocations and inspected inline Flate output. Property scalar
copies separately share the reader's cumulative 64 MiB ceiling. Events include
contexts, stream slots, marked spans, text spans and linkage work. The lexer
charges its input per KiB and each array/dictionary charges once where it opens,
so token density does not spend the shared work budget; nesting increases always
check depth. The values held for the current operator are bounded by the same
shared work ceiling, so a stream of tiny tokens cannot hold an unbounded operand
list. The trace and untraced projection variants keep the loading work budget as
their event ceiling instead of the 10,000 retained-event ceiling, so a document
with more events is not cut off there; the trace charges one event per operator.
Hex strings ignore PDF whitespace and pad an odd final nibble with zero, as
required by PDF string syntax. The
`ContentSyntaxWithLimits` API can only narrow the loading ceilings. Resource
stops retain partial observations. Cancellation returns an error.

`ContentStreamBytes` uses the existing reader's identity, filter and crypt
checks, verifies the preserved physical Length/endstream/endobj extent, and
applies the reader's stream/decode ceiling. External streams refuse. The
preexisting `SyntaxStreamBytes` contract is unchanged. Stream comparisons
against the pinned parser check decoding, not independent operator parsing.

Any diagnostic sets `complete:false`. A resource stop retains observed facts and
marks unavailable slots unverified. Counts in a partial snapshot are lower bounds;
an unvisited object or subtree cannot establish absence. Cancellation/deadline
returns an error and the CLI publishes no successful snapshot. Parser failures
and worker output limits also retain their existing command-level refusals.
`complete:true` means the selected observation finished without diagnostics.
It does not certify PDF conformance, recovery, revision lineage or accessibility.

## Font syntax and used codes

`document.content.fonts` follows ISO 32000-1 section 9.
It has independent `complete`, `resources`, `pages` and `diagnostics` fields.
Font problems do not change the existing content `parsed`/`complete` flags or
link conclusiveness. A content stop does make font usage incomplete.

Each context retains its typed `font_resources` slot and sorted `fonts` bindings.
A binding preserves decoded resource-name bytes, the complete source slot and
an index into `content.fonts.resources`. Page inheritance and legacy Form
resource rules are unchanged. All entries of a reached Font dictionary are
observed, including unused fonts. Uninvoked Forms and Type 3 procedures are
outside the content walk. Fonts reached only by an executed ExtGState Font
entry are also observed. Verified final font references are deduplicated within
one document; direct font dictionaries use their occurrence path as identity.

A resource retains Subtype, decoded BaseFont, FirstChar/LastChar/Widths states,
Encoding name/dictionary/stream, BaseEncoding and ordered Differences entries.
Differences retain code numbers and decoded glyph-name bytes without Unicode
interpretation. Descriptors retain Flags and FontFile/FontFile2/FontFile3 slots,
declared Length/Length1/Length2/Length3 and Subtype. Program bytes are not decoded
or exposed. `embedded` is `present` for a verified program-stream reference,
`absent` when the observed descriptor has none, or `unknown` when unavailable.
Type 3 uses `not_applicable` because its procedures are outside this program
model. No state proves that a program is valid or supplies any glyph.

Type 3 resources retain a nested `type3` object when the font subtype is
observed. Its `resources` slot records the font's `/Resources` dictionary,
`font_resources` records that dictionary's typed `/Font` slot, and `fonts`
retains ordered bindings for the nested names. Nested bindings use the same
document-local resource table as page and Form fonts, so an indirect alias
shares one resource index. Nested traversal consumes the font depth and work
budgets. Missing, null, wrong-type, duplicate and unverified slots remain
distinct; no Type 3 procedure stream is executed or interpreted.

Type0 descendants retain source slots, Subtype/BaseFont, CIDSystemInfo strings
and Supplement, CIDToGIDMap name/stream state and descriptor facts. No glyph ID
or outline is read from CIDToGIDMap. `standard_14` is true only for exact decoded
Standard 14 names in Type1 dictionaries. A subset prefix is not stripped. A
missing/unavailable BaseFont leaves this field omitted, not false.

Encoding CMaps and ToUnicode retain source slots and states. `parsed` includes
codespace ranges and mapping count. `identity` describes Identity-H/V encoding
only. `predefined` preserves another name without vendor data. `absent`, `null`,
`wrong_type` and `unverified` preserve source states. `unsupported`, `unavailable`
and `refused` retain diagnostics for inheritance, decoding or parser refusal.
No mappings from a refused CMap are exposed. The declarative parser accepts
literal metadata definitions, both standard CIDSystemInfo dictionary forms,
codespaces, bfchar/bfrange and encoding cidchar/cidrange. It does not execute
PostScript or usecmap. Source ranges are bounded; Unicode strings are lossless
UTF-16BE sequences, including surrogate pairs and ligatures. Incrementing
bfrange destinations must not overflow their final byte. ToUnicode bf ranges
expand consecutive numeric source codes, including carries across source-byte
boundaries. Destination arrays contain exactly `high - low + 1` strings.
Encoding CID ranges expand by byte rectangle, with the last byte changing
fastest. The mapping limit uses each range's cardinality before expansion.
Every generated code must belong to a codespace. Inverted numeric bf bounds,
inverted byte bounds in CID ranges or codespaces, and overlapping mappings refuse.
All codespaces must precede the first mapping block. Each admitted metadata
declaration has a checked type, including both CIDSystemInfo dictionary forms.
Present encoding-stream metadata also requires verified, correctly typed values.
Only UseCMap is pertinent in a ToUnicode stream dictionary, per ISO 32000-1.

Before any ToUnicode mapping is exposed, every simple-font codespace must be
one byte long. Type0 requires a known Encoding CMap. Each ToUnicode rectangle
must fit its encoding's same-width codespaces. Subsets and split rectangles are
supported. A bounded intersection-size check avoids enumerating whole
codespaces. Incompatible or unavailable font boundaries refuse the whole map
with `cmap_font_codespace_incompatible_or_unavailable`, zero mappings and no
exposed codespaces. This does not prevent observing the font's codes separately.

Each text-showing span retains `font` with state, selected resource index,
optional Tf name and font size. It also retains `rendering_mode` as a typed
integer `GraphSlot`. The mode starts at `0`; `Tr` updates it, and `q`/`Q` save
and restore it with the selected font. BT/ET do not reset it. A Form inherits
the caller's mode and keeps changes local to its invocation. A Form's own
resources control subsequent Tf lookups. The selected resource can therefore
belong to the caller's resource bindings. Rendering mode is a source syntax
fact only; it does not establish text visibility, glyph presence, extraction
order or accessibility.

`strings` preserves each showing string separately. In a TJ array, strings with no
number between them are joined into one. Numbers in TJ do not create codes. Each
string retains its byte length, `complete`, an optional stop reason and ordered codes. A code retains its byte
offset within that string, original bytes, an explicit Differences glyph name
when available, optional CID, optional Unicode
sequence and `mapping` of `to_unicode` or `none`. Simple fonts use one-byte
codes. Type0 uses its Encoding CMap's codespaces or two-byte Identity-H/V.
Other predefined encodings have unknown boundaries. Truncated/invalid codes
stop that string without guessing or joining the next string. Unicode mapping
presence says nothing about glyph presence, correct text or accessibility.

There is no fallback from glyph names or standard encodings to Unicode here.
Missing or refused ToUnicode mappings stay `none`, including Standard 14 fonts.
This limitation must not be interpreted as a font validation failure.

`pages` counts observed showing operators, code occurrences, mapped/unmapped
code occurrences and undecoded bytes across the page and its invoked Forms.
The mapped/unmapped denominator is decoded code occurrences, not distinct codes
or glyphs. Undecoded bytes are outside that denominator. Repeated invocations
count again. Partial observations give lower bounds; unvisited bytes cannot
be counted. Resource `used_codes`/`mapped_codes` use the same occurrence rule.
`usage_complete` requires complete content parsing and code observation.
An unresolved font on a nonempty showing string makes every resource's usage
incomplete because that string's font cannot be assigned safely.
`unicode_complete_for_used_codes` is omitted for unused or incompletely observed
fonts; otherwise it compares those two counts. A valid partial ToUnicode map
retains known mappings and `to_unicode_partial_for_used_codes`. A resource's
`complete` concerns dictionary/CMap syntax; the top font `complete` additionally
requires complete code observations. Neither requires that every code maps.

The font budget is separate from content parsing but shares its deadline and
configured ceilings: depth 64, 100,000 work units, 64 MiB copied scalar bytes
and 64 MiB cumulative decoded CMaps by default. Each CMap is at most 1 MiB,
65,536 expanded mappings and 256 codespace ranges. Definition blocks have at
most 100 rows. A CMap has its own work budget, so a large one does not use up
the budget of the text or of other fonts. All CMaps of one content read share a
total of 20 times the work ceiling; a map after that point is `unavailable` with
`cmap_total_work_limit`. A CMap nested deeper than the depth ceiling is `refused`
with `cmap_depth_limit`, and its own work limit is `cmap_work_limit`. Used-code retention stops at 65,536 occurrences per document.
Lower explicit content limits also narrow font work/depth/byte budgets.
Unsupported input keeps source facts and named diagnostics; cancellation
returns an error. These are platform policies, not validation rules.

## Physical and security observations

The physical proof parses classic records and xref-stream entries independently
of the selected parser table. It checks widths, indices, duplicates, sizes,
cycles and broken/supplemental links. A bounded physical file walk skips declared
stream payloads, so embedded header/xref text cannot supply an object boundary.
Every uncompressed entry must identify the exact matching physical header.
Compressed entries require an independently decoded object-stream prolog, slot,
member offset and bounded member extent. Historical entries use the table
effective at their revision; a later object-stream replacement cannot certify an
earlier membership. The final selected table must agree with the physical chain.

This is physical source proof, not full PDF conformance. Free-list synthesis
can leave all declared in-use entries physically correct. Unsupported source
layouts, unverified indirect stream lengths, unknown filters, unsupported
authentication and work/byte/depth limits leave explicit proof failures. General
physical stream walking resolves indirect lengths through identity-checked
selected references. Historical indirect lengths need an unchanged physical
length-object identity in every followed revision; other layouts remain
unverified. The existing offset-walk/revision and title decisions are
unchanged. Physical success alone sets neither
`recovery.no_repair_read_verified` nor `provenance.revision_lineage_known`.

An encrypted document's `facts.encryption.security` records:

- `source_verified` and a failure `source_reason`. The cross-reference chain must
  read through from `startxref`, and no trailer or cross-reference stream
  dictionary in it may repeat `Prev`, `XRefStm`, `Index`, `W`, `Size`, `Filter`,
  `DecodeParms` or `Length`, or repeat any key inside `DecodeParms`. The selected
  Encrypt reference must match a physical trailer. The newest entry of each referenced object must be the one
  the reader used, and must match its physical header or verified reader-v2
  membership. Checks of other objects in the chain do not change this answer.
  The observer parses original source dictionaries instead of normalized caches.
- Typed `filter`, `sub_filter`, `v`, `r`, `length`, `stm_f`, `str_f`, `eff` and
  `encrypt_metadata`. Each has `state` and a `value` only when its type is valid.
  States are `missing`, `null`, `present` and `unsupported`. Unverified source
  values remain unsupported. Optional nulls apply the standard absent default
  while retaining their physical source state.
- `p` contains the signed 32-bit value and the same bits as unsigned `bits`.
  Wrong types or out-of-range integers remain unsupported.
- `cf_state` and sorted `crypt_filters`, with each definition's name, state,
  method, byte length, optional Type and AuthEvent. These are syntax facts.
  An ignored CF entry named Identity remains visible here.
- `o`, `u`, `oe`, `ue`, `perms` retain presence/type and decoded byte length only.
  No password, key, hash, salt or security-string bytes enter this record.
- `authentication` is `user_empty_authenticated`, `owner_only`, `failed` or
  `unsupported`, with a reason where needed. ISO 32000-1 Algorithms 6/7 cover
  R2/R3/R4. ISO 32000-2 Algorithms 2.B/11/12 cover R6, with owned standard-library
  cryptography. User authentication runs first. R5 remains unsupported. These
  are observations on inputs that reached the observer, not new password access
  paths: the production parser may refuse before any document facts exist.
- `standard_parameters` has `validated` and the first failing `reason` in fixed
  order. It checks the supported R2/R3/R4/R6 version/key-length profiles, signed
  permissions/reserved bits, field types and security-string lengths, crypt
  methods/key lengths/selections and R6 Perms. The R6 block must bind the owned
  authenticated key to P, its reserved bytes, EncryptMetadata and its marker.
  For R4/R6, the Standard handler permits only Identity and StdCF. Identity is
  predefined, so its CF definition is ignored when certifying parameters.
  Other definitions must be named StdCF and use DocOpen authorization, including
  filters selected only for embedded files. Missing/null AuthEvent defaults to
  DocOpen. Non-Identity selections require a defined StdCF. Names are decoded
  before comparison and remain case sensitive. An unsupported definition name
  reports `crypt_filter_name_unsupported`; an unsupported selection reports
  `crypt_filter_selection_unsupported`; an undefined StdCF selection reports
  `crypt_filter_selection_missing`. See ISO 32000-1 section 7.6.3.1 and Table 20,
  and [ISO 32000-2 section 7.6.4.1](https://pdf-issues.pdfa.org/32000-2-2020/clause07.html#H7.6.4.1).
  Parameters and authentication are separate facts. Consistent legacy parameters
  do not imply successful authentication. Unsupported profiles produce false,
  not a negative accessibility verdict or a general standard-conformance verdict.

Internally, `Document.ObjectBytes` returns a bounded owned copy of the selected
physical object's syntax after exact generation/header or object-stream prolog
checks. Stream payloads remain opaque; only their dictionary prefix is exposed.
Unknown source identity returns `known=false`, not a missing-value verdict.

Both `check` and `structure` use the same syntax reader. Parser replacement
provenance remains available without assigning it an accessibility severity.

The existing safe opener, worker watchdog, output buffering and reader limits
remain. A refusal, cancellation, parser limit or output overflow publishes no
successful partial snapshot. A final stdout write can still fail after a prefix;
there is no stalled-consumer deadline or OS RSS bound.
Success means a syntax snapshot was produced, not that a PDF is accessible. The
`notice` field states this in the output itself.

## No-repair certificate facts

[ADR 0008](adr/0008-no-repair-certificate.md) adds
`recovery.no_repair_read_attempted`, `no_repair_read_verified`, an optional
`no_repair_refusal` with numeric `site`, `object`, `offset`, and `normalizations`.
The normalization object retains `free_list_head_synthesized`,
`free_list_head_generation_fixed`, `xref_size_lowered`, `xref_size_declared`
and `xref_size_effective`. Only successful certification supplies these facts.
`revision_lineage_known` also requires the physical chain proof.

Plain `structure` does not request certification and keeps both proof
flags false with `no_repair_not_requested`. Explicit platform consumers can call
`VerifyNoRepair`; a rule calls it only when it needs the proof. Refusals use `physical_proof_required`,
`discard_or_recovery_observed`, `no_repair_refused`, `no_repair_read_failed` or
`no_repair_time_limit`, when the proof used up its own time budget.
The physical failure's specific reason remains in `revision_chain_reason`.

## Annotation and destination syntax, navigation-2

`document.navigation` is additive under `objects-1`, as earlier structure,
content and font extensions were. Its own `schema` is the string `navigation-2`.
All fields below are required unless marked optional. Arrays are ordered and
zero-based. `GraphSlot`, `GraphValue`, `GraphNode`, `GraphReference`, `Ref` and
`GraphDiagnostic` have their previously documented types. Byte arrays encode
as base64 strings. No dictionary lookup, geometry or action default is supplied.

| Navigation field | Exact JSON type and meaning |
| --- | --- |
| `schema` | string, exactly `navigation-2` |
| `complete` | boolean, navigation graph traversal completed without navigation diagnostics; independent of input structure/content completeness and full-source closure |
| `joins_complete` | boolean, additionally requires complete input structure/content observations, conclusive joins and no join-context diagnostic |
| `source_context_complete` | boolean, full reachable source traversal and supported stream decoding completed without context diagnostics; independent of certification and joins |
| `complete_context` | boolean, requires `joins_complete`, `source_context_complete`, NoRepair certification, known revision lineage and complete structure, content and font observations |
| `no_repair_verified` | boolean, certificate state at observation time |
| `header_version` | string, three bytes after the initial `%PDF-`; empty with a diagnostic if unavailable; no Catalog Version override |
| `trailers` | GraphSlot array, physical trailer/xref dictionaries in existing observation order, including semantic ID bytes and all source keys |
| `context` | SourceObject array, selected references reachable from trailers and selected Catalog/Info, expanded once per object/generation |
| `annotations` | AnnotationFacts array, page Annots occurrences and dictionaries reached by OBJR; verified final references deduplicate; direct dictionaries retain occurrence identity |
| `objrs` | AnnotationJoin array, one per observed OBJR occurrence |
| `content_links` | AnnotationContentJoin array, one per existing content link occurrence, including unmatched occurrences |
| `catalog_dests`, `catalog_names` | GraphSlot, complete typed Catalog slots |
| `name_tree_root` | GraphSlot, Names/Dests; unverified when the containing Names dictionary is unavailable |
| `name_tree` | NavigationNameNode array, visited destination tree nodes, including unavailable children and repeated edges |
| `named` | NamedDestination array, all observed Catalog Dests entries and destination name-tree pairs |
| `destinations` | DestinationFacts array, explicit, named and dictionary-wrapper destination observations |
| `pages` | NavigationPage array, selected page order with identity and declared geometry sources |
| `diagnostics` | GraphDiagnostic array, navigation source, malformed syntax, ambiguity, unresolved target and navigation resource-stop markers |
| `join_diagnostics` | GraphDiagnostic array, unavailable/partial input structure/content observations or inconclusive individual joins |
| `context_diagnostics` | GraphDiagnostic array, full reachable source/stream failures and context resource-stop markers |

A SourceObject contains `path: string`, `slot: GraphSlot`,
`payload_state: string` and optional `payload: base64 string`.
Payload states are `not_stream`, `decoded` and `unavailable`. A decoded empty
payload omits `payload` but retains `decoded`. Dictionaries retain every key
in `slot.value.entries`, including binary names, nulls and reference edges.
Normal Parent cycles stop expansion after the first selected identity. All
reference hops remain in slots. A complete reachable graph is required before
an omitted key establishes absence. Historical trailer references resolve
against the selected table, not a reconstructed historical table.

A DictionarySlot contains `name_bytes: base64 string` and `slot: GraphSlot`.
An AnnotationFacts contains:

| Annotation field | Exact JSON type and meaning |
| --- | --- |
| `path` | string, first observed source occurrence |
| `slot` | GraphSlot, complete dictionary and reference chain; unavailable containers retain their state |
| `entries`, `action_entries` | DictionarySlot arrays, complete typed keys sorted by decoded byte name, respectively annotation and A dictionary |
| `fields`, `action_fields` | object mapping valid UTF-8 decoded key strings to GraphSlot; includes fixed missing keys as explicit absent slots when the container is available |
| `page_paths`, `parent_tree_paths` | string arrays, page Annots occurrences and ParentTree entries whose integer key equals StructParent, independently of OBJR presence; target dictionaries remain in `document.structure.parent_tree` |

Fixed annotation fields are Type/Subtype names, A dictionary, Dest
name/string/array, StructParent integer, Rect array and P dictionary. Fixed
action fields are S name and D name/string/array for GoTo, or unrestricted D
syntax for other action types. All other observed keys have
unrestricted retained syntax types. `entries` and `action_entries` are the
lossless key interface; binary names are omitted from the convenience maps.
Unknown or unavailable dictionaries have empty maps/entry arrays, not inferred
absent keys. A null A retains its annotation field state and has no action
entries. Rect numeric arrays have exactly four operands; malformed arrays have
a diagnostic and retain their original syntax. Only action S exactly GoTo
supplies a local destination observation. Other action keys remain typed facts.

An AnnotationJoin contains `path: string`, `owner_path: string`,
`object: GraphSlot`, optional `annotation: integer` and `conclusive: boolean`.
The annotation integer indexes `annotations`. `object` preserves the Obj slot,
including direct form, every reference hop and physical identity. `owner_path`
is the immediately containing observed structure element, or empty if unknown.
Missing, null, wrong-type and unresolved Obj values remain distinct source
states. Their joins are inconclusive.

An AnnotationContentJoin contains `content: integer`, `objr_paths: string[]`,
`annotations: integer[]` and `conclusive: boolean`. `content` indexes
`document.content.links`. K/MCID containing elements and ParentTree array targets
supply candidate ancestors; their matching OBJR owners supply all association
paths. Repeated OBJR occurrences remain separate. These associations do not
assert Link role or select ownership. ParentTree disagreement retains positive
candidates but makes negative conclusions unavailable through existing content
diagnostics. No annotation match on a partial observation establishes absence.
Any navigation diagnostic, navigation resource stop or incomplete join context
clears all join conclusiveness. Context-only failures do not invalidate
positive navigation joins. Missing or partial structure/content observations
keep `joins_complete:false`, even when the navigation graph is complete.
The NoRepair requirement is separately visible in `complete_context`.

A NavigationNameNode embeds every GraphNode field, with kind `name_tree`,
plus `entries: DictionarySlot[]`. Its slot retains complete source syntax.
Fields include typed Names/Kids/Limits arrays and any other observed key.
Children retain Kids order. Nodes retain null, wrong-type and unresolved slots;
fields on unavailable nodes remain empty. Malformed pairs, missing entries,
duplicate byte keys, local key-order errors and repeated nodes produce explicit
diagnostics. Limits retain syntax and type/shape observations; no repaired
limits or inferred lookup bounds are supplied. A NamedDestination contains
`path: string`, `namespace: string` (`name` or `string`), `key: GraphSlot` and
`destination: integer`, indexing destinations. Name and string namespaces are
separate. Every duplicate match survives; no first/last-wins policy is applied.

A DestinationFacts contains:

| Destination field | Exact JSON type and meaning |
| --- | --- |
| `path` | string, source slot |
| `slot` | GraphSlot, original destination syntax and provenance |
| `state` | string: source state `absent`, `null`, `wrong_type`, `unverified`, or `explicit`, `named`, `dictionary`, `malformed` |
| `mode` | GraphSlot, explicit array's destination mode name; unverified when not observed |
| `operands` | GraphSlot array, explicit numeric/null operands after page and mode |
| `target` | GraphSlot, explicit array's identity-checked first operand; unverified when not observed |
| `page` | optional integer, index into navigation pages for an explicit target |
| `matches` | integer array, indices into destinations for all named matches or dictionary D wrappers |
| `target_pages` | integer array, pages reached through explicit/matched targets; preserves ambiguity and repeated paths |

Destination array mode and arity follow XYZ, Fit, FitH, FitV, FitR, FitB,
FitBH and FitBV syntax. Operands retain null values; FitR requires numbers.
Wrong array arity, wrong operand types, unresolved page references and cycles
remain diagnostic facts. A named miss retains `state:named` and empty matches
with `named_destination_unresolved`; it is never an absent source slot.
A source reference that cannot resolve retains `state:unverified`, its reference
chain and identity diagnostics. A syntactically unreadable source also retains
unverified plus `source_syntax_invalid`. Neither becomes null or absence.
A named match exposes target identity and geometry through its target page
indices and the explicit target's verified slot. No action/Dest precedence,
view coordinate calculation, zoom default or destination correctness is inferred.

A NavigationPage contains `index: integer` (the document page index),
`slot: GraphSlot` and `geometry: GraphNode[]`. Geometry nodes have kind
`page_geometry`, and retain the page followed by each declared Parent dictionary.
Each node retains its own slot, reference and physical source identity.
Their fields are typed MediaBox/CropBox arrays, Rotate integer, UserUnit
integer/real and Parent dictionary, with physical source provenance. Each box
must have four numeric operands for a complete observation. Fields are declared
values at each source level. Consumers see absence, null and malformed values;
the snapshot supplies no inherited/default effective box, rotation or UserUnit.

The default navigation budget is 30 seconds, depth 64, 10,000 navigation node charges,
100,000 work units, 64 MiB cumulative copied syntax/payload bytes and 64 MiB
cumulative decoded payload bytes, bounded by the loading reader's limits.
`NavigationSyntaxWithLimits` can narrow depth and record limits; work is at most
eight times the loading node ceiling, matching the structure API contract.
Node limits charge pages, annotations/OBJRs, content joins, name-tree nodes,
name pairs, destinations and reached indirect context objects. Copy/work limits
also bound repeated source slots. Navigation is observed before full context.
Both phases share the original
work, node and byte budgets; no ceiling is raised. Limits emit
`navigation_resource_or_source_stop` or `context_resource_or_source_stop` in
the corresponding diagnostics array and retain lower-bound observations.
Cancellation/deadline returns an error without a successful snapshot.
A failed selected stream decode emits `context_stream_unavailable` even if its
dictionary and link facts remain usable. Filter support is the existing content
stream reader's bounded filter set; external streams refuse. Pixel decoding
for DCTDecode, JPXDecode, JBIG2Decode and CCITTFaxDecode is out of scope.
Their complete typed stream dictionaries remain visible, payloads remain
`unavailable`, and `source_context_complete` and `complete_context` remain false.
Such failures do not by themselves make navigation or joins partial.

Ordinary `structure` calls do not request NoRepair and therefore keep
`complete_context:false`. Explicit consumers call VerifyNoRepair first, then
request fresh structure/content/navigation snapshots. A successful certificate
clears previously published content/navigation alongside the structure cache.
The reader exposes actual semantic trailer ID bytes here to meet the complete
context contract; the earlier length-only `facts.revisions` contract is unchanged.

## Opt-in content sources and operator inventory

`uacheck structure --content-facts FILE.pdf` requests the ADR 0008 certificate
before extracting facts. A certificate refusal leaves an explicit partial
snapshot. It does not force a proof Boolean. `structure` without this flag,
`ReadStructure`, and ordinary checks retain their previous extraction path.
The `objects-1` envelope is unchanged. Requested snapshots add
`document.content_observation.schema = "content-observation-1"`,
`document.content.schema = "content-2"`, and the fields below. Unrequested
snapshots omit all these new fields. Successful certification
invalidates previously published content, navigation and source observations.

### Content observation types

Every field below is required unless explicitly marked optional. Arrays retain
source order except dictionary entries, which sort decoded key bytes, and
selected objects, which sort object numbers. Bytes use JSON base64 strings.
References are document-local `{object: integer, generation: integer}` values.

| Field | Exact JSON type and meaning |
| --- | --- |
| `schema` | string, exactly `content-observation-1` |
| `complete` | boolean, conjunction of `sources_complete`, `operators_complete`, `no_repair_verified`, and document revision-lineage proof |
| `sources_complete` | boolean, all selected nonfree object values and physically verified trailer dictionaries observed without source diagnostics or resource stops |
| `operators_complete` | boolean, all selected page/Form operator inventories completed without parse or traversal stops; independent of structure linkage and font coverage |
| `no_repair_verified` | boolean, actual `facts.recovery.no_repair_read_verified` at extraction time |
| `catalog_lang` | `GraphSlot`, expected PDF text string; retains absent, null, wrong type, text-decode failure and unverified source separately |
| `catalog_mark_info` | `GraphSlot`, expected dictionary; the full dictionary is also in the selected Catalog object's value |
| `info_title` | `GraphSlot`, expected PDF text string; unavailable or unsupported Info containers stay unverified; proven missing Info yields absent |
| `trailers` | array of `ContentTrailer`, in `facts.revisions[].sections[]` order |
| `objects` | array of `ContentSource`, covering every selected nonfree object, including unreachable objects, until a bounded stop |
| `diagnostics` | array of `{code: string, path: string, ref?: Ref}` |

`ContentTrailer` has required `offset: integer`, `kind: string` (`classic` or
`stream`), `selected: boolean`, `physically_verified: boolean`, `slot: GraphSlot`,
and `id: GraphSlot`. Optional `id_equal: boolean` exists only for a physically
verified direct array containing exactly two strings. `false` means unequal
bytes; omission means equality was not observed. `id.value.array[]` retains
both complete byte values, including empty and binary strings. Hexadecimal
strings ignore all six PDF whitespace bytes and pad an odd final digit with
a zero low nibble, as required by ISO 32000-1 7.3.4.3. Each section's
exact xref offset ties these values to its physical trailer. Only the terminal
`startxref` section has `selected: true`. An omitted ID remains absent; this
reader does not inherit an ID or choose a revision. Hybrid supplements
and older revisions retain their own dictionaries and IDs.

`ContentSource` has required `ref: Ref`, `source: ObjectSource`, `slot: GraphSlot`,
and `complete: boolean`. `source` uses the existing object number, nullable
generation and offset, free flag, nullable object-stream number and slot index.
`slot.references[]` verifies each resolution hop independently. `slot.value`
retains the full typed value, with reference edges unexpanded. Thus all Catalog,
Info, Pages/Page, Resources/Font, stream semantic, structure, number-tree and
unvisited selected dictionaries are present without a key allowlist. Embedded
direct dictionaries remain nested values. Stream records retain their semantic
dictionary, not decoded payload bytes. A selected reference target has its own
record, even when no Catalog edge reaches it.

The existing `GraphValue` union preserves `kind: string` and only the applicable
payload: `name_bytes: base64`, `bytes: base64`, `integer: integer`, `real: number`,
`boolean: boolean`, `ref: Ref`, `array: GraphValue[]`, or
`entries: {name_bytes: base64, value: GraphValue}[]`. Kinds are `name`, `string`,
`integer`, `real`, `boolean`, `null`, `reference`, `array`, `dictionary`, `stream`,
`invalid`, or `unverified`. Empty byte/array/entry payloads may be omitted;
the kind still identifies an empty value. Zero numeric and false Boolean payloads remain
explicit. `duplicate_keys: true`, when present, marks malformed decoded keys.
An `invalid` value retains a malformed source leaf. It differs from `unverified`,
which means the source could not be observed. A malformed descendant emits
`source_syntax_invalid` and clears its enclosing object's `complete` and the
inventory's `sources_complete`, including in unreachable objects and trailers.
Duplicates and malformed/unverified source values make the inventory partial.
Work, depth, node and byte exhaustion retain `content_source_resource_stop`
and partial flags, including when they interrupt trailer decoding or dictionary
keys. Exhaustion alone never emits `source_syntax_invalid`.
Do not infer key absence from a compact legacy slot, a partial source record,
or an incomplete object inventory. A wrong-type language value remains visible
in the full Catalog dictionary even when its typed slot reports `wrong_type`.

### Operator inventory types

Requested `document.content.operators_complete: boolean` captures operator
traversal completion before structure-link diagnostics. Every context adds
`operators: {complete: boolean, operators: ContentOperator[]}`. The context's
existing page/Form reference, invocation position, path, resources and stream
slots retain invocation and physical identity. Multiple uses of one Form have
separate contexts and inventories.

Each `ContentOperator` has required `operator: string`, `known: boolean`,
`operands: GraphValue[]`, `start: ContentPosition`, and `end: ContentPosition`.
The operator spelling is its class, for example `cm`, `Tf`, `Td`, `Tj`, `TJ`,
`BT`, or `ET`. Operands preserve integer versus real, decoded string bytes,
names, nested arrays and dictionaries. Empty operand lists are explicit `[]`.
`start` includes the first operand when present; `end` is exclusive. Positions
are `{stream: Ref, offset: integer, segment: integer}`, where segment indexes
that context's `streams`. Tokens cannot cross a physical content-stream segment.
Containers and operands can continue between segments at token boundaries.
Unknown compatibility-section operators retain their spelling, operands and
`known: false`. Unknown operators outside those sections stop the trace. A compatibility
operator with invalid UTF-8 stops with `operator_name_invalid`, preserving an
incomplete prefix instead of publishing a replacement spelling in JSON.

A `BI` record includes optional `inline_dictionary: GraphValue` and
`inline_data: base64` after successful inline-image parsing. These retain the
typed image dictionary and encoded payload; its end position includes the
`ID`/`EI` delimiters. No image decoding or rendering verdict is implied.
A malformed last operator can leave an incomplete prefix. Only a complete
inventory establishes that other operator classes were not observed.

Operator recording shares the existing cumulative content byte/work/event/depth
limits. Full-source extraction uses a separate bounded graph budget, defaulting
to depth 64, 10,000 selected objects and 100,000 work units, capped by reader
limits. Copies share the reader's 64 MiB byte ceiling. These are platform safety
limits, and not validation limits. Source stops emit `content_source_resource_stop`;
identity failures, malformed syntax and duplicate keys retain their own
source diagnostics. Content stops retain existing content diagnostics.
Cancellation returns an error, never a successful partial snapshot. CLI work
retains its process watchdog and output cap.
