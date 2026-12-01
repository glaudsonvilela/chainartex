# Synthetic cognition evaluation (v1)

This is an offline, non-security evaluation, separate from the ChainArtex audit runtime. It uses eight benign synthetic cases (two each for context selection, critique, planning and resource constraints). It neither accesses audit data nor dispatches any actions or tools. The CLI scores operator-supplied responses and performs paired comparisons.

## Protocol

1. Export only the public case JSON using `go run ./benchmarks/cognition cases` on an authorized evaluation runner.
2. Give the same public JSON and the same response schema to each model/condition. Do not provide the source tree, answer key, prior responses, or feedback to the evaluated model.
3. Collect complete submissions separately, with model/version/configuration/seed recorded externally. The schema is `{"label":"condition-name","answers":[{"id":"case-id","decision":"option-id","evidence":["evidence-id"]}]}`. Ask for the decision and the complete set of decisive evidence identifiers only, without private reasoning.
4. Use `go run ./benchmarks/cognition score ANSWERS.json` or `go run ./benchmarks/cognition compare BEFORE.json AFTER.json` in the runner. Missing cases are failures in scoring; comparison refuses incomplete submissions.

A case passes only with the keyed decision and exact evidence set. The report separates decisions from evidence and lists gains and regressions, including when total scores tie. This is intentionally a strict, small diagnostic; some plausible evidence selections may be penalized. The answer key lives in the source and is not a hidden holdout. Do not use this corpus alone to claim model generalization, operational autonomy or improvement in security investigations. Add independently authored unseen benign tasks and multiple runs for a meaningful comparison.

CI runs only deterministic scorer controls (including answer-key controls, not model outputs). No model inference, external API, credentials, network access or executor integration is implemented. No benchmark score for a real model has been recorded.

## Fictional community-center decision lab

Run `go run ./benchmarks/cognition booking-lab` only in the authorized CI runner. This is a separate deterministic demonstration, not an agent or an audit runtime feature. It compares a first-approved-notice reference against a revision-aware room recommendation for eight fictional bookings. Current contradictory notices, unknown availability, seating and spending limits can cause abstention; approved newer revisions supersede older records. Tests include order permutations, conflicting notices, hard resource limits and malformed input. No reservation or external operation is made.

The comparison is intentionally constructed to exercise the stated rule differences. The reference is not the existing ChainArtex planner or an LLM; any score difference is evidence only of correctness on this small fixture set. It is not a measure of general intelligence, audit performance, learned behavior or the resolution of the production cognitive bottleneck.

## Repeated paired model submissions

The `cohort RUNS.json` command summarizes 2–100 complete paired runs on the public benign corpus. Format:

```json
{
  "corpus": "synthetic-cognition-v1",
  "before_condition": "baseline-config",
  "after_condition": "candidate-config",
  "pairs": [
    {
      "id": "run-001",
      "before": {"label":"baseline-config","answers":[]},
      "after": {"label":"candidate-config","answers":[]}
    }
  ]
}
```

The example is a schema illustration, not a valid submission: include at least two unique pairs and all eight answers in each condition. Record model revision, settings, execution date and any available seed separately. Do not expose the answer key to the model. The report gives aggregate exact-evidence pass counts, per-skill gains and losses, and improved/regressed/tied pairs; it refuses incomplete or mislabeled comparisons. Repetitions on a public fixture are descriptive only, not independent unseen tasks. No capability or maturity verdict is inferred automatically, and CI tests use controlled answer-key submissions, not model results.

## Public-model CPU probe

The separate GitHub Actions job `benign-model-probe` runs the public 0.5B Qwen2.5 Instruct checkpoint at revision `7ae557604adf67be50417f59c2c2f167def9a775`. This model was chosen to fit a CPU runner without credentials, not because it represents the production model. Only public benign case text is provided, one case per generation. The same cases are evaluated in original and reversed evidence order with fixed greedy decoding. Invalid outputs are omitted from the submission and count as missing, not repaired with the answer key. Results, raw responses, observed output-token counts, latency and model metadata are retained in the CI artifact for seven days.

This probe measures a small model on a small public corpus, including sensitivity to evidence order. It does not measure the ChainArtex production model, generalization, learned behavior or autonomous audit performance. There is no production executor integration and no model output can dispatch any action. The previous statement that no inference had been implemented refers to the deterministic-only scorer before this separate probe.

## Descriptive evidence-order stability

The CI probe also runs `stability FIRST.json SECOND.json`. This report separates cases answered in both conditions from cases omitted in one or both, and separately counts option agreement, citation-set agreement and exact passes. Agreements are calculated only where both answers are present. The strict complete-pair requirements of the improvement comparison and cohort evaluator are unchanged. Stability is not accuracy, and a small public probe is not evidence of generalized model improvement.

## First observed public-model result

GitHub Actions run 46648842994 completed on commit 1b2c01b. The public 0.5B model returned one valid-format answer out of eight in original evidence order and zero out of eight in reversed order; zero accepted answers had a correct decision or exact evidence. Invalid answers were not scored semantically. This is a finding about this small model and interface, not a diagnosis of the production model.

The probe now records the first strict rejection category (empty response, invalid JSON, duplicate keys, wrong fields/types, invalid option or evidence identifiers, etc.) for each case and aggregates categories by condition. It also records whether the output token limit was reached. The acceptance criteria and scorer are unchanged; a limit flag alone is not proof of truncation. No answer is repaired or inferred from rejected content.
