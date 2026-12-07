# Case and accents

Status: proposed rules. The owner decisions at the end are not settled. The same file is kept in
union-county-records and ucrecords-go, so both repositories follow the same rules.

"Case" means upper and lower case. "Accents" means diacritics such as é, ñ and ü. "Folded" means
lower case with the accents removed: "Comité" folds to "comite".

## The rules

1. **Keyword search folds case and accents.** The full-text index uses the `unicode61` tokenizer,
   which removes diacritics and folds case by default. Keep that. Never set `remove_diacritics` to
   0 for the page or chunk index.

2. **Address removal ignores case and accents.** A street address is removed whatever its case
   ("123 LOCUST STREET", "123 locust street") and whatever its letters ("12 Sénéchal Avenue"). This
   is a privacy rule (Daniel's Law), so it has the highest priority of these rules.

3. **Names and ids typed by a user match folded.** A government, a document kind, a mode, a format
   or a model name that a user types matches case- and accent-insensitively. The input is resolved
   to the stored value before anything is filtered. An input that names nothing is an error that
   lists the known values. An input that names more than one value is an error too.

4. **Keys made from names are made from folded text.** A meeting key, a slug or any other stored
   key built from a name uses the folded form, so "Bórough Council" and "Borough Council" give one
   key. Changing a key that already exists needs a backfill, with a dry run first.

5. **Source ids are lowercase ASCII slugs.** A government id (its `slug` in the `governments` table) is lowercase ASCII with hyphens.
   Two ids that fold to the same text are an error when the registry loads.

6. **Classification of text ignores case.** Deciding a document's kind, its meeting type or a date
   from its title or its link text matches case-insensitively.

7. **Stored text is not folded.** A passage, a title or a citation keeps the casing and accents of
   its source. Folding is for matching, never for output.

8. **Two implementations agree, or the difference is written down.** When the Go tool matches more
   loosely than the Python tool, the difference is recorded in the README and in the parity check.
   The parity check includes upper-case and accented inputs.

## Evidence (checked 2026-12-05)

- **Address removal misses three forms.** The pattern in `src/ucrecords/scrub.py` (`ADDRESS_RE`) is
  case-sensitive, and its street name must start with a capital. These were not removed:
  - `123 LOCUST STREET asked`
  - `123 locust street asked`
  - `45 MAIN ST, Apt 2 spoke`
  - `12 Sénéchal Avenue spoke` (the accented name)
- **Meeting keys split on accents.** `_slug` in `src/ucrecords/meetings.py` drops any character
  that is not ASCII. "Comité de Parques" becomes `comit-de-parques`, and "Bórough Council" becomes
  `b-rough-council`, which is not the key of "Borough Council".
- **Government ids are exact in the Python tool.** `_select` in `src/ucrecords/cli.py` rejects any
  id that does not match exactly. `ucrecords ask -g CRANFORD` returns no passages without an error.
- **The Go tool folds `--government`** (ucrecords-go, government folding). It resolves the value to
  the stored id, so the two tools differ on this input until the Python side is decided.
- **Kind detection in PDFs ignores case**: `labelled_pdfs.py` uses `re.I`. Keep it that way.
- **Keyword search already folds.** A check with the same tokenizer finds "senechal", "SÉNÉCHAL" and
  "Sénéchal" in one passage.

## How to implement

- **Python.** Fold with `unicodedata.normalize("NFKD", s)`, drop the combining marks (category
  `Mn`), then lower-case. Patterns use `re.IGNORECASE`. A letter class must be Unicode-aware:
  `[^\W\d_]` matches any letter, where `[A-Za-z]` does not.
- **Go.** `store.Fold` (NFD, drop marks, lower case, using `golang.org/x/text`) and
  `store.ResolveGovernment`. A new user-typed value uses the same helpers, and does not add a new
  matching function.

## Tests required

- **An address corpus.** Each form in the evidence list, plus a few real addresses with accented
  street names. Every one must be removed. The test fails on any leak.
- **A slug corpus.** Bodies that differ only by case or accent give one key.
- **A filter corpus.** For each user-typed value: the plain form, an upper-case form, an accented
  form, an unknown value and an ambiguous value.
- **Parity.** Go and Python give the same result for each input the two accept.

## Owner decisions

1. **Python ids and filters.** Should `ucrecords collect -g` and `ucrecords ask -g` fold like the Go
   tool, or stay exact and let the Go tool be the looser one?
2. **Meeting keys.** Fold accents now and backfill the existing keys with the backfill script, or
   fold only in new builds? Folding now changes keys that the published database already has.
3. **Model names.** Are Ollama model names case-sensitive? If they are, `--model` stays exact.
4. **Kinds, modes and formats.** Fold them everywhere (recommended), or keep them exact?
5. **Address removal.** Fix the pattern in place (recommended, with the corpus above), and keep the
   review pass for free-text addresses as a separate phase?
