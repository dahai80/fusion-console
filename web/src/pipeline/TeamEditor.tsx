import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, ChevronDown, Clock, Loader2, Plus, SlidersHorizontal, Trash2, Users } from "lucide-react";
import { api, type PipelineAvailableModel, type PipelineTeamRes, type PipelineUserWorker, type PipelineWorker } from "../api";
import { Button } from "../components/ui";

import { getLang, tl } from "../i18n";
// Role editor shared by the setup wizard (step 2) and Settings > 团队. The
// daemon's team.yaml is the source of truth; the console only pre-fills what
// it can see on this machine (installed executors, local model endpoint).

export const roleLabels: Record<string, string> = {
    get req() { return tl("需求分析"); }, get prd() { return tl("方案与报价"); }, get rnd() { return tl("研发"); }, get valid() { return tl("质检"); }, get launch() { return tl("部署交付"); },
};
export const roleLabelOf = (w: Pick<PipelineWorker, "name" | "label">) => w.label?.trim() || roleLabels[w.name] || w.name;

const FAMILIES = ["glm", "qwen", "kimi", "deepseek", "claude", "gpt", "gemini"];
const NAME_RE = /^[a-z][a-z0-9_-]{0,31}$/;
const policyLabel: Record<string, string> = { get "local-only"() { return tl("仅本地"); }, get "cloud-allowed-with-approval"() { return tl("可用云模型"); } };
const tierLabel: Record<string, string> = { get ""() { return tl("自动"); }, get cheap() { return tl("省钱"); }, get strong() { return tl("最强"); } };
// The engine (v0.1.5+) maps acceptEdits/bypassPermissions to agent-studio's approved/bypass.
const permLabel: Record<string, string> = { get ""() { return tl("默认"); }, get default() { return tl("逐项确认"); }, get acceptEdits() { return tl("自动改文件"); }, get plan() { return tl("只出方案"); }, get bypassPermissions() { return tl("全部放行"); } };
const permOK = (m: string | undefined) => m !== undefined && Object.prototype.hasOwnProperty.call(permLabel, m);

const blankWorker = (name: string, cli: string, policy: string): PipelineWorker => ({
    name, label: "", description: "", cli, provider_policy: policy, model_family: "", work_dir: "", model_tier: "", model: "",
    budget_tokens: 0, max_concurrency: 0, permission_mode: "", tool_allowlist: [], context: "", run_timeout_minutes: 0,
});

function inferModelFamily(model: string): string {
    const m = model.trim().toLowerCase();
    if (!m) return "";
    if (m.includes("claude")) return "claude";
    if (m.includes("gpt") || /^o[134]([-.]|$)/.test(m)) return "gpt";
    if (m.includes("glm")) return "glm";
    if (m.includes("qwen")) return "qwen";
    if (m.includes("deepseek")) return "deepseek";
    if (m.includes("kimi") || m.includes("moonshot")) return "kimi";
    if (m.includes("gemini")) return "gemini";
    return "";
}

function matchMyWorker(w: PipelineWorker, myWorkers: PipelineUserWorker[]): PipelineUserWorker | undefined {
    const model = (w.model ?? "").trim();
    if (!model) return undefined;
    const exact = myWorkers.find(
        (wk) => wk.model === model && (!wk.agent || wk.agent === w.cli) && wk.work_dir && wk.work_dir === w.work_dir,
    );
    if (exact) return exact;
    return myWorkers.find(
        (wk) => wk.model === model && (!wk.agent || wk.agent === w.cli) && !wk.work_dir,
    );
}

type Props = {
    mode: "wizard" | "settings";
    onSaved?: () => void;
    onBack?: () => void;
};

export default function TeamEditor({ mode, onSaved, onBack }: Props) {
    const [data, setData] = useState<PipelineTeamRes | null>(null);
    const [workers, setWorkers] = useState<PipelineWorker[]>([]);
    const [stageRoles, setStageRoles] = useState<Record<string, string>>({});
    const [original, setOriginal] = useState<string>("");
    const [newNames, setNewNames] = useState<Set<string>>(new Set());
    const [open, setOpen] = useState<string | null>(null);
    const [adjusted, setAdjusted] = useState<string[]>([]);
    const [loadErr, setLoadErr] = useState("");
    const [saving, setSaving] = useState(false);
    const [msg, setMsg] = useState<{ tone: "ok" | "err"; text: string } | null>(null);
    const [explicitModelPick, setExplicitModelPick] = useState<Record<string, string>>({});
    const labelRefs = useRef<Record<string, HTMLInputElement | null>>({});

    const load = () => {
        setLoadErr("");
        api.pipelineTeam()
            .then((res) => {
                setData(res);
                const ws = res.team.workers.map((w) => ({ ...w, model: w.model ?? "", tool_allowlist: w.tool_allowlist ?? [] }));
                const roles = Object.fromEntries(res.team.stages.map((s) => [s.id, s.role]));
                setOriginal(JSON.stringify({ ws, roles }));
                setExplicitModelPick({});
                // Wizard: fit the seeded defaults to this machine so the first
                // dispatch does not fail on a missing CLI or local endpoint.
                if (mode === "wizard") {
                    const installed = res.executors.filter((e) => e.installed).map((e) => e.name);
                    const fallback = installed.includes("claude") ? "claude" : installed[0];
                    const notes: string[] = [];
                    let swapped = 0;
                    let clouded = 0;
                    for (const w of ws) {
                        if (fallback && !installed.includes(w.cli)) { w.cli = fallback; swapped++; }
                        if (!res.local_endpoint_up && w.provider_policy === "local-only") { w.provider_policy = "cloud-allowed-with-approval"; clouded++; }
                    }
                    if (swapped) notes.push(tl("{0} 个角色的执行端本机没装，已换成 {1}", swapped, fallback));
                    if (clouded) notes.push(tl("本机没有本地模型服务，{0} 个“仅本地”角色已改为可用云模型", clouded));
                    setAdjusted(notes);
                }
                setWorkers(ws);
                setStageRoles(roles);
            })
            .catch((e: unknown) => setLoadErr(e instanceof Error ? e.message : String(e)));
    };
    useEffect(load, []); // eslint-disable-line react-hooks/exhaustive-deps

    const installed = useMemo(() => new Set((data?.executors ?? []).filter((e) => e.installed).map((e) => e.name)), [data]);
    const myWorkers = useMemo(() => data?.my_workers ?? [], [data]);
    const availableModels = useMemo(() => data?.available_models ?? [], [data]);
    const defaultModelId = useMemo(() => availableModels.find((m) => m.is_default)?.id ?? "", [availableModels]);
    const workerWorkDirs = useMemo(() => new Set(myWorkers.map((wk) => wk.work_dir).filter(Boolean) as string[]), [myWorkers]);
    const executorNames = useMemo(() => {
        const names = new Set((data?.executors ?? []).map((e) => e.name));
        workers.forEach((w) => w.cli && names.add(w.cli));
        return [...names];
    }, [data, workers]);
    const stagesOf = (name: string) => (data?.team.stages ?? []).filter((s) => stageRoles[s.id] === name);
    const stageName = (id: string) => data?.stage_names?.[id] ?? id;
    const limits = data?.team.limits;
    const dirty = JSON.stringify({ ws: workers, roles: stageRoles }) !== original;
    const hasPinnedModel = useMemo(() => workers.some((w) => Boolean(w.model?.trim())), [workers]);
    const engineSupportsModel = data?.engine_supports_model !== false;
    const studioSupportsModel = data?.studio_supports_model !== false;

    const patch = (name: string, p: Partial<PipelineWorker>) =>
        setWorkers((ws) => ws.map((w) => (w.name === name ? { ...w, ...p } : w)));

    const selectionValueOf = (w: PipelineWorker): string => {
        const model = (w.model ?? "").trim();
        if (!model) return "";
        if (explicitModelPick[w.name] === model) return `model:${model}`;
        const matched = matchMyWorker(w, myWorkers);
        if (matched) return `worker:${matched.name}`;
        return `model:${model}`;
    };

    const applyAssignee = (roleName: string, val: string) => {
        const cur = workers.find((w) => w.name === roleName);
        if (!cur) return;
        if (!val) {
            setExplicitModelPick((m) => { const n = { ...m }; delete n[roleName]; return n; });
            const nextPatch: Partial<PipelineWorker> = { model: "" };
            if (cur.work_dir && workerWorkDirs.has(cur.work_dir)) nextPatch.work_dir = "";
            patch(roleName, nextPatch);
            return;
        }
        if (val.startsWith("worker:")) {
            const wkName = val.slice("worker:".length);
            const wk = myWorkers.find((x) => x.name === wkName);
            if (!wk) return;
            setExplicitModelPick((m) => { const n = { ...m }; delete n[roleName]; return n; });
            const fam = inferModelFamily(wk.model);
            patch(roleName, {
                model: wk.model,
                ...(wk.agent ? { cli: wk.agent } : {}),
                ...(fam ? { model_family: fam } : {}),
                ...(wk.permission_mode && permOK(wk.permission_mode) ? { permission_mode: wk.permission_mode } : {}),
                work_dir: wk.work_dir ?? "",
            });
            return;
        }
        if (val.startsWith("model:")) {
            const modelId = val.slice("model:".length);
            setExplicitModelPick((m) => ({ ...m, [roleName]: modelId }));
            const fam = inferModelFamily(modelId);
            const nextPatch: Partial<PipelineWorker> = {
                model: modelId,
                ...(fam ? { model_family: fam } : {}),
            };
            if (cur.work_dir && workerWorkDirs.has(cur.work_dir)) nextPatch.work_dir = "";
            patch(roleName, nextPatch);
        }
    };

    const rename = (oldName: string, next: string) => {
        setWorkers((ws) => ws.map((w) => (w.name === oldName ? { ...w, name: next } : w)));
        setStageRoles((r) => Object.fromEntries(Object.entries(r).map(([k, v]) => [k, v === oldName ? next : v])));
        setNewNames((s) => { const n = new Set(s); n.delete(oldName); n.add(next); return n; });
        setExplicitModelPick((m) => {
            if (!(oldName in m)) return m;
            const n = { ...m, [next]: m[oldName] };
            delete n[oldName];
            return n;
        });
        setOpen(next);
    };

    const addRole = () => {
        let i = 1;
        while (workers.some((w) => w.name === `role${i}`)) i++;
        const name = `role${i}`;
        const cli = installed.has("claude") ? "claude" : [...installed][0] ?? "claude";
        const w = blankWorker(name, cli, data?.local_endpoint_up ? "local-only" : "cloud-allowed-with-approval");
        w.label = tl("新角色");
        setWorkers((ws) => [...ws, w]);
        setNewNames((s) => new Set(s).add(name));
        setOpen(name);
        setTimeout(() => labelRefs.current[name]?.select(), 50);
    };

    const removeRole = (name: string) => {
        setWorkers((ws) => ws.filter((w) => w.name !== name));
        if (open === name) setOpen(null);
    };

    // Same model family on the build role and the reviewing role lets one
    // model wave its own mistakes through.
    const familyWarn = useMemo(() => {
        const build = stageRoles["builder_done"];
        const review = stageRoles["delivery_verification"];
        if (!build || !review || build === review) return "";
        const fb = workers.find((w) => w.name === build)?.model_family.trim().toLowerCase();
        const fr = workers.find((w) => w.name === review)?.model_family.trim().toLowerCase();
        return fb && fb === fr ? tl("开发和验收都用 {0} 家族模型，容易互相放过错误", fb) : "";
    }, [workers, stageRoles, getLang()]);

    const problems = useMemo(() => {
        const out: string[] = [];
        const seen = new Set<string>();
        for (const w of workers) {
            if (!NAME_RE.test(w.name)) out.push(tl("角色标识 “{0}” 只能用小写字母开头的字母、数字、- 或 _", w.name));
            if (seen.has(w.name)) out.push(tl("角色标识 “{0}” 重复", w.name));
            seen.add(w.name);
            if (!w.cli.trim()) out.push(tl("{0} 没选执行端", roleLabelOf(w)));
        }
        return out;
    }, [workers, getLang()]);

    const save = () => {
        if (problems.length) return;
        setSaving(true);
        setMsg(null);
        api.pipelineTeamUpdate({ workers, stage_roles: stageRoles })
            .then((res) => {
                const ws = res.team.workers.map((w) => ({ ...w, model: w.model ?? "", tool_allowlist: w.tool_allowlist ?? [] }));
                const roles = Object.fromEntries(res.team.stages.map((s) => [s.id, s.role]));
                setWorkers(ws);
                setStageRoles(roles);
                setOriginal(JSON.stringify({ ws, roles }));
                setNewNames(new Set());
                const pending = res.team.sync?.pending || res.team.sync_error;
                const pinned = ws.some((w) => Boolean(w.model?.trim()));
                setMsg({
                    tone: "ok",
                    text: pending
                        ? tl("已保存，有任务在跑，空闲后自动生效")
                        : pinned && !studioSupportsModel
                            ? tl("已保存并下发，所选模型将在执行服务升级后生效")
                            : tl("已保存并同步到执行团队"),
                });
                onSaved?.();
            })
            .catch((e: unknown) => setMsg({ tone: "err", text: e instanceof Error ? e.message : String(e) }))
            .finally(() => setSaving(false));
    };

    if (loadErr) {
        return (
            <div className="flex items-center gap-3 rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/30 dark:text-red-300">
                <AlertTriangle size={15} className="shrink-0" /><span className="min-w-0 flex-1">{loadErr}</span>
                <Button variant="outline" className="py-1" onClick={load}>{tl("重试")}</Button>
            </div>
        );
    }
    if (!data) {
        return <div className="flex items-center gap-2 py-10 text-sm text-zinc-500"><Loader2 size={15} className="animate-spin" />{tl("读取团队…")}</div>;
    }

    const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));

    return (
        <div className="space-y-3">
            {adjusted.length > 0 && (
                <div className="rounded-xl bg-indigo-50 px-3 py-2 text-xs text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300">
                    {adjusted.join("；")}
                </div>
            )}

            <div className="space-y-2">
                {workers.map((w) => {
                    const stages = stagesOf(w.name);
                    const isOpen = open === w.name;
                    const missing = w.cli && !installed.has(w.cli);
                    const selVal = selectionValueOf(w);
                    const isCustomModel = Boolean(w.model) && !availableModels.some((m) => m.id === w.model) && !selVal.startsWith("worker:");
                    const assigneeTitle = selVal.startsWith("worker:")
                        ? tl("我的 Worker：{0}{1}{2}", selVal.slice(7), w.model ? `（${w.model}）` : "", !studioSupportsModel ? tl(" · 执行服务升级后生效") : "")
                        : w.model
                            ? tl("指定模型：{0}{1}", w.model, !studioSupportsModel ? tl(" · 执行服务升级后生效") : "")
                            : defaultModelId
                                ? tl("网关默认（{0}）", defaultModelId)
                                : tl("网关默认模型");
                    const renderAssigneeOptions = () => (
                        <>
                            <option value="">{defaultModelId ? tl("网关默认 · {0}", defaultModelId) : tl("网关默认")}</option>
                            {myWorkers.length > 0 && (
                                <optgroup label={tl("我的 Worker")}>
                                    {myWorkers.map((wk) => (
                                        <option key={wk.name} value={`worker:${wk.name}`}>
                                            {wk.name}{wk.model ? ` · ${wk.model}` : ""}{wk.installed ? "" : tl("（未安装）")}
                                        </option>
                                    ))}
                                </optgroup>
                            )}
                            {(availableModels.length > 0 || isCustomModel) && (
                                <optgroup label={tl("可用模型")}>
                                    {availableModels.map((m: PipelineAvailableModel) => (
                                        <option key={m.id} value={`model:${m.id}`}>
                                            {m.id}{m.is_default ? tl(" · 默认") : ""}
                                        </option>
                                    ))}
                                    {isCustomModel && <option value={`model:${w.model}`}>{w.model}</option>}
                                </optgroup>
                            )}
                        </>
                    );
                    return (
                        <div key={w.name} className={`rounded-xl border transition-colors ${isOpen ? "border-indigo-300 bg-white dark:border-indigo-800 dark:bg-zinc-900" : "border-transparent bg-zinc-50 dark:bg-zinc-800/40"}`}>
                            <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 px-3 py-2 sm:grid-cols-[140px_minmax(0,1fr)_224px_112px_auto]">
                                <div className="min-w-0">
                                    <input ref={(el) => { labelRefs.current[w.name] = el; }} value={roleLabelOf(w)} aria-label={tl("角色名")}
                                        onChange={(e) => patch(w.name, { label: e.target.value })}
                                        className="w-full truncate rounded-md bg-transparent text-sm font-semibold text-zinc-900 outline-none focus:bg-white focus:ring-2 focus:ring-indigo-500/40 dark:text-zinc-100 dark:focus:bg-zinc-900" />
                                    <div className="flex items-center gap-1.5 font-mono text-[11px] text-zinc-400">
                                        <span>{w.name}</span>
                                        <span className="truncate font-sans text-zinc-500 sm:hidden dark:text-zinc-400">
                                            · {selVal.startsWith("worker:") ? selVal.slice(7) : w.model || tl("默认")}
                                        </span>
                                    </div>
                                </div>
                                <div className="hidden min-w-0 flex-wrap gap-1 sm:flex">
                                    {stages.length === 0
                                        ? <span className="text-xs text-zinc-400">{tl("未负责阶段")}</span>
                                        : stages.map((s) => <span key={s.id} className="rounded-md bg-white px-1.5 py-0.5 text-xs text-zinc-600 ring-1 ring-zinc-200 dark:bg-zinc-900 dark:text-zinc-300 dark:ring-zinc-700">{stageName(s.id)}</span>)}
                                </div>
                                <select value={selVal} onChange={(e) => applyAssignee(w.name, e.target.value)} aria-label={tl("由谁来做")}
                                    title={assigneeTitle}
                                    className={`hidden min-w-0 truncate rounded-lg border bg-white px-2 py-1 text-sm dark:bg-zinc-900 sm:block ${missing ? "border-amber-400 text-amber-700 dark:text-amber-300" : "border-zinc-200 dark:border-zinc-700"}`}>
                                    {renderAssigneeOptions()}
                                </select>
                                <select value={w.provider_policy} onChange={(e) => patch(w.name, { provider_policy: e.target.value })} aria-label={tl("隐私")}
                                    title={w.provider_policy === "local-only" && !data.local_endpoint_up ? tl("本机没有检测到本地模型服务（127.0.0.1:11432），这个角色派工会失败") : tl("数据能否发给云端模型")}
                                    className={`hidden rounded-lg border bg-white px-2 py-1 text-sm dark:bg-zinc-900 sm:block ${w.provider_policy === "local-only" && !data.local_endpoint_up ? "border-amber-400 text-amber-700 dark:text-amber-300" : "border-zinc-200 dark:border-zinc-700"}`}>
                                    {Object.entries(policyLabel).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                                </select>
                                <button type="button" onClick={() => setOpen(isOpen ? null : w.name)} aria-expanded={isOpen} title={tl("高级设置")}
                                    className={`flex items-center gap-1 rounded-lg px-2 py-1 text-xs transition ${isOpen ? "bg-indigo-50 text-indigo-600 dark:bg-indigo-950/50 dark:text-indigo-300" : "text-zinc-500 hover:bg-zinc-200/60 dark:hover:bg-zinc-700/50"}`}>
                                    <SlidersHorizontal size={13} /><span className="hidden lg:inline">{tl("高级")}</span>
                                    <ChevronDown size={12} className={`transition-transform ${isOpen ? "rotate-180" : ""}`} />
                                </button>
                            </div>

                            <div className={`grid transition-[grid-template-rows] duration-200 ease-out ${isOpen ? "grid-rows-[1fr]" : "grid-rows-[0fr]"}`}>
                                <div className="overflow-hidden">
                                    <div className="grid gap-3 border-t border-zinc-100 px-3 pb-3 pt-3 text-sm dark:border-zinc-800 sm:grid-cols-2 lg:grid-cols-4">
                                        {/* the compact row hides these on phones */}
                                        <Field label={tl("由谁来做")} className="sm:hidden">
                                            <select value={selVal} onChange={(e) => applyAssignee(w.name, e.target.value)} className={inputCls}>
                                                {renderAssigneeOptions()}
                                            </select>
                                        </Field>
                                        <Field label={tl("隐私")} className="sm:hidden">
                                            <select value={w.provider_policy} onChange={(e) => patch(w.name, { provider_policy: e.target.value })} className={inputCls}>
                                                {Object.entries(policyLabel).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                                            </select>
                                        </Field>
                                        <Field label={tl("执行端")}>
                                            <select value={w.cli} onChange={(e) => patch(w.name, { cli: e.target.value })}
                                                title={missing ? tl("本机没有找到这个执行端") : tl("执行端")}
                                                className={`${inputCls} ${missing ? "border-amber-400 text-amber-700 dark:text-amber-300" : ""}`}>
                                                {executorNames.map((n) => <option key={n} value={n}>{n}{installed.has(n) ? "" : tl("（未安装）")}</option>)}
                                            </select>
                                        </Field>
                                        <Field label={tl("模型家族")}>
                                            <input value={w.model_family} list="pipeline-families" placeholder={tl("自动识别")}
                                                onChange={(e) => patch(w.name, { model_family: e.target.value })} className={inputCls} />
                                        </Field>
                                        <Field label={tl("模型档位")}>
                                            <Seg value={w.model_tier} options={tierLabel} onChange={(v) => patch(w.name, { model_tier: v })} />
                                        </Field>
                                        <Field label={tl("权限")}>
                                            <select value={permOK(w.permission_mode) ? w.permission_mode : ""} onChange={(e) => patch(w.name, { permission_mode: e.target.value })} className={inputCls}>
                                                {Object.entries(permLabel).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                                            </select>
                                        </Field>
                                        <Field label={tl("单次预算")} hint="tokens">
                                            <input type="number" min={0} max={limits?.max_budget_tokens} step={10000} value={w.budget_tokens || ""}
                                                placeholder={String(limits?.default_budget_tokens ?? "")}
                                                onChange={(e) => patch(w.name, { budget_tokens: Math.min(num(e.target.value), limits?.max_budget_tokens ?? Infinity) })} className={inputCls} />
                                        </Field>
                                        <Field label={tl("并行任务数")}>
                                            <Stepper value={w.max_concurrency || 1} min={1} max={limits?.max_concurrency ?? 8} onChange={(v) => patch(w.name, { max_concurrency: v })} />
                                        </Field>
                                        <Field label={tl("单次超时")} hint={tl("分钟")}>
                                            <input type="number" min={0} max={limits?.max_run_timeout_minutes} value={w.run_timeout_minutes || ""}
                                                placeholder={String(limits?.default_run_timeout_minutes ?? "")}
                                                onChange={(e) => patch(w.name, { run_timeout_minutes: Math.min(num(e.target.value), limits?.max_run_timeout_minutes ?? Infinity) })} className={inputCls} />
                                        </Field>
                                        <Field label={tl("可用工具")}>
                                            <input value={w.tool_allowlist.join(", ")} placeholder={tl("不限")} title={tl("逗号分隔，例如 Read, Edit, Bash")}
                                                onChange={(e) => patch(w.name, { tool_allowlist: e.target.value.split(/[,，\s]+/).filter(Boolean) })} className={inputCls} />
                                        </Field>
                                        <Field label={tl("工作目录")} className="lg:col-span-2">
                                            <input value={w.work_dir} placeholder={tl("默认目录")} onChange={(e) => patch(w.name, { work_dir: e.target.value })} className={inputCls} />
                                        </Field>
                                        <Field label={tl("职责")} className="lg:col-span-2">
                                            <input value={w.description} placeholder={tl("一句话说清它负责什么")} onChange={(e) => patch(w.name, { description: e.target.value })} className={inputCls} />
                                        </Field>
                                        <Field label={tl("补充要求")} className="sm:col-span-2 lg:col-span-4">
                                            <textarea value={w.context} maxLength={8192} rows={2} placeholder={tl("每次派工都会带上的固定要求，例如代码规范、交付格式")}
                                                onChange={(e) => patch(w.name, { context: e.target.value })} className={`${inputCls} resize-y`} />
                                        </Field>
                                        <div className="flex items-end justify-between gap-2 sm:col-span-2 lg:col-span-4">
                                            {newNames.has(w.name) ? (
                                                <Field label={tl("标识")}>
                                                    <input value={w.name} onChange={(e) => rename(w.name, e.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, ""))}
                                                        title={tl("小写字母开头，保存后不能改")} className={`${inputCls} font-mono ${NAME_RE.test(w.name) ? "" : "border-red-400"}`} />
                                                </Field>
                                            ) : <span />}
                                            <button type="button" onClick={() => removeRole(w.name)} disabled={stages.length > 0}
                                                title={stages.length > 0 ? tl("先把它负责的阶段改派给其他角色") : tl("删除这个角色")}
                                                className="flex items-center gap-1 rounded-lg px-2 py-1 text-xs text-red-600 transition hover:bg-red-50 disabled:cursor-not-allowed disabled:text-zinc-300 disabled:hover:bg-transparent dark:hover:bg-red-950/30 dark:disabled:text-zinc-600">
                                                <Trash2 size={13} />{tl("删除角色")}
                                            </button>
                                        </div>
                                    </div>
                                </div>
                            </div>
                        </div>
                    );
                })}
                <datalist id="pipeline-families">{FAMILIES.map((f) => <option key={f} value={f} />)}</datalist>
            </div>

            <button type="button" onClick={addRole}
                className="flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-zinc-300 py-2 text-sm text-zinc-500 transition hover:border-indigo-400 hover:text-indigo-600 dark:border-zinc-700 dark:hover:border-indigo-700 dark:hover:text-indigo-300">
                <Plus size={14} />{tl("新增角色")}
            </button>

            <div className="rounded-xl bg-zinc-50 px-3 py-2.5 dark:bg-zinc-800/40">
                <div className="mb-2 text-xs font-medium text-zinc-500">{tl("阶段分工")}</div>
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
                    {data.team.stages.map((s) => (
                        <label key={s.id} className="min-w-0">
                            <span className="block truncate text-xs text-zinc-500">{stageName(s.id)}</span>
                            <select value={stageRoles[s.id] ?? ""} onChange={(e) => setStageRoles((r) => ({ ...r, [s.id]: e.target.value }))}
                                className="mt-0.5 w-full rounded-lg border border-zinc-200 bg-white px-2 py-1 text-sm dark:border-zinc-700 dark:bg-zinc-900">
                                {workers.map((w) => <option key={w.name} value={w.name}>{roleLabelOf(w)}</option>)}
                            </select>
                        </label>
                    ))}
                </div>
            </div>

            {(familyWarn || problems.length > 0 || (hasPinnedModel && !engineSupportsModel)) && (
                <div className="space-y-1">
                    {[
                        hasPinnedModel && !engineSupportsModel ? tl("引擎版本过旧，请先在 设置 › 系统 点「检查并修复」升级后再保存所选模型") : "",
                        familyWarn,
                        ...problems,
                    ].filter(Boolean).map((p) => (
                        <div key={p} className="flex items-center gap-1.5 text-xs text-amber-700 dark:text-amber-300"><AlertTriangle size={12} />{p}</div>
                    ))}
                </div>
            )}

            <div className="flex flex-wrap items-center gap-2 pt-1">
                {onBack && <Button variant="ghost" onClick={onBack}>{tl("上一步")}</Button>}
                {hasPinnedModel && engineSupportsModel && !studioSupportsModel && !msg && (
                    <span title={tl("所选 worker 与模型会立即保存并下发；当前 agent-studio 仍按网关默认模型运行，待执行服务升级后自动按所选模型执行")}
                        className="inline-flex items-center gap-1 rounded-full bg-amber-50 px-2.5 py-1 text-xs text-amber-700 ring-1 ring-amber-200/80 dark:bg-amber-950/40 dark:text-amber-300 dark:ring-amber-800/60">
                        <Clock size={12} />{tl("执行服务升级后生效")}
                    </span>
                )}
                {msg && <span className={`min-w-0 flex-1 truncate text-xs ${msg.tone === "ok" ? "text-emerald-600" : "text-red-600"}`} title={msg.text}>{msg.text}</span>}
                <Button className="ml-auto" onClick={mode === "wizard" && !dirty ? onSaved : save} disabled={saving || problems.length > 0 || (mode === "settings" && !dirty)}>
                    {saving ? <Loader2 size={15} className="animate-spin" /> : <Users size={15} />}
                    {mode === "wizard" ? tl("按这个组建") : tl("保存")}
                </Button>
            </div>
        </div>
    );
}

const inputCls = "w-full rounded-lg border border-zinc-200 bg-white px-2 py-1 text-sm outline-none focus:ring-2 focus:ring-indigo-500/40 dark:border-zinc-700 dark:bg-zinc-900";

function Field({ label, hint, className = "", children }: { label: string; hint?: string; className?: string; children: React.ReactNode }) {
    return (
        <label className={`block min-w-0 ${className}`}>
            <span className="mb-1 flex items-baseline gap-1.5 text-xs text-zinc-500">{label}{hint && <span className="truncate text-[11px] text-zinc-400">{hint}</span>}</span>
            {children}
        </label>
    );
}

function Seg({ value, options, onChange }: { value: string; options: Record<string, string>; onChange: (v: string) => void }) {
    return (
        <div className="flex rounded-lg bg-zinc-100 p-0.5 dark:bg-zinc-800">
            {Object.entries(options).map(([k, v]) => (
                <button key={k} type="button" onClick={() => onChange(k)}
                    className={`flex-1 rounded-md px-2 py-0.5 text-xs transition ${value === k ? "bg-white font-medium text-zinc-900 shadow-sm dark:bg-zinc-900 dark:text-zinc-100" : "text-zinc-500"}`}>{v}</button>
            ))}
        </div>
    );
}

function Stepper({ value, min, max, onChange }: { value: number; min: number; max: number; onChange: (v: number) => void }) {
    return (
        <div className="flex items-center rounded-lg border border-zinc-200 dark:border-zinc-700">
            <button type="button" onClick={() => onChange(Math.max(min, value - 1))} disabled={value <= min} className="px-2.5 py-1 text-zinc-500 disabled:opacity-30">−</button>
            <span className="flex-1 text-center text-sm tabular-nums">{value}</span>
            <button type="button" onClick={() => onChange(Math.min(max, value + 1))} disabled={value >= max} className="px-2.5 py-1 text-zinc-500 disabled:opacity-30">+</button>
        </div>
    );
}
