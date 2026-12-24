# fusion-mlx Evolution Team — Design

## Intent

Continuous research team that drives fusion-mlx (inference) and fusion-trainer
(training) past omlx, RapidMLX, and llama.cpp on fixed benchmarks. Stop
condition = benchmark script says全面领先, never a model's or human's
impression. Operated through the fusion-console Teams UI (agent-studio
daemon); all workers use glm-5 via fusion-gateway.

## Team (5 workers + lead)

| Worker | CLI | Workspace | Job |
|---|---|---|---|
| fusion-future | fusion-code | ~/fusion/fusion-future | Frontier scouting; single writer of the intel ledger |
| fusion-research | claude | fusion-mlx research flow | Inference-side: papers/practice → branch → validate → PR |
| MlxGEMM-research | claude | ~/fusion/MlxGEMM-research | Training-side; benchmarks run on kongweibu via ssh |
| mlx-validator | fusion-code | fusion-mlx checkout | Acceptance gate: fixed benchmark script, PASS/FAIL + numbers |
| fusion-mlx | fusion-code | fusion-mlx checkout | Merges PASS PRs only; fixes post-merge issues |

MlxGEMM-research stays a separate research workspace (per its own CLAUDE.md);
PRs go to the owning GitHub repos, merge authority stays with the
fusion-mlx worker after validator PASS.

## Expert practices — mandatory for every worker (playbook rules)

1. Primary sources only: upstream source code and PR discussions
   (ml-explore/mlx), competitor kernels (llama.cpp ggml-metal, omlx), original
   papers, model `modeling_*.py`/`config.json`, Apple Metal docs, hardware
   counter traces. Blog posts are leads, not evidence.
2. Benchmark discipline: fixed weight revision + prompt hash + seed, N=30
   runs median + IQR, powermetrics thermal record, machine-readable JSON
   archived per run.
3. Roofline before research: op-level profile decides where effort goes.
4. Correctness three layers: kernel unit test vs independent reference
   (PyTorch/numpy), perplexity regression gate (wikitext2), downstream task
   spot checks (gsm8k/mmlu subsets).
5. Independent oracles: llama.cpp/omlx same-weights numbers cross-check;
   upstream PR acceptance as external review; baseline curve must not
   regress week over week.

Role-specific: fusion-future additionally tracks upstream mlx PR flow and
competitor repo churn; mlx-validator owns baseline files and the oracle
cross-checks; research workers attach roofline evidence to every PR.

## Memory

- `intel.md` ledger in the team intel dir: single writer fusion-future.
  Contains scanned-paper list (arxiv id / HF repo id + date + one-line
  verdict) — research workers must consult it before any search task.
- Each worker keeps private NOTES.md in its own workspace. No shared
  writable files besides the ledger.

## Acceptance gate

- Fixed benchmark script: tok/s, perplexity, GEMM TFLOPs, memory peak; emits
  JSON PASS/FAIL against baselines. Script decides; the validator worker
  only runs and reads it.
- Results posted as PR comment/check; fusion-mlx repo branch protection
  requires the check (self-hosted Apple Silicon runner — GitHub-hosted
  runners cannot run Metal).
- Baselines move only upward (a PASSed PR may raise them).
- 2 consecutive FAILs → PR abandoned, verdict recorded in the ledger.

## Hardware split

- Local Mac: fusion-research validation + mlx-validator regression runs,
  time-boxed to avoid overlap (validator gets exclusive windows before the
  Wed/Sun reports).
- kongweibu (M2 Max 96GB, ssh kongweibu@192.168.43.24, passwordless,
  ~/fusion/fusion-mlx/.venv with mlx): MlxGEMM-research training-side
  benchmarks.

## Reports (to 121743945@qq.com)

Wednesday 12:00 half-week, Sunday 18:00 full-week. Script aggregates git
log + PR states + benchmark JSONs + ledger; fixed template: all work done
(successes AND failures with causes), research list (source, verdict,
landed or not), PR states (merged/abandoned + reason), head-to-head table
vs omlx / RapidMLX / llama.cpp per metric (leading/behind, magnitude),
baseline curve, next period plan, fusion-code incident log. Sent over SMTP
(credential in OS keychain, never in git).

## Loop driver

launchd job on the console host, weekday mornings: team_send round kickoff
→ lead builds tasks from ledger + backlog → workers claim → PR → validator
→ merge or bounce. Budget caps per worker; background pool sized 5.

## Stages

- P0 (this week, human-driven): kongweibu verified ✓; create team + ledger +
  playbooks; first round: fusion-future intel digest + roofline report task,
  one research PR per side; human merges and judges quality.
- P1: benchmark script + baselines + branch protection + self-hosted runner
  + validator online.
- P2: report generation + SMTP send + launchd driver.
- P3: full auto loop; operator reads weekly reports, reviews budgets weekly.

## Governance ruling (2026-12-18)

- Playbook amendments are gated by human weekly review — the lead proposes
  changes via the amendment queue; nothing auto-applies. Operator edits or
  approves each revision at the weekly review (alongside budget review).
- Self-improvement layers: (1) task re-allocation — lead reads the intel
  ledger and reassigns freely (validated live: lead created dedup tasks t3/t4
  on its own); (2) playbook layer — human weekly review per above; (3)
  organizational layer (budget/role reallocation) — operator weekly.
- Validation env: live environment only, no isolation — cowork on trunk
  (v0.5.186), agent-studio daemon on trunk, fusion-console on
  feat/v16-refactor; model wiring is remote relay only
  (FUSION_GATEWAY_URL=https://47.104.200.186/v1 + FUSION_GATEWAY_API_KEY,
  FUSION_AGENT_STUDIO_DEFAULT_MODEL=glm-5.3-flash; never a local model during
  the m5-hsa perf run). Note: gateway-path key env is FUSION_GATEWAY_API_KEY,
  not FUSION_CLIENT_KEY (daemon_server.py `_read_gateway_api_key`).

## Non-goals

No public exposure of any new service; no auto-push to default branches
without the gate; no LLM-judged acceptance; no speculative adaptation of
unreleased models (candidate-phase signals only shape abstractions, never
shipped code).
