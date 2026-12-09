import { useEffect, useRef, useState } from "react";
import { AlertTriangle, Check, ChevronDown, FileText, KeyRound, Loader2, Mail, RotateCw, Send, Upload, X } from "lucide-react";
import { api, type PipelineAccess, type PipelineSetup, type PipelineSetupStep } from "../api";
import { Button, Card } from "../components/ui";
import TeamEditor from "./TeamEditor";

import { tl } from "../i18n";
// ---------- invite gate ----------

export function AccessGate({ access, onUnlocked }: { access: PipelineAccess; onUnlocked: (a: PipelineAccess) => void }) {
    const [code, setCode] = useState("");
    const [busy, setBusy] = useState(false);
    const [err, setErr] = useState(access.reason && access.reason !== "Pipeline开发中" ? access.reason : "");
    const redeem = () => {
        if (!code.trim()) return;
        setBusy(true);
        setErr("");
        api.pipelineAccessRedeem(code)
            .then(onUnlocked)
            .catch((e: unknown) => setErr(e instanceof Error ? e.message : String(e)))
            .finally(() => setBusy(false));
    };
    return (
        <div className="flex h-full items-center justify-center p-4">
            <Card className="w-full max-w-md p-6 [animation:pl-rise_.35s_ease-out]">
                <div className="mb-4 flex h-11 w-11 items-center justify-center rounded-2xl bg-indigo-50 text-indigo-600 dark:bg-indigo-950/50 dark:text-indigo-300">
                    <KeyRound size={20} />
                </div>
                <h1 className="text-lg font-semibold text-zinc-900 dark:text-zinc-100">{tl("Pipeline开发中")}</h1>
                <form className="mt-4 flex gap-2" onSubmit={(e) => { e.preventDefault(); redeem(); }}>
                    <input value={code} onChange={(e) => setCode(e.target.value)} autoFocus placeholder={tl("粘贴邀请链接或邀请码")}
                        className="min-w-0 flex-1 rounded-xl border border-zinc-200/80 bg-white px-3 py-2 text-sm outline-none focus:ring-2 focus:ring-indigo-500/50 dark:border-zinc-700/80 dark:bg-zinc-900" />
                    <Button type="submit" disabled={busy || !code.trim()}>{busy ? <Loader2 size={15} className="animate-spin" /> : tl("开通")}</Button>
                </form>
                {err && <div className="mt-2 flex items-center gap-1.5 text-xs text-red-600 dark:text-red-400"><AlertTriangle size={12} />{err}</div>}
            </Card>
        </div>
    );
}

// ---------- setup steps (shared by the wizard and the status popover) ----------

export function SetupSteps({ steps }: { steps: PipelineSetupStep[] }) {
    return (
        <ol className="space-y-1">
            {steps.map((s) => (
                <li key={s.id} className="flex items-center gap-3 rounded-xl px-2 py-2">
                    <span className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full transition-colors duration-300 ${
                        s.status === "done" ? "bg-emerald-500 text-white"
                            : s.status === "error" ? "bg-red-500 text-white"
                                : s.status === "running" ? "bg-indigo-50 text-indigo-600 dark:bg-indigo-950/60 dark:text-indigo-300"
                                    : "bg-zinc-100 text-zinc-400 dark:bg-zinc-800"}`}>
                        {s.status === "done" ? <Check size={14} className="[animation:pl-pop_.3s_ease-out]" />
                            : s.status === "error" ? <X size={14} />
                                : s.status === "running" ? <Loader2 size={14} className="animate-spin" />
                                    : <span className="h-1.5 w-1.5 rounded-full bg-current" />}
                    </span>
                    <span className={`text-sm ${s.status === "pending" ? "text-zinc-400" : "text-zinc-800 dark:text-zinc-200"}`}>{s.label}</span>
                    {s.detail && <span className={`ml-auto truncate text-xs ${s.status === "error" ? "text-red-600 dark:text-red-400" : "text-zinc-400"}`} title={s.detail}>{s.detail}</span>}
                </li>
            ))}
        </ol>
    );
}

export function SetupError({ setup }: { setup: PipelineSetup }) {
    const [open, setOpen] = useState(false);
    if (!setup.error) return null;
    const detail = [setup.error_detail, ...(setup.logs ?? [])].filter(Boolean).join("\n");
    return (
        <div className="rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/30 dark:text-red-300">
            <button type="button" onClick={() => setOpen(!open)} className="flex w-full items-center gap-2 text-left">
                <AlertTriangle size={14} className="shrink-0" /><span className="min-w-0 flex-1">{setup.error}</span>
                {detail && <ChevronDown size={14} className={`shrink-0 transition-transform ${open ? "rotate-180" : ""}`} />}
            </button>
            {open && detail && <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-white/70 p-2 font-mono text-[11px] text-zinc-600 dark:bg-zinc-950/50 dark:text-zinc-400">{detail}</pre>}
        </div>
    );
}

// ---------- wizard ----------

const WIZ_STEPS = ["连接引擎", "组建团队", "接单与交付"];

type WizardProps = {
    setup: PipelineSetup;
    startAt: number;
    onSetup: (s: PipelineSetup) => void;
    onDone: () => void;
};

export function SetupWizard({ setup, startAt, onSetup, onDone }: WizardProps) {
    const [step, setStep] = useState(startAt);
    const kicked = useRef(false);

    // Step 1 runs by itself: opening the page after redeeming the invite is
    // the consent; the button is only for retry.
    useEffect(() => {
        if (step !== 0 || kicked.current || setup.ready || setup.running || setup.error) return;
        kicked.current = true;
        api.pipelineSetupStart().then(onSetup).catch(() => undefined);
    }, [step, setup.ready, setup.running, setup.error]); // eslint-disable-line react-hooks/exhaustive-deps

    useEffect(() => {
        if (step !== 0 || !setup.ready) return;
        const t = setTimeout(() => setStep(1), 700);
        return () => clearTimeout(t);
    }, [step, setup.ready]);

    const retry = () => api.pipelineSetupStart().then(onSetup).catch(() => undefined);

    return (
        <div className="flex min-h-full items-start justify-center p-4 sm:items-center">
            <Card className="w-full max-w-3xl p-5 sm:p-7 [animation:pl-rise_.35s_ease-out]">
                <h1 className="text-xl font-semibold text-zinc-900 dark:text-zinc-100">{tl("开通 Pipeline")}</h1>
                <div className="mt-4 flex items-center gap-2 sm:gap-3">
                    {WIZ_STEPS.map((label, i) => (
                        <div key={label} className="flex min-w-0 flex-1 items-center gap-2 last:flex-none">
                            <span className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold transition-colors duration-300 ${
                                i < step ? "bg-indigo-600 text-white" : i === step ? "border-2 border-indigo-600 text-indigo-600 dark:text-indigo-300" : "border border-zinc-300 text-zinc-400 dark:border-zinc-700"}`}>
                                {i < step ? <Check size={13} /> : i + 1}
                            </span>
                            <span className={`hidden whitespace-nowrap text-sm sm:inline ${i === step ? "text-zinc-900 dark:text-zinc-100" : "text-zinc-400"}`}>{tl(label)}</span>
                            {i < WIZ_STEPS.length - 1 && (
                                <span className="relative h-0.5 min-w-4 flex-1 overflow-hidden rounded bg-zinc-200 dark:bg-zinc-800">
                                    <span className={`absolute inset-y-0 left-0 bg-indigo-600 transition-[width] duration-500 ease-out ${i < step ? "w-full" : "w-0"}`} />
                                </span>
                            )}
                        </div>
                    ))}
                </div>

                <div className="mt-5" key={step}>
                    <div className="[animation:pl-fade_.25s_ease-out]">
                        {step === 0 && (
                            <div className="space-y-3">
                                <SetupSteps steps={setup.steps} />
                                <SetupError setup={setup} />
                                <div className="flex items-center justify-end gap-2 pt-1">
                                    {setup.error && <Button onClick={retry}><RotateCw size={15} />{tl("重试")}</Button>}
                                    {setup.ready && <Button onClick={() => setStep(1)}>{tl("下一步")}</Button>}
                                </div>
                            </div>
                        )}
                        {step === 1 && <TeamEditor mode="wizard" onBack={() => setStep(0)} onSaved={() => setStep(2)} />}
                        {step === 2 && <ChannelsStep onBack={() => setStep(1)} onDone={onDone} />}
                    </div>
                </div>
            </Card>
        </div>
    );
}

function ChannelsStep({ onBack, onDone }: { onBack: () => void; onDone: () => void }) {
    const rows = [
        { icon: FileText, title: tl("手动录入"), sub: tl("在工作台粘贴需求文字或客户邮件"), on: true },
        { icon: Upload, title: tl("文件上传"), sub: tl("把需求文档拖进输入框"), on: true },
        { icon: Mail, title: tl("邮箱接单"), sub: tl("以后在 设置 › 渠道 接入"), on: false },
        { icon: Send, title: tl("外发给客户"), sub: tl("默认只生成草稿，在 设置 › 外发 配好 SMTP 后才真发"), on: false },
    ];
    return (
        <div className="space-y-3">
            <div className="grid gap-2 sm:grid-cols-2">
                {rows.map(({ icon: Icon, title, sub, on }) => (
                    <div key={title} className="flex items-center gap-3 rounded-xl bg-zinc-50 px-3 py-3 dark:bg-zinc-800/40">
                        <Icon size={16} className={on ? "text-indigo-500" : "text-zinc-400"} />
                        <div className="min-w-0 flex-1">
                            <div className="text-sm font-medium text-zinc-800 dark:text-zinc-200">{title}</div>
                            <div className="truncate text-xs text-zinc-500" title={sub}>{sub}</div>
                        </div>
                        {on ? <Check size={15} className="text-emerald-500" /> : <span className="text-xs text-zinc-400">{tl("稍后")}</span>}
                    </div>
                ))}
            </div>
            <div className="flex items-center pt-1">
                <Button variant="ghost" onClick={onBack}>{tl("上一步")}</Button>
                <Button className="ml-auto" onClick={onDone}>{tl("开始使用")}</Button>
            </div>
        </div>
    );
}
