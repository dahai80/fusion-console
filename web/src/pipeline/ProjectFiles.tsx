import { useEffect, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Check, Copy, Download, ExternalLink, FileCode2, FileImage, FileText, Folder, Loader2, Maximize2, Play, X } from "lucide-react";
import { api, type PipelineFile, type PipelineFilesRes } from "../api";

import { tl } from "../i18n";
// What a pipeline project actually produced: where it lives on disk, the
// runnable product (if any) playing right in the drawer, and every file
// openable in place. Reloads whenever `refreshKey` changes (a stage run
// finished, the task moved on).

const kindIcon = (k: PipelineFile["kind"]) => (k === "html" || k === "code" || k === "data" ? FileCode2 : k === "image" ? FileImage : FileText);

export function fmtSize(n: number): string {
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function useProjectFiles(code: string, refreshKey: string) {
    const [res, setRes] = useState<PipelineFilesRes | null>(null);
    const [failed, setFailed] = useState(false);
    useEffect(() => {
        let alive = true;
        setFailed(false);
        api.pipelineFiles(code).then((r) => alive && setRes(r)).catch(() => alive && setFailed(true));
        return () => { alive = false; };
    }, [code, refreshKey]);
    return { res, failed };
}

/** Resolve a stage doc name (e.g. "delivery-plan") to its file, if written. */
export function docFile(res: PipelineFilesRes | null, doc: string): PipelineFile | undefined {
    return res?.files.find((f) => f.path === `docs/${doc}` || f.path === `docs/${doc}.md`);
}

type Props = {
    code: string;
    res: PipelineFilesRes | null;
    failed: boolean;
    expectProduct: boolean;
    onOpen: (f: PipelineFile) => void;
};

export default function ProjectFiles({ code, res, failed, expectProduct, onOpen }: Props) {
    const [copied, setCopied] = useState(false);
    if (failed) return null;
    if (!res) return <Loader2 size={14} className="animate-spin text-zinc-400" />;
    const preview = res.preview ? res.files.find((f) => f.path === res.preview) : undefined;
    const copy = () => {
        navigator.clipboard?.writeText(res.dir).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1400); }).catch(() => undefined);
    };

    return (
        <section className="space-y-2.5">
            <div className="flex items-center gap-2">
                <h3 className="text-xs font-medium text-zinc-500">{tl("产出")}</h3>
                <button type="button" onClick={copy} title={tl("{0}\n点击复制路径", res.dir)}
                    className="group ml-auto flex min-w-0 max-w-[75%] items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-[11px] text-zinc-400 transition-colors hover:bg-zinc-100 hover:text-zinc-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200">
                    <Folder size={12} className="shrink-0" />
                    <span className="truncate [direction:rtl]">{res.dir}</span>
                    {copied ? <Check size={12} className="shrink-0 text-emerald-500" /> : <Copy size={12} className="shrink-0 opacity-0 transition-opacity group-hover:opacity-100" />}
                </button>
            </div>

            {preview ? (
                <div className="overflow-hidden rounded-xl border border-zinc-200 bg-zinc-50 [animation:pl-fade_.3s_ease-out] dark:border-zinc-800 dark:bg-zinc-950">
                    <div className="flex items-center gap-2 border-b border-zinc-200/70 px-3 py-1.5 dark:border-zinc-800">
                        <Play size={12} className="text-indigo-500" />
                        <span className="truncate font-mono text-xs text-zinc-600 dark:text-zinc-300">{preview.path}</span>
                        <button type="button" onClick={() => onOpen(preview)} className="ml-auto rounded p-1 text-zinc-400 hover:bg-zinc-200/60 hover:text-zinc-700 dark:hover:bg-zinc-800" title={tl("全屏")} aria-label={tl("全屏预览")}><Maximize2 size={13} /></button>
                    </div>
                    <iframe key={preview.mtime} src={api.pipelineFileUrl(code, preview.path)} title={tl("成品预览")} sandbox="allow-scripts allow-pointer-lock"
                        className="block h-72 w-full bg-white" />
                </div>
            ) : expectProduct && (
                <div className="rounded-lg border border-dashed border-amber-300 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:text-amber-400">{tl("还没有可运行的成品，只有文档")}</div>
            )}

            {res.files.length > 0 && (
                <ul className="divide-y divide-zinc-100 overflow-hidden rounded-xl border border-zinc-100 dark:divide-zinc-800 dark:border-zinc-800">
                    {res.files.map((f) => {
                        const Icon = kindIcon(f.kind);
                        return (
                            <li key={f.path} className="flex items-center hover:bg-indigo-50/60 dark:hover:bg-indigo-950/20">
                                <button type="button" onClick={() => onOpen(f)} title={f.path}
                                    className="flex min-w-0 flex-1 items-center gap-2 px-3 py-1.5 text-left text-xs transition-colors">
                                    <Icon size={13} className={f.kind === "html" ? "text-indigo-500" : "text-zinc-400"} />
                                    <span className="min-w-0 flex-1 truncate text-zinc-700 dark:text-zinc-300">{f.path}</span>
                                    <span className="shrink-0 font-mono text-[11px] text-zinc-400">{fmtSize(f.size)}</span>
                                </button>
                                <a href={api.pipelineFileUrl(code, f.path, true)} download={f.path.split("/").pop() || undefined}
                                    className="mr-1.5 shrink-0 rounded-md p-1 text-zinc-400 hover:bg-zinc-200/70 hover:text-indigo-600 dark:hover:bg-zinc-800 dark:hover:text-indigo-400"
                                    title={tl("下载 {0}", f.path)} aria-label={tl("下载 {0}", f.path)}>
                                    <Download size={13} />
                                </a>
                            </li>
                        );
                    })}
                </ul>
            )}
        </section>
    );
}

/** Full-screen viewer: html runs sandboxed, images inline, md rendered, the rest as text. */
export function FileViewer({ code, file, onClose }: { code: string; file: PipelineFile; onClose: () => void }) {
    const url = api.pipelineFileUrl(code, file.path);
    const downloadUrl = api.pipelineFileUrl(code, file.path, true);
    const fileName = file.path.split("/").pop() || file.path;
    const [text, setText] = useState<string | null>(null);
    const [err, setErr] = useState("");
    const textual = file.kind === "doc" || file.kind === "code" || file.kind === "data";

    useEffect(() => {
        if (!textual) return;
        let alive = true;
        setText(null);
        setErr("");
        fetch(url, { credentials: "same-origin" })
            .then(async (r) => { if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error ?? `HTTP ${r.status}`); return r.text(); })
            .then((t) => alive && setText(t))
            .catch((e: Error) => alive && setErr(e.message));
        return () => { alive = false; };
    }, [url, textual]);

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
        window.addEventListener("keydown", onKey);
        return () => window.removeEventListener("keydown", onKey);
    }, [onClose]);

    const isMd = /\.(md|markdown)$/i.test(file.path);
    return (
        <div className="fixed inset-0 z-[60] flex items-stretch justify-center bg-zinc-950/40 p-0 [animation:pl-fade_.18s_ease-out] md:items-center md:p-8" onClick={onClose}>
            <div className="flex h-full w-full max-w-5xl flex-col overflow-hidden bg-white shadow-2xl [animation:pl-up_.24s_cubic-bezier(.2,.8,.2,1)] dark:bg-zinc-900 md:h-[88vh] md:rounded-2xl" onClick={(e) => e.stopPropagation()}>
                <div className="flex items-center gap-2 border-b border-zinc-100 px-4 py-2.5 dark:border-zinc-800">
                    <span className="min-w-0 flex-1 truncate font-mono text-sm text-zinc-800 dark:text-zinc-200">{file.path}</span>
                    <a href={downloadUrl} download={fileName} className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-indigo-600 hover:bg-indigo-50 dark:text-indigo-400 dark:hover:bg-indigo-950/40" title={tl("下载附件")} aria-label={tl("下载附件")}><Download size={14} />{tl("下载")}</a>
                    <a href={url} target="_blank" rel="noreferrer" className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-100 hover:text-zinc-700 dark:hover:bg-zinc-800" title={tl("新标签打开")} aria-label={tl("新标签打开")}><ExternalLink size={15} /></a>
                    <button type="button" onClick={onClose} className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-800" aria-label={tl("关闭")}><X size={16} /></button>
                </div>
                <div className="min-h-0 flex-1 overflow-auto">
                    {file.kind === "html" ? (
                        <iframe src={url} title={file.path} sandbox="allow-scripts allow-pointer-lock" className="h-full w-full bg-white" />
                    ) : file.kind === "image" ? (
                        <div className="flex h-full items-center justify-center p-6"><img src={url} alt={file.path} className="max-h-full max-w-full" /></div>
                    ) : !textual ? (
                        <div className="flex h-full flex-col items-center justify-center gap-3 p-8 text-center text-sm text-zinc-500">
                            <FileText size={28} className="text-zinc-400" />
                            <p className="font-mono text-xs text-zinc-600 dark:text-zinc-300">{fileName} · {fmtSize(file.size)}</p>
                            <a href={downloadUrl} download={fileName} className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-indigo-500">
                                <Download size={14} />{tl("下载附件")}
                            </a>
                        </div>
                    ) : err ? (
                        <div className="p-6 text-sm text-red-600">{err}</div>
                    ) : text === null ? (
                        <div className="p-6"><Loader2 size={16} className="animate-spin text-zinc-400" /></div>
                    ) : isMd ? (
                        <div className="md mx-auto max-w-3xl px-6 py-5 text-sm leading-relaxed text-zinc-800 dark:text-zinc-200"><ReactMarkdown remarkPlugins={[remarkGfm]}>{text}</ReactMarkdown></div>
                    ) : (
                        <pre className="whitespace-pre-wrap break-words px-5 py-4 font-mono text-xs leading-relaxed text-zinc-800 dark:text-zinc-200">{text}</pre>
                    )}
                </div>
            </div>
        </div>
    );
}
