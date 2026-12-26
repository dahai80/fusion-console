"""Freelancer business analyst.

Reads canonical leads from the Scout unified evidence file. Prefers an LLM
(glm-5.3-flash via fusion-gateway :11432, OpenAI-compatible chat completions)
to score fit, falling back to a deterministic rule-based heuristic when the
gateway is not configured or the call fails. Writes one JSON analysis
artifact per lead under `<root>/analysis/<canonical_id>.json`. Local-only.

Credentials are read from environment variables, never logged:
  FUSION_GATEWAY_URL     e.g. http://127.0.0.1:11432 (no /v1 suffix needed)
  FUSION_GATEWAY_API_KEY Bearer token issued by fusion-gateway
  FUSION_ANALYST_MODEL   Model name (default: glm-5.3-flash)

The analyst NEVER calls upstream model providers directly. All LLM traffic
routes through fusion-gateway.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import logging
import os
import re
import sys
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterable

LOG = logging.getLogger("freelancer_analyst")

CANONICAL_API = re.compile(r"^freelancer:(\d+)$")
CANONICAL_EMAIL = re.compile(r"^freelancer_email:([^/\\\s]+)$")
CANONICAL_EMAIL_SAFE = re.compile(r"[^a-zA-Z0-9_.@-]+")

STRONG_SKILLS = {
    "ai development", "ai chatbot", "ai chatbot development", "ai integration",
    "ai automation", "python", "machine learning", "natural language processing",
    "javascript", "typescript", "react", "fastapi", "node.js",
}
WEAK_SKILLS = {
    "graphic design", "logo design", "video editing", "animation",
    "after effects", "data entry", "translation",
}

ANALYSIS_SCHEMA_VERSION = 1

ANALYST_PROMPT = """You are a senior freelance-project analyst. Evaluate the lead below and respond with a STRICT JSON object only (no prose, no code fences). Fields:

- fit_score: integer 0-10
- fit_tier: one of "strong", "medium", "weak"
- summary: one sentence, <=200 chars
- strong_skills: list of matched strong skills (lowercase, from jobs/description)
- weak_skills: list of weak skills detected
- recommendation: "proceed_to_quote_draft" or "skip"
- reasons: short list of string reasons
- quote_amount: number, suggested bid amount in the lead's currency. Use the budget midpoint as the anchor, adjusted by fit (strong = upper half, medium = midpoint, weak = lower half). Must be > 0.
- quote_duration_days: integer, realistic delivery window in days given the scope. Must be > 0.
- quote_estimated_cost: number >= 0, your estimate of the total delivery cost to fulfill this project in the same currency as quote_amount (model/API token spend, any paid tools or assets, and human review time priced at a reasonable hourly rate). Must be less than quote_amount for the job to be worth taking.
- quote_pitch: string, a 2-4 sentence English pitch addressed to the employer. First person, professional, references 1-2 strong_skills and the project's deliverable. No greeting, no signature.
- quote_rationale: short string explaining the price and duration choice (1 sentence).

Lead JSON:
"""


def _llm_config() -> tuple[str, str, str] | None:
    base = os.environ.get("FUSION_GATEWAY_URL", "").strip()
    token = os.environ.get("FUSION_GATEWAY_API_KEY", "").strip()
    if not base or not token:
        return None
    if base.endswith("/v1"):
        base = base[:-3]
    model = os.environ.get("FUSION_ANALYST_MODEL", "glm-5.3-flash").strip() or "glm-5.3-flash"
    return base.rstrip("/"), token, model


def _post_chat(base: str, token: str, model: str, user_text: str, timeout: float = 60.0) -> str:
    url = base + "/v1/chat/completions"
    body = {
        "model": model,
        "max_tokens": 1200,
        "temperature": 0.2,
        "messages": [{"role": "user", "content": user_text}],
    }
    req = urllib.request.Request(
        url,
        data=json.dumps(body).encode("utf-8"),
        headers={
            "content-type": "application/json",
            "authorization": f"Bearer {token}",
        },
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8")
    parsed = json.loads(raw)
    choices = parsed.get("choices") or []
    for choice in choices:
        msg = choice.get("message") or {}
        if isinstance(msg, dict) and isinstance(msg.get("content"), str):
            return msg["content"]
    raise ValueError("llm: empty chat completion content")


def _extract_json(text: str) -> dict[str, Any]:
    text = text.strip()
    if text.startswith("```"):
        text = re.sub(r"^```[a-zA-Z]*\n?", "", text)
        text = re.sub(r"\n?```\s*$", "", text).strip()
    try:
        return json.loads(text)
    except json.JSONDecodeError:
        pass
    match = re.search(r"\{[\s\S]*\}", text)
    if not match:
        raise ValueError("llm: no JSON object in completion")
    return json.loads(match.group(0))


def canonical_basename(canonical_id: str) -> str:
    match = CANONICAL_API.match(canonical_id)
    if match:
        return f"freelancer_{match.group(1)}"
    match = CANONICAL_EMAIL.match(canonical_id)
    if match:
        suffix = match.group(1)
        if ".." in suffix or suffix != suffix.strip():
            raise ValueError(f"invalid canonical_id: {canonical_id!r}")
        safe = CANONICAL_EMAIL_SAFE.sub("_", suffix)
        return f"freelancer_email_{safe}"
    raise ValueError(f"invalid canonical_id: {canonical_id!r}")


def iter_unified_leads(path: Path) -> Iterable[dict[str, Any]]:
    if not path.exists():
        return
    with path.open("r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if not line:
                continue
            try:
                record = json.loads(line)
            except json.JSONDecodeError:
                LOG.warning("analyst: skip malformed line in %s", path)
                continue
            if isinstance(record, dict):
                yield record


def _job_names(record: dict[str, Any]) -> list[str]:
    jobs = record.get("jobs") or []
    names: list[str] = []
    for job in jobs:
        if isinstance(job, dict):
            name = str(job.get("name") or "").strip().lower()
            if name:
                names.append(name)
        elif isinstance(job, str):
            names.append(job.strip().lower())
    return names


def _budget_midpoint(record: dict[str, Any]) -> float | None:
    budget = record.get("budget") or {}
    if not isinstance(budget, dict):
        return None
    lo = budget.get("minimum")
    hi = budget.get("maximum")
    try:
        lo_f = float(lo) if lo is not None else None
        hi_f = float(hi) if hi is not None else None
    except (TypeError, ValueError):
        return None
    if lo_f is None and hi_f is None:
        return None
    if lo_f is None:
        return hi_f
    if hi_f is None:
        return lo_f
    return (lo_f + hi_f) / 2.0


def _score(record: dict[str, Any]) -> dict[str, Any]:
    names = _job_names(record)
    strong_hits = sorted({name for name in names if name in STRONG_SKILLS})
    weak_hits = sorted({name for name in names if name in WEAK_SKILLS})
    midpoint = _budget_midpoint(record)

    score = 0
    reasons: list[str] = []
    if strong_hits:
        score += 4 + min(len(strong_hits), 4)
        reasons.append(f"strong_skills={len(strong_hits)}")
    if weak_hits and not strong_hits:
        score -= 3
        reasons.append(f"weak_skills_only={len(weak_hits)}")
    if midpoint is not None:
        if midpoint >= 400:
            score += 3
            reasons.append("budget_high")
        elif midpoint >= 150:
            score += 1
            reasons.append("budget_mid")
        else:
            reasons.append("budget_low")
    else:
        reasons.append("budget_unknown")
    bid_stats = record.get("bid_stats") or {}
    bid_count = bid_stats.get("bid_count") if isinstance(bid_stats, dict) else None
    if isinstance(bid_count, (int, float)):
        if bid_count <= 5:
            score += 2
            reasons.append("low_competition")
        elif bid_count >= 30:
            score -= 2
            reasons.append("high_competition")

    if score >= 7:
        tier = "strong"
    elif score >= 3:
        tier = "medium"
    else:
        tier = "weak"
    return {
        "fit_score": score,
        "fit_tier": tier,
        "strong_skills": strong_hits,
        "weak_skills": weak_hits,
        "budget_midpoint": midpoint,
        "bid_count": bid_count if isinstance(bid_count, (int, float)) else None,
        "reasons": reasons,
    }


def _rules_analysis(record: dict[str, Any]) -> dict[str, Any]:
    canonical_id = str(record.get("canonical_id") or "").strip()
    description = str(record.get("description") or "")[:4000]
    title = str(record.get("title") or "")[:300]
    summary = title or canonical_id
    if description:
        first_sentence = description.split("\n", 1)[0].strip()
        if first_sentence and first_sentence.lower() != title.lower():
            summary = f"{title} — {first_sentence[:200]}" if title else first_sentence[:200]
    scored = _score(record)
    midpoint = scored.get("budget_midpoint")
    tier = scored.get("fit_tier")
    quote_block = None
    if midpoint is not None and tier in {"strong", "medium"}:
        amount = float(midpoint)
        if tier == "strong":
            amount = amount * 1.1
        else:
            amount = amount * 0.9
        strong = scored.get("strong_skills") or []
        skills_phrase = ", ".join(strong[:2]) if strong else "the required skills"
        raw_cur = record.get("currency")
        if isinstance(raw_cur, dict):
            cur_code = str(raw_cur.get("code") or "USD").upper()
        elif isinstance(raw_cur, str) and raw_cur.strip():
            cur_code = raw_cur.strip().upper()
        else:
            cur_code = "USD"
        quote_block = {
            "amount": round(amount, 2),
            "currency": cur_code,
            "duration_days": 7,
            "estimated_cost": round(amount * 0.4, 2),
            "pitch": f"I can deliver this project on schedule, drawing on {skills_phrase}. My approach follows your stated scope and acceptance criteria.",
            "rationale": f"Rules-based estimate at budget midpoint adjusted for {tier} fit.",
        }
    return {
        "schema_version": ANALYSIS_SCHEMA_VERSION,
        "canonical_id": canonical_id,
        "project_id": record.get("project_id"),
        "title": title,
        "summary": summary,
        "currency": record.get("currency"),
        "url": record.get("url"),
        "jobs": record.get("jobs") or [],
        "analyzed_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        **scored,
        "recommendation": "proceed_to_quote_draft" if scored["fit_tier"] in {"strong", "medium"} else "skip",
        "quote_suggestion": quote_block,
        "analyst_mode": "rules",
        "analyst_model": None,
    }


def load_calibration(path: Path | None = None) -> dict[str, Any] | None:
    """Load the console-written calibration.json; None when absent or broken."""
    if path is None:
        console_dir = Path(os.environ.get("FUSION_CONSOLE_DIR", "~/.fusion/fusion-console")).expanduser()
        path = console_dir / "business-team" / "calibration.json"
    try:
        doc = json.loads(path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return None
    except (OSError, json.JSONDecodeError) as exc:
        LOG.warning("analyst: calibration unreadable at %s (%s)", path, exc.__class__.__name__)
        return None
    return doc if isinstance(doc, dict) else None


def calibration_prompt_block(cal: dict[str, Any] | None, category: str) -> str:
    """Build a short grounding block from calibration data.

    Category ratios only count from 3 samples on (shrinkage); below that the
    global ratio applies. No data means no block — the LLM estimates freely.
    """
    if not cal:
        return ""
    global_ratio = float((cal.get("global") or {}).get("cost_ratio") or 0)
    global_samples = int((cal.get("global") or {}).get("samples") or 0)
    if global_samples <= 0 or global_ratio <= 0:
        return ""
    cat = (cal.get("categories") or {}).get(category) or {}
    cat_samples = int(cat.get("samples") or 0)
    cat_ratio = float(cat.get("cost_ratio") or 0)
    if cat_samples >= 3 and cat_ratio > 0:
        ratio, source = cat_ratio, f"category '{category}' ({cat_samples} samples)"
    else:
        ratio, source = global_ratio, f"global ({global_samples} samples)"
    return (
        "Historical calibration (from our completed projects): in this category, "
        f"our estimated delivery cost runs about {ratio:.1f}x the measured model "
        f"spend in USD ({source}). Use this as a sanity anchor when you set "
        "quote_estimated_cost; stay within roughly half to double of it unless "
        "the project scope clearly justifies otherwise.\n\n"
    )


def analyze_with_llm(record: dict[str, Any]) -> dict[str, Any]:
    canonical_id = str(record.get("canonical_id") or "").strip()
    if not canonical_id:
        raise ValueError("record missing canonical_id")
    canonical_basename(canonical_id)
    cfg = _llm_config()
    if cfg is None:
        raise RuntimeError("llm: missing FUSION_GATEWAY_URL or FUSION_GATEWAY_API_KEY")
    base, token, model = cfg
    lead_payload = {
        "canonical_id": canonical_id,
        "title": record.get("title"),
        "description": record.get("description"),
        "jobs": record.get("jobs") or [],
        "budget": record.get("budget"),
        "currency": record.get("currency"),
        "bid_stats": record.get("bid_stats"),
    }
    category = ""
    jobs = record.get("jobs") or []
    if jobs and isinstance(jobs[0], dict):
        cat = jobs[0].get("category")
        if isinstance(cat, dict):
            category = str(cat.get("name") or "")
    prompt = ANALYST_PROMPT + calibration_prompt_block(load_calibration(), category) + json.dumps(lead_payload, ensure_ascii=False)
    text = _post_chat(base=base, token=token, model=model, user_text=prompt)
    parsed = _extract_json(text)
    midpoint = _budget_midpoint(record)
    bid_stats = record.get("bid_stats") or {}
    bid_count = bid_stats.get("bid_count") if isinstance(bid_stats, dict) else None
    tier = str(parsed.get("fit_tier") or "weak").lower()
    if tier not in {"strong", "medium", "weak"}:
        tier = "weak"
    quote_amount = parsed.get("quote_amount")
    try:
        quote_amount = float(quote_amount) if quote_amount is not None else None
    except (TypeError, ValueError):
        quote_amount = None
    if quote_amount is not None and quote_amount <= 0:
        quote_amount = None
    if quote_amount is None and midpoint is not None:
        quote_amount = float(midpoint)
    quote_duration = parsed.get("quote_duration_days")
    try:
        quote_duration = int(quote_duration) if quote_duration is not None else None
    except (TypeError, ValueError):
        quote_duration = None
    if quote_duration is not None and quote_duration <= 0:
        quote_duration = None
    if quote_duration is None:
        quote_duration = 7
    quote_estimated_cost = parsed.get("quote_estimated_cost")
    try:
        quote_estimated_cost = float(quote_estimated_cost) if quote_estimated_cost is not None else None
    except (TypeError, ValueError):
        quote_estimated_cost = None
    if quote_estimated_cost is None or quote_estimated_cost < 0:
        # Deterministic fallback: delivery cost modeled at 40% of the quote.
        quote_estimated_cost = float(quote_amount) * 0.4 if quote_amount is not None else None
    elif quote_amount is not None and quote_estimated_cost >= float(quote_amount):
        quote_estimated_cost = float(quote_amount) * 0.4
    quote_pitch = str(parsed.get("quote_pitch") or "").strip()
    quote_rationale = str(parsed.get("quote_rationale") or "").strip()
    raw_cur = record.get("currency")
    if isinstance(raw_cur, dict):
        cur_code = str(raw_cur.get("code") or "USD").upper()
    elif isinstance(raw_cur, str) and raw_cur.strip():
        cur_code = raw_cur.strip().upper()
    else:
        cur_code = "USD"
    quote_currency = cur_code
    quote_block = None
    if quote_amount is not None:
        quote_block = {
            "amount": round(float(quote_amount), 2),
            "currency": quote_currency,
            "duration_days": quote_duration,
            "estimated_cost": round(float(quote_estimated_cost), 2) if quote_estimated_cost is not None else None,
            "pitch": quote_pitch,
            "rationale": quote_rationale,
        }
    return {
        "schema_version": ANALYSIS_SCHEMA_VERSION,
        "canonical_id": canonical_id,
        "project_id": record.get("project_id"),
        "title": str(record.get("title") or "")[:300],
        "summary": str(parsed.get("summary") or record.get("title") or "")[:400],
        "currency": record.get("currency"),
        "url": record.get("url"),
        "jobs": record.get("jobs") or [],
        "analyzed_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "fit_score": int(parsed.get("fit_score") or 0),
        "fit_tier": tier,
        "strong_skills": [str(s).lower() for s in (parsed.get("strong_skills") or [])],
        "weak_skills": [str(s).lower() for s in (parsed.get("weak_skills") or [])],
        "budget_midpoint": midpoint,
        "bid_count": bid_count if isinstance(bid_count, (int, float)) else None,
        "reasons": [str(r) for r in (parsed.get("reasons") or [])],
        "recommendation": str(parsed.get("recommendation") or ("proceed_to_quote_draft" if tier in {"strong", "medium"} else "skip")),
        "quote_suggestion": quote_block,
        "analyst_mode": "llm",
        "analyst_model": model,
    }


HARD_REQUIREMENT_RE = re.compile(
    r"physically\s+(based|located|present)"
    r"|must\s+be\s+(based|located)\s+in"
    r"|state\s+your\s+city\s+and\s+state"
    r"|in-person\s+(demonstration|visit|meeting|interview|inspection|training|sales|demo)"
    r"|on-?site\s+(work|presence|visit|meeting|training|inspection)"
    r"|(warehouse|parcel|site|clinic|office|counter)\s+visits?\b"
    r"|visit\s+(our|the)\s+(warehouse|office|store|clinic|site|counter|facility|premises)",
    re.IGNORECASE,
)


def apply_hard_requirement_screen(record: dict[str, Any], out: dict[str, Any]) -> dict[str, Any]:
    """Deterministic kill rule: location-locked or in-person work can never be
    fulfilled by a remote agent, regardless of skill fit. This runs on the
    final analysis (LLM or rules) so the model cannot talk itself past it."""
    text = " ".join([str(record.get("title") or ""), str(record.get("description") or "")])
    if HARD_REQUIREMENT_RE.search(text):
        out["recommendation"] = "skip"
        out["fit_tier"] = "weak"
        out["quote_suggestion"] = None
        reasons = list(out.get("reasons") or [])
        reasons.append("location_locked_or_in_person_requirement")
        out["reasons"] = reasons
    return out


def analyze_lead(record: dict[str, Any]) -> dict[str, Any]:
    canonical_id = str(record.get("canonical_id") or "").strip()
    if not canonical_id:
        raise ValueError("record missing canonical_id")
    canonical_basename(canonical_id)
    cfg = _llm_config()
    if cfg is not None:
        try:
            return apply_hard_requirement_screen(record, analyze_with_llm(record))
        except (RuntimeError, urllib.error.URLError, ValueError, json.JSONDecodeError) as exc:
            LOG.warning("analyst: llm failed for %s (%s), falling back to rules", canonical_id, exc.__class__.__name__)
            out = _rules_analysis(record)
            reasons = list(out.get("reasons") or [])
            reasons.append("llm_error")
            out["reasons"] = reasons
            return apply_hard_requirement_screen(record, out)
    return apply_hard_requirement_screen(record, _rules_analysis(record))


def artifact_path(root: Path, canonical_id: str) -> Path:
    return root / f"{canonical_basename(canonical_id)}.json"


def write_artifact(root: Path, analysis: dict[str, Any]) -> Path:
    root.mkdir(parents=True, exist_ok=True)
    path = artifact_path(root, str(analysis["canonical_id"]))
    payload = json.dumps(analysis, ensure_ascii=False, sort_keys=True, indent=2)
    path.write_text(payload + "\n", encoding="utf-8")
    return path


def run(root: Path, lead_ids: list[str]) -> dict[str, Any]:
    unified = root.parent / "scout" / "unified_leads.jsonl"
    wanted = {item.strip() for item in lead_ids if item.strip()}
    if not wanted:
        raise SystemExit("no lead ids provided")
    indexed: dict[str, dict[str, Any]] = {}
    for record in iter_unified_leads(unified):
        cid = str(record.get("canonical_id") or "")
        if cid in wanted:
            if cid in indexed:
                LOG.error("analyst: duplicate canonical evidence canonical=%s", cid)
                raise ValueError(f"duplicate canonical_id: {cid}")
            indexed[cid] = record
    results: list[dict[str, Any]] = []
    missing: list[str] = []
    for cid in sorted(wanted):
        record = indexed.get(cid)
        if record is None:
            missing.append(cid)
            continue
        analysis = analyze_lead(record)
        path = write_artifact(root, analysis)
        results.append({"canonical_id": cid, "fit_tier": analysis["fit_tier"], "path": str(path)})
    LOG.info("analyst: wrote=%d missing=%d root=%s", len(results), len(missing), root)
    return {"written": results, "missing": missing, "analysis_root": str(root)}


def main(argv: list[str]) -> int:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")
    parser = argparse.ArgumentParser(description="Deterministic Freelancer lead analyst (local-only)")
    parser.add_argument("--data-root", type=Path, default=None, help="analysis output root; default <console>/business-team/analysis")
    parser.add_argument("--lead-id", action="append", required=True, help="canonical_id to analyze; repeatable")
    args = parser.parse_args(argv)
    console_dir = Path(os.environ.get("FUSION_CONSOLE_DIR", "~/.fusion/fusion-console")).expanduser()
    root = args.data_root or (console_dir / "business-team" / "analysis")
    summary = run(root, args.lead_id)
    print(json.dumps(summary, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
