import { useEffect, useState } from "react";
import { Loader2, WifiOff } from "lucide-react";
import { api, type PipelineOutboundConfig } from "../api";

import { tl } from "../i18n";
// OutboundConfigPanel: P4 outbound editor. Reads the daemon's outbound.yaml
// editor payload (GET /api/pipeline/outbound/config) into a form — SMTP
// host/port/from/username, keychain credential ref, transmit toggle + ref —
// and saves through POST (daemon validates port range / bare keychain refs /
// host+username when transmit is enabled, then rewrites the yaml atomically).
// The report block is fixed (operator address, not editable). The offline
// envelope renders as a degraded note, never as an empty editable form.
export default function OutboundConfigPanel({ onChanged }: { onChanged: () => void }) {
    const [cfg, setCfg] = useState<PipelineOutboundConfig | null>(null);
    const [offline, setOffline] = useState(false);
    const [busy, setBusy] = useState(false);
    const [msg, setMsg] = useState("");
    const [err, setErr] = useState("");
    // SMTP port kept as the raw input string until save — coercing on every
    // keystroke turns a cleared field into 0 (the input jumps to "0" and can
    // never be emptied). Saving "" coerces to 0 and the daemon 502s (fail
    // visible), which is acceptable.
    const [portDraft, setPortDraft] = useState<string | null>(null);

    useEffect(() => {
        let alive = true;
        setErr("");
        api.pipelineOutboundConfigGet()
            .then((res) => {
                if (!alive) return;
                if (res.source === "offline") {
                    setOffline(true);
                    setCfg(null);
                    return;
                }
                setOffline(false);
                setCfg(res);
            })
            .catch((e: unknown) => {
                if (!alive) return;
                setErr(e instanceof Error ? e.message : String(e));
                setCfg(null);
            });
        return () => { alive = false; };
    }, []);

    if (offline) {
        return (
            <div className="flex items-start gap-2 rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                <WifiOff size={13} className="mt-0.5 shrink-0" />
                <span>{tl("外发配置离线 — domain-factory 集成未启用或守护进程不可达（offline envelope），不可编辑。")}</span>
            </div>
        );
    }
    if (err) {
        return <div className="rounded-xl border border-red-300 bg-red-50 px-3 py-2 text-xs font-medium text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">{tl("外发配置读取失败：")}{err}</div>;
    }
    if (!cfg) {
        return <div className="flex items-center gap-2 px-3 py-2 text-xs text-zinc-500"><Loader2 size={13} className="animate-spin" />{tl("加载外发配置…")}</div>;
    }
    const field = (label: string, key: "smtp_host" | "from" | "username" | "credential", placeholder: string, type = "text") => (
        <label className="block">
            <span className="mb-0.5 block text-xs font-medium text-zinc-500">{label}</span>
            <input type={type} value={cfg[key] ?? ""} placeholder={placeholder}
                onChange={(e) => setCfg({ ...cfg, [key]: e.target.value })}
                className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm text-zinc-900 outline-none transition focus:border-indigo-400 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100" />
        </label>
    );
    const save = () => {
        const port = portDraft !== null ? Number(portDraft) : cfg.smtp_port;
        setBusy(true);
        setMsg("");
        setErr("");
        api.pipelineOutboundConfigUpdate({ ...cfg, smtp_port: port })
            .then((res) => {
                setCfg(res);
                setPortDraft(null);
                setMsg(tl("已保存 — P4 探针将在下次刷新时按新配置重跑"));
                onChanged();
            })
            .catch((e: unknown) => setErr(e instanceof Error ? e.message : String(e)))
            .finally(() => setBusy(false));
    };
    return (
        <div className="space-y-2.5 rounded-xl border border-zinc-200/80 p-3 dark:border-zinc-800">
            <div className="grid grid-cols-2 gap-2.5">
                {field(tl("SMTP 主机"), "smtp_host", "smtp.example.com")}
                <label className="block">
                    <span className="mb-0.5 block text-xs font-medium text-zinc-500">{tl("SMTP 端口")}</span>
                    <input type="number" min={1} max={65535} value={portDraft ?? cfg.smtp_port ?? ""}
                        onChange={(e) => setPortDraft(e.target.value)}
                        className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm text-zinc-900 outline-none transition focus:border-indigo-400 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100" />
                </label>
            </div>
            <div className="grid grid-cols-2 gap-2.5">
                {field(tl("发件地址"), "from", "pipeline@example.com")}
                {field(tl("登录名"), "username", tl("留空则用发件地址登录"))}
            </div>
            {field(tl("凭证（keychain 引用名）"), "credential", "outbound-smtp")}
            <div className="rounded-xl bg-zinc-50 px-2.5 py-2 dark:bg-zinc-800/60">
                <label className="flex items-center gap-2 text-sm text-zinc-700 dark:text-zinc-200">
                    <input type="checkbox" checked={cfg.transmit?.enabled ?? false}
                        onChange={(e) => setCfg({ ...cfg, transmit: { enabled: e.target.checked, credential: cfg.transmit?.credential ?? "" } })}
                        className="h-3.5 w-3.5 rounded border-zinc-300 accent-indigo-600" />
                    {tl("开启真实发送（transmit）— 关闭时仅产出 .eml 草稿")}
                </label>
                {cfg.transmit?.enabled && (
                    <div className="mt-2">
                        <label className="block">
                            <span className="mb-0.5 block text-xs font-medium text-zinc-500">{tl("发送凭证（keychain 引用名）")}</span>
                            <input type="text" value={cfg.transmit.credential}
                                onChange={(e) => setCfg({ ...cfg, transmit: { enabled: true, credential: e.target.value } })}
                                className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm text-zinc-900 outline-none transition focus:border-indigo-400 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100" />
                        </label>
                    </div>
                )}
            </div>
            {cfg.report && (
                <div className="text-xs text-zinc-400">{tl("周报收件：")}{cfg.report.to}{tl("（固定操作员地址，此处不可编辑）")}</div>
            )}
            {msg && <div className="text-xs font-medium text-emerald-600 dark:text-emerald-400">{msg}</div>}
            {err && <div className="text-xs font-medium text-red-600 dark:text-red-400">{tl("保存失败：")}{err}</div>}
            <button type="button" onClick={save} disabled={busy}
                className="w-full rounded-xl bg-indigo-600 px-3 py-2 text-xs font-medium text-white transition hover:bg-indigo-500 disabled:cursor-not-allowed disabled:opacity-50">
                {busy ? tl("保存中…") : tl("保存外发配置")}
            </button>
        </div>
    );
}
