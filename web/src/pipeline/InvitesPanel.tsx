import { useEffect, useState } from "react";
import { Check, Copy, Crown, Link2, Loader2, Plus, Trash2 } from "lucide-react";
import { api, type PipelineIssuedInvite } from "../api";
import { Button, Input, Select } from "../components/ui";

import { tl } from "../i18n";
type Toast = (t: string, tone?: "ok" | "err" | "info") => void;

const DAYS = [
    { v: 0, get label() { return tl("长期有效"); } },
    { v: 7, get label() { return tl("7 天"); } },
    { v: 30, get label() { return tl("30 天"); } },
    { v: 90, get label() { return tl("90 天"); } },
    { v: 365, get label() { return tl("1 年"); } },
];

// Clipboard API needs a secure context; fall back to a hidden textarea so
// copying also works over plain-http LAN addresses.
export async function copyText(text: string): Promise<boolean> {
    try {
        if (navigator.clipboard && window.isSecureContext) {
            await navigator.clipboard.writeText(text);
            return true;
        }
    } catch { /* fall through */ }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.cssText = "position:fixed;top:0;left:0;opacity:0";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand("copy"); } catch { ok = false; }
    ta.remove();
    return ok;
}

const fmtDate = (sec: number) => {
    const d = new Date(sec * 1000);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};
const inviteLink = (code: string) => `${window.location.origin}/?pipeline_invite=${encodeURIComponent(code)}`;

function CopyBtn({ text, label, icon, toast }: { text: string; label: string; icon: "code" | "link"; toast: Toast }) {
    const [done, setDone] = useState(false);
    const Icon = done ? Check : icon === "link" ? Link2 : Copy;
    return (
        <button type="button"
            onClick={() => copyText(text).then((ok) => {
                if (!ok) { toast(tl("复制失败，请长按邀请码手动复制"), "err"); return; }
                setDone(true);
                setTimeout(() => setDone(false), 1400);
            })}
            className={`inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs transition ${done ? "text-emerald-600 dark:text-emerald-400" : "text-zinc-500 hover:bg-zinc-100 hover:text-zinc-800 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"}`}>
            <Icon size={13} className={done ? "[animation:pl-pop_.3s_ease-out]" : ""} />{done ? tl("已复制") : label}
        </button>
    );
}

function CodeBox({ code }: { code: string }) {
    return (
        <code className="block select-all break-all rounded-lg bg-zinc-50 px-2.5 py-2 font-mono text-[12px] leading-relaxed text-zinc-700 dark:bg-zinc-800/60 dark:text-zinc-300">
            {code}
        </code>
    );
}

export default function InvitesPanel({ toast }: { toast: Toast }) {
    const [self, setSelf] = useState("");
    const [items, setItems] = useState<PipelineIssuedInvite[] | null>(null);
    const [name, setName] = useState("");
    const [days, setDays] = useState(0);
    const [busy, setBusy] = useState(false);
    const [fresh, setFresh] = useState<string | null>(null);
    const [confirmDel, setConfirmDel] = useState<string | null>(null);

    useEffect(() => {
        api.pipelineInvites()
            .then((r) => { setSelf(r.self); setItems(r.items ?? []); })
            .catch((e: unknown) => { setItems([]); toast(e instanceof Error ? e.message : String(e), "err"); });
    }, []); // eslint-disable-line react-hooks/exhaustive-deps

    const create = () => {
        setBusy(true);
        api.pipelineInviteCreate(name.trim(), days)
            .then(async (it) => {
                setItems((xs) => [it, ...(xs ?? [])]);
                setFresh(it.id);
                setName("");
                toast(await copyText(it.code) ? tl("已生成并复制邀请码") : tl("已生成"), "ok");
            })
            .catch((e: unknown) => toast(e instanceof Error ? e.message : String(e), "err"))
            .finally(() => setBusy(false));
    };

    const remove = (id: string) => {
        if (confirmDel !== id) { setConfirmDel(id); setTimeout(() => setConfirmDel((c) => (c === id ? null : c)), 3000); return; }
        api.pipelineInviteDelete(id)
            .then(() => { setItems((xs) => (xs ?? []).filter((x) => x.id !== id)); setConfirmDel(null); })
            .catch((e: unknown) => toast(e instanceof Error ? e.message : String(e), "err"));
    };

    if (items === null) return <div className="flex items-center gap-2 text-sm text-zinc-500"><Loader2 size={15} className="animate-spin" />{tl("读取邀请码…")}</div>;

    return (
        <div className="space-y-4">
            <form className="grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:grid-cols-[minmax(0,1fr)_auto_auto]" onSubmit={(e) => { e.preventDefault(); create(); }}>
                <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={tl("给谁用（选填）")} maxLength={40} className="col-span-2 sm:col-span-1" />
                <Select value={days} onChange={(e) => setDays(Number(e.target.value))} className="pr-8">
                    {DAYS.map((d) => <option key={d.v} value={d.v}>{d.label}</option>)}
                </Select>
                <Button type="submit" disabled={busy}>{busy ? <Loader2 size={15} className="animate-spin" /> : <Plus size={15} />}{tl("生成普通邀请码")}</Button>
            </form>

            {items.length > 0 && (
                <ul className="space-y-2">
                    {items.map((it) => {
                        const expired = !!it.expires && it.expires * 1000 < Date.now();
                        return (
                            <li key={it.id} className={`rounded-xl border p-3 transition ${fresh === it.id ? "border-indigo-300 ring-2 ring-indigo-500/20 [animation:pl-rise_.35s_ease-out] dark:border-indigo-700" : "border-zinc-200/80 dark:border-zinc-800"}`}>
                                <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1">
                                    <span className="text-sm font-medium text-zinc-800 dark:text-zinc-200">{it.name || tl("普通邀请码")}</span>
                                    <span className={`text-xs ${expired ? "text-red-500" : "text-zinc-400"}`}>
                                        {fmtDate(it.created)} {tl("生成 ·")} {it.expires ? (expired ? tl("已过期") : tl("有效期至 {0}", fmtDate(it.expires))) : tl("长期有效")}
                                    </span>
                                    <div className="ml-auto flex items-center">
                                        <CopyBtn text={it.code} label={tl("复制邀请码")} icon="code" toast={toast} />
                                        <CopyBtn text={inviteLink(it.code)} label={tl("复制链接")} icon="link" toast={toast} />
                                        <button type="button" onClick={() => remove(it.id)} title={tl("从列表移除；已发出的码在有效期内仍然可用")}
                                            className={`inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs transition ${confirmDel === it.id ? "bg-red-50 text-red-600 dark:bg-red-950/40 dark:text-red-400" : "text-zinc-400 hover:bg-zinc-100 hover:text-red-500 dark:hover:bg-zinc-800"}`}>
                                            <Trash2 size={13} />{confirmDel === it.id ? tl("确认删除") : ""}
                                        </button>
                                    </div>
                                </div>
                                <CodeBox code={it.code} />
                            </li>
                        );
                    })}
                </ul>
            )}

            {self && (
                <details className="group rounded-xl border border-amber-200/80 bg-amber-50/40 p-3 dark:border-amber-900/60 dark:bg-amber-950/20">
                    <summary className="flex cursor-pointer list-none items-center gap-2 text-sm text-zinc-700 dark:text-zinc-300">
                        <Crown size={15} className="text-amber-500" />{tl("本机超级邀请码")}
                        <span className="ml-auto text-xs text-zinc-400 group-open:hidden">{tl("展开")}</span>
                    </summary>
                    <div className="mt-2 space-y-1">
                        <CodeBox code={self} />
                        <div className="flex justify-end">
                            <CopyBtn text={self} label={tl("复制超级邀请码")} icon="code" toast={toast} />
                        </div>
                    </div>
                </details>
            )}
        </div>
    );
}
