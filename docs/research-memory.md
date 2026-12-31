# Keep a research draft locally

Use a separate folder for each experiment. Review the file list before importing.
Only import files you intend to keep in this account's private catalog.

```sh
mkdir example && cd example
printf '1 + 3 + 5 = 9\n' > arithmetic.txt
cat > finding.json <<'JSON'
{
  "version": 1,
  "kind": "observation",
  "claim": "The first three positive odd numbers sum to nine.",
  "conditions": "Three terms only",
  "method": "Direct addition",
  "tags": ["squares"],
  "evidence": ["arithmetic.txt"],
  "license": "CC0",
  "split": "research"
}
JSON
id=$(oas memory add finding.json)
oas memory search squares
oas memory verify "$id"
```

Add copies the evidence and prints an ID derived from its hashes and the parsed draft.
The catalog lives under `$OAS_HOME/memory` (default `~/.openagentswarm/memory`).
Reimporting the same draft and bytes gives the same ID. A changed claim or changed
evidence gives a different ID. The empty source object denotes a local draft.

Use a UTF-8 JSON file up to 32 KiB with the fields above. Include one to sixteen
nonempty regular files in the same directory, each up to 8 MiB. Symlinks and files that refer
to the draft itself are rejected.
Choose observation, lemma, method, hypothesis, counterexample, negative, question or
verifier for the kind. Split labels (research, train, holdout) describe intended use.
All splits appear in local search. No automatic training or publication occurs.

To build on earlier work, add `"depends_on": ["<full ID>"]` with up to 32 earlier IDs.
To dispute or replace a draft, set `contradicts` or `supersedes` to one earlier ID.
Search matches all terms across the ID, kind, claim, conditions, method and tags.
It also returns direct objections and replacements even when they use different words.
Search without terms lists all drafts in ID order.

Verify checks saved bytes for that ID and its transitive premises. It exits silently on
success. It does not run the evidence, determine truth, or check for newer objections.
Search the ID before reuse. Anyone with filesystem access can read or change the catalog.
Keep a separate backup of the original IDs and inputs.
