import { useState } from "react";
import { api } from "../api";
import type { ConfirmRequest } from "../components/ui";
import type { PipelineTask } from "./config";

const failMsg = (err: unknown): string => (err instanceof Error ? err.message : String(err));

// usePipelineActions: the run-mode mutations of the pipeline page — gate
// notices, dispatch (run.dispatch), outbound draft / transmit / accept and
// project resume — plus the shared notice / busy / confirm surfaces they
// render through (Task 8 extraction; the gate act() stays in PipelinePage
// because it reads the quote-price input).
export function usePipelineActions(refresh: () => void) {
    const [notice, setNotice] = useState<string | null>(null);
    const [busy, setBusy] = useState<string | null>(null);
    const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);

    // M1: dispatch one agent run on the task's current stage (run.dispatch is
    // async — the notice reports the queued run, completion shows up on refresh).
    const dispatchRun = (task: PipelineTask) => {
        setConfirmReq({
            title: "确认派工",
            body: `${task.id} 在 ${task.stageId} 阶段启动一次 agent 运行？`,
            confirmLabel: "派工",
            onConfirm: () => dispatchRunConfirmed(task),
        });
    };

    const dispatchRunConfirmed = (task: PipelineTask) => {
        setBusy(`run:${task.id}`);
        setNotice(`${task.id} 派工中…`);
        api.pipelineRun(task.id, task.stageId)
            .then((res) => {
                setNotice(`${task.id} 已派工 · run ${res.run_id}（${res.status}）— 完成状态随刷新更新`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 派工失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    // M1: outbound draft (outbound.send — the daemon only writes an .eml
    // draft, nothing is sent) and customer acceptance (outbound.accept).
    const outboundDraft = (task: PipelineTask) => {
        setBusy(`out:${task.id}`);
        setNotice(`${task.id} 出库草稿生成中…`);
        api.pipelineOutbound(task.project_id ?? task.id, "delivery-package.md")
            .then((res) => {
                setNotice(`${task.id} 出库草稿已生成：${res.draft_path}（未发送 · sha256 ${res.package_hash.slice(0, 12)}…）`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 出库草稿失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    // M2: outbound.transmit — real send for the latest pending delivery.
    // sent=false + draft_mode=true is the normal sidecar-unavailable fallback
    // (nothing sent, no receipt): the notice must say so instead of failing.
    const transmitDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: "确认外发",
            body: `${task.id} 的交付包将经 sidecar 真实发送？`,
            confirmLabel: "外发",
            danger: true,
            onConfirm: () => transmitDeliveryConfirmed(task),
        });
    };

    const transmitDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`tx:${task.id}`);
        setNotice(`${task.id} 外发中…`);
        api.pipelineTransmit(task.project_id ?? task.id)
            .then((res) => {
                setNotice(res.sent
                    ? `${task.id} 已外发 · delivery ${res.delivery_id}${res.message_id ? ` · ${res.message_id}` : ""}`
                    : `${task.id} 外发通道不可用，保持草稿模式（未发送 · delivery ${res.delivery_id}）`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 外发失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    const acceptDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: "确认验收",
            body: `记录 ${task.id} 的客户收货确认？该操作不可撤销。`,
            confirmLabel: "验收",
            danger: true,
            onConfirm: () => acceptDeliveryConfirmed(task),
        });
    };

    // M3a: project.resume — clear the budget pause overlay on the project's
    // open stage run (overlay only; the next dispatch stays operator-triggered).
    const resumeTask = (task: PipelineTask) => {
        setBusy(`res:${task.id}`);
        setNotice(`${task.id} 恢复中…`);
        api.pipelineProjectResume(task.project_id ?? task.id)
            .then((res) => {
                setNotice(`${task.id} 已恢复 · ${res.stage} 回到 ${res.state} — 派工需手动触发`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 恢复失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    const acceptDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`acc:${task.id}`);
        setNotice(`${task.id} 验收确认中…`);
        api.pipelineAccept(task.project_id ?? task.id)
            .then((res) => {
                setNotice(`${task.id} 验收已记录 · ${res.delivery_id ?? "delivery"}${res.accepted_at ? ` · ${res.accepted_at}` : ""}`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`${task.id} 验收失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    return { notice, setNotice, busy, setBusy, confirmReq, setConfirmReq, dispatchRun, outboundDraft, transmitDelivery, acceptDelivery, resumeTask };
}
