import { useState } from "react";
import { FileSearch, Loader2, PackageCheck, ShieldAlert } from "lucide-react";
import { api, type BusinessRPCRes } from "../api";
import { Badge, Button, Card } from "../components/ui";
import { tl } from "../i18n";
import {
    OPERATION_KEYS,
    bindFromLookup,
    bindingStates,
    deliveryAllowed,
    presentationFields,
    formalSubmit,
    freezeG3,
    recordArtifactUpload,
    recordDispute,
    recordVerification,
    type G3Binding,
} from "./production";

// Task 20: independent G3 verification workbench. The daemon's production
// lookup is rendered verbatim; the binding logic here only prevents invalid
// human actions. Artifact upload targets the local artifact store — this
// panel never performs external delivery or notification.

function Field(props: { label: string; value: string; onChange: (v: string) => void }) {
    return (
        <label className="flex flex-col gap-1 text-xs text-zinc-500 dark:text-zinc-400">
            {props.label}
            <input
                className="rounded-lg border border-zinc-200/80 bg-white px-3 py-1.5 text-sm text-zinc-800 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200"
                value={props.value}
                onChange={(e) => props.onChange(e.target.value)}
            />
        </label>
    );
}

function BindingRow({ label, value }: { label: string; value: string }) {
    return (
        <div className="flex gap-2 text-xs">
            <span className="w-40 shrink-0 text-zinc-500 dark:text-zinc-400">{label}</span>
            <span className="break-all font-mono text-zinc-800 dark:text-zinc-200">{value || tl("（缺失）")}</span>
        </div>
    );
}

export default function ProductionVerification() {
    const [tenant, setTenant] = useState("default");
    const [runId, setRunId] = useState("");
    const [busy, setBusy] = useState(false);
    const [err, setErr] = useState("");
    const [lookup, setLookup] = useState<BusinessRPCRes | null>(null);
    const [g3, setG3] = useState<G3Binding | null>(null);
    const [approvedBy, setApprovedBy] = useState("operator");

    const load = async () => {
        setBusy(true);
        setErr("");
        try {
            const res = await api.businessProductionLookup(tenant, runId);
            setLookup(res);
            setG3(bindFromLookup(res as { manifest?: Record<string, unknown> }));
        } catch (e) {
            setLookup(null);
            setG3(null);
            setErr((e as Error).message);
        } finally {
            setBusy(false);
        }
    };

    const recordPass = () => {
        if (!g3) return;
        setErr("");
        try {
            setG3(recordVerification(g3, {
                status: "pass",
                evidence: [{ case: tl("独立验收用例重跑"), result: "pass", logRef: runId }],
            }));
        } catch (e) {
            setErr((e as Error).message);
        }
    };

    return (
        <Card className="space-y-4 p-4">
            <div className="flex flex-wrap items-end gap-3">
                <div className="w-40">
                    <Field label={tl("租户 ID")} value={tenant} onChange={setTenant} />
                </div>
                <div className="w-56">
                    <Field label={tl("运行 ID")} value={runId} onChange={setRunId} />
                </div>
                <Button disabled={busy || !runId} onClick={load}>
                    {busy ? <Loader2 size={14} className="animate-spin" /> : <FileSearch size={14} />} {tl("加载生产登记")}
                </Button>
            </div>
            {err && <p className="text-xs text-red-600 dark:text-red-400">{err}</p>}
            {lookup && (() => {
                const states = bindingStates(lookup as Record<string, unknown>);
                return (
                    (states.unsupportedExecutor || states.ownershipMissing) && (
                        <div className="flex flex-wrap gap-2">
                            {states.unsupportedExecutor && <Badge tone="warn">{tl("执行器不支持")}</Badge>}
                            {states.ownershipMissing && <Badge tone="err">{tl("所有权缺失")}</Badge>}
                        </div>
                    )
                );
            })()}
            {g3 && (
                <div className="space-y-3 rounded-xl border border-zinc-200/80 p-3 dark:border-zinc-800">
                    <p className="text-sm font-medium text-zinc-700 dark:text-zinc-300">{tl("G3 绑定")}</p>
                    <BindingRow label={tl("SOW 哈希")} value={g3.sowHash} />
                    <BindingRow label={tl("构建 ID")} value={g3.buildId} />
                    <BindingRow label={tl("验证哈希")} value={g3.verificationHash} />
                    <BindingRow label={tl("工件哈希")} value={g3.artifactHash} />
                    <div className="flex flex-wrap items-center gap-2">
                        <Badge tone={g3.acceptancePass ? "ok" : "neutral"}>
                            {g3.acceptancePass ? tl("验收通过") : tl("验收未通过")}
                        </Badge>
                        <Badge tone={g3.deliveryReady ? "ok" : "neutral"}>
                            {g3.deliveryReady ? tl("可交付") : tl("不可交付")}
                        </Badge>
                        {g3.frozen && <Badge tone="neutral">{tl("已批准")}</Badge>}
                        {g3.disputed && <Badge tone="warn">{tl("争议中（只读对账）")}</Badge>}
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        <div className="w-32">
                            <Field label={tl("批准人")} value={approvedBy} onChange={setApprovedBy} />
                        </div>
                        <Button variant="outline" disabled={!g3.acceptancePass || g3.frozen} onClick={() => setG3(freezeG3(g3, approvedBy))}>
                            <PackageCheck size={14} /> {tl("批准（冻结字节）")}
                        </Button>
                        <Button variant="outline" disabled={!g3.frozen || g3.artifactReceipts.length > 0} onClick={() => setG3(recordArtifactUpload(g3, runId))}>
                            {tl("上传工件（本地库）")}
                        </Button>
                        <Button variant="outline" disabled={!deliveryAllowed(g3)} onClick={() => {
                            try {
                                setG3(formalSubmit(g3, `${OPERATION_KEYS.submit}:${runId}`));
                                setErr("");
                            } catch (e) {
                                setErr(e instanceof Error ? e.message : String(e));
                            }
                        }}>
                            {tl("正式提交")}
                        </Button>
                        <Button variant="outline" disabled={g3.disputed} onClick={() => setG3(recordDispute(g3, runId))}>
                            <ShieldAlert size={14} /> {tl("冻结交付（争议）")}
                        </Button>
                        <Button variant="outline" disabled={g3.acceptancePass || g3.frozen} onClick={recordPass}>
                            {tl("登记独立验收通过")}
                        </Button>
                    </div>
                    <p className="text-xs text-zinc-500 dark:text-zinc-400">
                        {tl("工件上传、正式提交、通知为三个独立操作键；构建与测试成功不授予任何一项。")}
                    </p>
                </div>
            )}
            {lookup && presentationFields(lookup as Record<string, unknown>).length > 0 && (
                <div className="space-y-1 rounded-xl border border-zinc-200/80 bg-zinc-50 p-3 text-xs dark:border-zinc-800 dark:bg-zinc-900">
                    <p className="font-medium text-zinc-600 dark:text-zinc-300">{tl("SOW 差异 / 验收矩阵 / 商务与合规")}</p>
                    {presentationFields(lookup as Record<string, unknown>).map((r) => (
                        <div key={r.key} className="flex gap-2">
                            <span className="w-44 shrink-0 font-mono text-zinc-500 dark:text-zinc-400">{r.key}</span>
                            <span className="break-all whitespace-pre-wrap font-mono text-zinc-800 dark:text-zinc-200">{r.value}</span>
                        </div>
                    ))}
                </div>
            )}
            {lookup && (
                <div className="space-y-1 rounded-xl border border-zinc-200/80 bg-zinc-50 p-3 text-xs dark:border-zinc-800 dark:bg-zinc-900">
                    <p className="font-medium text-zinc-600 dark:text-zinc-300">{tl("生产登记（守护进程原文）")}</p>
                    {Object.entries(lookup).map(([k, v]) => (
                        <div key={k} className="flex gap-2">
                            <span className="w-44 shrink-0 font-mono text-zinc-500 dark:text-zinc-400">{k}</span>
                            <span className="break-all font-mono text-zinc-800 dark:text-zinc-200">{JSON.stringify(v)}</span>
                        </div>
                    ))}
                </div>
            )}
        </Card>
    );
}
