# Synthetic cognition evaluation (v1)

This is an offline, non-security evaluation, separate from the ChainArtex audit runtime. It uses eight benign synthetic cases (two each for context selection, critique, planning and resource constraints). It neither accesses audit data nor dispatches any actions or tools. The CLI scores operator-supplied responses and performs paired comparisons.

## Protocol

1. Export only the public case JSON using `go run ./benchmarks/cognition cases` on an authorized evaluation runner.
2. Give the same public JSON and the same response schema to each model/condition. Do not provide the source tree, answer key, prior responses, or feedback to the evaluated model.
3. Collect complete submissions separately, with model/version/configuration/seed recorded externally. The schema is `{"label":"condition-name","answers":[{"id":"case-id","decision":"option-id","evidence":["evidence-id"]}]}`. Ask for the decision and the complete set of decisive evidence identifiers only, without private reasoning.
4. Use `go run ./benchmarks/cognition score ANSWERS.json` or `go run ./benchmarks/cognition compare BEFORE.json AFTER.json` in the runner. Missing cases are failures in scoring; comparison refuses incomplete submissions.

A case passes only with the keyed decision and exact evidence set. The report separates decisions from evidence and lists gains and regressions, including when total scores tie. This is intentionally a strict, small diagnostic; some plausible evidence selections may be penalized. The answer key lives in the source and is not a hidden holdout. Do not use this corpus alone to claim model generalization, operational autonomy or improvement in security investigations. Add independently authored unseen benign tasks and multiple runs for a meaningful comparison.

CI runs only deterministic scorer controls (including answer-key controls, not model outputs). No model inference, external API, credentials, network access or executor integration is implemented. No benchmark score for a real model has been recorded.
