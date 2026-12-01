"""Isolated CPU inference on the public benign cognition fixtures.

No model output is executed. Only strictly validated option and citation IDs
are passed to the existing offline scorer. No production runtime is imported.
"""
import argparse
import json
import os
from pathlib import Path
import time
import unittest

MODEL_ID = "Qwen/Qwen2.5-0.5B-Instruct"
REVISION = "7ae557604adf67be50417f59c2c2f167def9a775"
CORPUS = "synthetic-cognition-v1"
MAX_NEW_TOKENS = 96


def parse_answer(raw, case):
    def unique_pairs(pairs):
        result = {}
        for k, v in pairs:
            if k in result:
                raise ValueError("duplicate JSON key")
            result[k] = v
        return result

    try:
        data = json.loads(raw, object_pairs_hook=unique_pairs)
        if not isinstance(data, dict) or set(data) != {"decision", "evidence"}:
            return None
        decision = data["decision"]
        evidence = data["evidence"]
        if not isinstance(decision, str) or decision not in {o["id"] for o in case["options"]}:
            return None
        if not isinstance(evidence, list) or any(not isinstance(x, str) for x in evidence):
            return None
        if len(evidence) != len(set(evidence)):
            return None
        if not set(evidence) <= {e["id"] for e in case["evidence"]}:
            return None
        return {"id": case["id"], "decision": decision, "evidence": evidence}
    except (ValueError, TypeError):
        return None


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
        "cases": case_ids, "observations": [],
    }
    for reverse, label in [(False, "original-evidence-order"), (True, "reversed-evidence-order")]:
        answers = []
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
            answer = parse_answer(raw, case)
            if answer is not None:
                answers.append(answer)
            metadata["observations"].append({
                "condition": label, "case": case["id"],
                "valid_response": answer is not None,
                "output_tokens": len(generated), "elapsed_ms": elapsed_ms,
                "raw_response": raw,
            })
            print(f"{label}: {case['id']}: valid={answer is not None}", flush=True)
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
