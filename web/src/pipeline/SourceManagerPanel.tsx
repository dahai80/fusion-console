import { useState } from "react";
import { FolderSync, Mail, MessageSquare, Plus, Trash2, Upload } from "lucide-react";
import { sourceKindMeta, type SourceConfig, type SourceKind } from "./config";

type SourceManagerProps = {
    sources: SourceConfig[];
    onChange: (next: SourceConfig[], note: string) => void;
};

export default function SourceManagerPanel({ sources, onChange }: SourceManagerProps) {
    const [open, setOpen] = useState(false);
    const [kind, setKind] = useState<SourceKind>("email");
    const [account, setAccount] = useState("");
    const [secret, setSecret] = useState("");
    const [path, setPath] = useState("");
    const icons: Record<SourceKind, typeof Mail> = { chat: MessageSquare, upload: Upload, email: Mail, folder: FolderSync };
    const valid = kind === "email"
        ? account.trim() !== "" && secret.trim() !== ""
        : kind === "folder" ? path.trim() !== "" : true;

    const submit = () => {
        if (!valid) return;
        onChange(sources, `需求源为只读 — M2 开放运行时注册（需 adapter 探针），${sourceKindMeta[kind].label} 暂不可添加`);
        setAccount(""); setSecret(""); setPath(""); setOpen(false);
    };

    const remove = (src: SourceConfig) => {
        onChange(sources, `需求源为只读 — M2 开放运行时注销（需 adapter 探针），${src.name} 暂不可移除`);
    };

    return (
        <div>
            <div className="flex items-center justify-between">
                <div className="text-xs font-medium text-zinc-500">需求源（{sources.length}）</div>
                <button type="button" onClick={() => setOpen(!open)} className="inline-flex items-center gap-1 text-xs font-medium text-indigo-500 hover:text-indigo-400">
                    <Plus size={12} />{open ? "收起" : "添加需求源"}
                </button>
            </div>
            <div className="mt-1.5 space-y-1.5">
                {sources.length === 0 && <div className="text-xs text-zinc-400">无 — 至少配置一个源，P1 才能就绪</div>}
                {sources.map((src) => {
                    const Icon = icons[src.kind];
                    return (
                        <div key={src.id} className="flex items-start gap-2 rounded-xl border border-zinc-200/80 px-2.5 py-2 dark:border-zinc-800">
                            <Icon size={14} className="mt-0.5 text-zinc-400" />
                            <div className="min-w-0 flex-1">
                                <div className="flex items-center gap-2">
                                    <span className="truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">{src.name}</span>
                                    <span className={`rounded-lg px-1.5 py-0.5 text-xs ${sourceKindMeta[src.kind].cls}`}>{sourceKindMeta[src.kind].label}</span>
                                </div>
                                <div className="mt-0.5 text-xs text-zinc-500">{src.detail}</div>
                            </div>
                            <button type="button" onClick={() => remove(src)} title="移除需求源" className="text-zinc-300 hover:text-red-500 dark:text-zinc-600">
                                <Trash2 size={13} />
                            </button>
                        </div>
                    );
                })}
            </div>
            {open && (
                <div className="mt-2 space-y-2 rounded-xl border border-indigo-200/60 bg-indigo-50/40 px-3 py-2.5 dark:border-indigo-900 dark:bg-indigo-950/30">
                    <div className="flex flex-wrap gap-1.5">
                        {(Object.keys(sourceKindMeta) as SourceKind[]).map((k) => (
                            <button key={k} type="button" onClick={() => setKind(k)}
                                className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${kind === k ? "bg-indigo-600 text-white" : "bg-white text-zinc-600 hover:bg-zinc-100 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:bg-zinc-800"}`}>
                                {sourceKindMeta[k].label}
                            </button>
                        ))}
                    </div>
                    {kind === "email" && (
                        <>
                            <div className="grid grid-cols-2 gap-2">
                                <input value={account} onChange={(e) => setAccount(e.target.value)} placeholder="邮箱用户名（地址）"
                                    className="rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                                <input type="password" value={secret} onChange={(e) => setSecret(e.target.value)} placeholder="密码 / 授权码"
                                    className="rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                            </div>
                            <div className="text-xs text-zinc-500">凭证只写 keychain，不落配置文件；每个账号一个独立需求源，可重复添加多个。</div>
                        </>
                    )}
                    {kind === "folder" && (
                        <>
                            <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="文件夹路径，如 ~/leads/inbox/"
                                className="w-full rounded-lg border border-zinc-200/80 bg-white px-2.5 py-1.5 text-sm dark:border-zinc-700 dark:bg-zinc-900" />
                            <div className="text-xs text-zinc-500">异步同步：目录里新文件定时扫描入队，content-hash 去重。</div>
                        </>
                    )}
                    {kind === "chat" && <div className="text-xs text-zinc-500">聊天对话框直接录入需求，无需额外凭证；开启即用。</div>}
                    {kind === "upload" && <div className="text-xs text-zinc-500">控制台上传需求文档 / 附件，content-hash 去重；开启即用。</div>}
                    <div className="flex gap-2">
                        <button type="button" onClick={submit} disabled={!valid}
                            className={`rounded-lg px-3 py-1.5 text-xs font-medium ${valid ? "bg-indigo-600 text-white hover:bg-indigo-500" : "cursor-not-allowed bg-zinc-100 text-zinc-400 dark:bg-zinc-800"}`}>
                            添加
                        </button>
                        <button type="button" onClick={() => setOpen(false)}
                            className="rounded-lg border border-zinc-200/80 px-3 py-1.5 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800">取消</button>
                    </div>
                </div>
            )}
        </div>
    );
}
