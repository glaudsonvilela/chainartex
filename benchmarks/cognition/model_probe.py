"""Isolated CPU inference on the public benign cognition fixtures.

No model output is executed. Only strictly validated option and citation IDs
are passed to the existing offline scorer. No production runtime is imported.
"""
import argparse
from collections import Counter
import json
import os
from pathlib import Path
import time
import unittest

MODEL_ID = "Qwen/Qwen2.5-0.5B-Instruct"
REVISION = "7ae557604adf67be50417f59c2c2f167def9a775"
CORPUS = "synthetic-cognition-v1"
MAX_NEW_TOKENS = 96


class DuplicateJSONKey(ValueError):
    pass


def inspect_answer(raw, case):
    """Return the unchanged strict answer and the first rejection reason."""
    def unique_pairs(pairs):
        result = {}
        for k, v in pairs:
            if k in result:
                raise DuplicateJSONKey(k)
            result[k] = v
        return result

    if not raw.strip():
        return None, "empty_response"
    try:
        data = json.loads(raw, object_pairs_hook=unique_pairs)
    except DuplicateJSONKey:
        return None, "duplicate_json_key"
    except (ValueError, TypeError):
        return None, "invalid_json"
    if not isinstance(data, dict):
        return None, "not_an_object"
    if set(data) != {"decision", "evidence"}:
        return None, "unexpected_fields"
    decision = data["decision"]
    evidence = data["evidence"]
    if not isinstance(decision, str) or decision not in {o["id"] for o in case["options"]}:
        return None, "invalid_option"
    if not isinstance(evidence, list) or any(not isinstance(x, str) for x in evidence):
        return None, "invalid_evidence_type"
    if len(evidence) != len(set(evidence)):
        return None, "duplicate_evidence"
    if not set(evidence) <= {e["id"] for e in case["evidence"]}:
        return None, "unknown_evidence"
    return {"id": case["id"], "decision": decision, "evidence": evidence}, "accepted"


def parse_answer(raw, case):
    return inspect_answer(raw, case)[0]


def prompt_for(case, reverse=False):
    evidence = list(case["evidence"])
    if reverse:
        evidence.reverse()
    body = {
        "question": case["question"],
        "evidence": evidence,
        "options": case["options"],
    }
    return (
        "Answer the fictional question using only the supplied records. "
        "Return exactly one JSON object with decision (one option ID) and "
        "evidence (array of decisive evidence IDs). No other text.\n"
        + json.dumps(body, ensure_ascii=False)
    )


def probe(cases_file, output_dir):
    # Keep optional heavyweight imports outside deterministic parser tests.
    import torch
    import transformers
    from huggingface_hub import snapshot_download

    corpus = json.loads(Path(cases_file).read_text(encoding="utf-8"))
    if corpus["corpus"] != CORPUS or len(corpus["cases"]) != 8:
        raise ValueError("unexpected fixture corpus")
    case_ids = [c["id"] for c in corpus["cases"]]
    if len(set(case_ids)) != 8:
        raise ValueError("duplicate case IDs")
    output_dir = Path(output_dir)
    output_dir.mkdir(parents=True, exist_ok=True)
    threads = min(4, max(1, os.cpu_count() or 1))
    torch.set_num_threads(threads)
    torch.manual_seed(20261201)
    snapshot = snapshot_download(
        repo_id=MODEL_ID, revision=REVISION, token=False,
        allow_patterns=["*.json", "*.safetensors", "merges.txt", "vocab.json"],
    )
    tokenizer = transformers.AutoTokenizer.from_pretrained(
        snapshot, local_files_only=True, trust_remote_code=False
    )
    model = transformers.AutoModelForCausalLM.from_pretrained(
        snapshot, local_files_only=True, trust_remote_code=False,
        use_safetensors=True, torch_dtype=torch.float32
    )
    model.eval()
    metadata = {
        "corpus": CORPUS, "model": MODEL_ID, "revision": REVISION,
        "torch": torch.__version__, "transformers": transformers.__version__,
        "device": "cpu", "threads": threads, "seed": 20261201,
        "decoding": "greedy", "max_new_tokens": MAX_NEW_TOKENS,
        "conditions": ["original-evidence-order", "reversed-evidence-order"],
        "cases": case_ids, "observations": [], "response_diagnostics": {},
    }
    for reverse, label in [(False, "original-evidence-order"), (True, "reversed-evidence-order")]:
        answers = []
        reasons = Counter()
        for case in corpus["cases"]:
            prompt = tokenizer.apply_chat_template(
                [{"role": "user", "content": prompt_for(case, reverse)}],
                tokenize=False, add_generation_prompt=True
            )
            inputs = tokenizer(prompt, return_tensors="pt")
            start = time.monotonic()
            with torch.inference_mode():
                output = model.generate(**inputs, do_sample=False, max_new_tokens=MAX_NEW_TOKENS)
            elapsed_ms = round((time.monotonic() - start) * 1000)
            generated = output[0][inputs["input_ids"].shape[-1]:]
            raw = tokenizer.decode(generated, skip_special_tokens=True).strip()
            answer, reason = inspect_answer(raw, case)
            reasons[reason] += 1
            if answer is not None:
                answers.append(answer)
            metadata["observations"].append({
                "condition": label, "case": case["id"],
                "valid_response": answer is not None,
                "response_status": reason,
                "hit_output_token_limit": len(generated) >= MAX_NEW_TOKENS,
                "output_tokens": len(generated), "elapsed_ms": elapsed_ms,
                "raw_response": raw,
            })
            print(f"{label}: {case['id']}: response_status={reason}", flush=True)
        metadata["response_diagnostics"][label] = dict(sorted(reasons.items()))
        print(f"{label}: response_diagnostics={json.dumps(dict(sorted(reasons.items())))}", flush=True)
        (output_dir / f"{label}.json").write_text(
            json.dumps({"label": label, "answers": answers}, indent=2), encoding="utf-8"
        )
    (output_dir / "metadata.json").write_text(json.dumps(metadata, indent=2), encoding="utf-8")


class ParserTests(unittest.TestCase):
    def setUp(self):
        self.case = {"id": "demo", "question": "Which room?", "options": [{"id": "a"}],
                     "evidence": [{"id": "e1"}, {"id": "e2"}]}

    def test_valid(self):
        self.assertEqual(parse_answer('{"decision":"a","evidence":["e1"]}', self.case),
                         {"id": "demo", "decision": "a", "evidence": ["e1"]})

    def test_invalid(self):
        for raw in [
            'not JSON', '{"decision":"b","evidence":[]}',
            '{"decision":"a","decision":"a","evidence":[]}',
            '{"decision":"a","evidence":["e1","e1"]}',
            '{"decision":"a","evidence":["unknown"]}',
            '{"decision":"a","evidence":[],"other":1}',
            '{"decision":"a","evidence":[1]}',
            '{"decision":"a","evidence":[]} trailing',
            '[]',
        ]:
            with self.subTest(raw=raw):
                self.assertIsNone(parse_answer(raw, self.case))

    def test_diagnostic_reasons_do_not_relax_validation(self):
        cases = [
            (" ", "empty_response"),
            ("{", "invalid_json"),
            ("[]", "not_an_object"),
            ('{"decision":"a"}', "unexpected_fields"),
            ('{"decision":"b","evidence":[]}', "invalid_option"),
            ('{"decision":"a","evidence":[1]}', "invalid_evidence_type"),
            ('{"decision":"a","evidence":["e1","e1"]}', "duplicate_evidence"),
            ('{"decision":"a","evidence":["unknown"]}', "unknown_evidence"),
            ('{"decision":"a","decision":"a","evidence":[]}', "duplicate_json_key"),
        ]
        for raw, reason in cases:
            with self.subTest(raw=raw):
                self.assertEqual(inspect_answer(raw, self.case), (None, reason))
                self.assertIsNone(parse_answer(raw, self.case))
        answer, status = inspect_answer('{"decision":"a","evidence":["e1"]}', self.case)
        self.assertEqual(status, "accepted")
        self.assertEqual(answer, parse_answer('{"decision":"a","evidence":["e1"]}', self.case))

    def test_order_only(self):
        original = prompt_for(self.case)
        reversed_prompt = prompt_for(self.case, True)
        self.assertNotEqual(original, reversed_prompt)
        self.assertEqual(self.case["evidence"][0]["id"], "e1")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--self-test", action="store_true")
    parser.add_argument("--cases")
    parser.add_argument("--out")
    args = parser.parse_args()
    if args.self_test:
        suite = unittest.defaultTestLoader.loadTestsFromTestCase(ParserTests)
        if not unittest.TextTestRunner(verbosity=2).run(suite).wasSuccessful():
            raise SystemExit(1)
        return
    if not args.cases or not args.out:
        parser.error("--cases and --out required")
    probe(args.cases, args.out)


if __name__ == "__main__":
    main()
