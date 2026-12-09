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

    // M1: dispatch one agent run on the task's current or an earlier stage for
    // rework (run.dispatch is async — completion shows up on refresh).
    const dispatchRun = (task: PipelineTask, stageId?: string, stageName?: string) => {
        const target = stageId ?? task.stageId;
        const isRework = target !== task.stageId;
        const isRedo = isRework || Boolean(task.runs?.[target]);
        const label = stageName ? `「${stageName}」阶段` : "这一阶段";
        setConfirmReq({
            title: isRedo ? `重新让 AI 做${label}？` : `让 AI 开始${label}？`,
            body: isRework
                ? `「${task.title}」的${label}会派给对应角色返工重做，按 token 计费；完成后再重跑当前阶段即可。`
                : `「${task.title}」会派给这一阶段的角色，按 token 计费。`,
            confirmLabel: isRedo ? "重做" : "开始",
            onConfirm: () => dispatchRunConfirmed(task, target, stageName),
        });
    };

    const dispatchRunConfirmed = (task: PipelineTask, stageId: string, stageName?: string) => {
        setBusy(`run:${task.id}:${stageId}`);
        setNotice(null);
        api.pipelineRun(task.id, stageId)
            .then((res) => {
                const s = stageName ? `（${stageName}）` : "";
                setNotice(`「${task.title}」${s}已派给 AI（${res.status === "running" ? "进行中" : res.status}）`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`「${task.title}」派工失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    // M1: outbound draft (outbound.send — the daemon only writes an .eml
    // draft, nothing is sent) and customer acceptance (outbound.accept).
    const outboundDraft = (task: PipelineTask) => {
        setBusy(`out:${task.id}`);
        setNotice(null);
        api.pipelineOutbound(task.project_id ?? task.id, "delivery-package.md")
            .then((res) => {
                setNotice(`「${task.title}」交付邮件草稿已生成，还没发出`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`「${task.title}」生成草稿失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    // M2: outbound.transmit — real send for the latest pending delivery.
    // sent=false + draft_mode=true is the normal sidecar-unavailable fallback
    // (nothing sent, no receipt): the notice must say so instead of failing.
    const transmitDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: "发给客户？",
            body: `「${task.title}」的交付邮件会真实发出；没配好 SMTP 时只保存草稿。`,
            confirmLabel: "发送",
            danger: true,
            onConfirm: () => transmitDeliveryConfirmed(task),
        });
    };

    const transmitDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`tx:${task.id}`);
        setNotice(null);
        api.pipelineTransmit(task.project_id ?? task.id)
            .then((res) => {
                setNotice(res.sent
                    ? `「${task.title}」已发给客户`
                    : `「${task.title}」还没配好外发邮箱，只保存了草稿`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`「${task.title}」发送失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    const acceptDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: "客户已确认收货？",
            body: `记录「${task.title}」客户已确认，项目随后归档，不能撤销。`,
            confirmLabel: "确认",
            danger: true,
            onConfirm: () => acceptDeliveryConfirmed(task),
        });
    };

    // M3a: project.resume — clear the budget pause overlay on the project's
    // open stage run (overlay only; the next dispatch stays operator-triggered).
    const resumeTask = (task: PipelineTask) => {
        setBusy(`res:${task.id}`);
        setNotice(null);
        api.pipelineProjectResume(task.project_id ?? task.id)
            .then((res) => {
                setNotice(`「${task.title}」已恢复，可以重新让 AI 开始`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`「${task.title}」恢复失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    const acceptDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`acc:${task.id}`);
        setNotice(null);
        api.pipelineAccept(task.project_id ?? task.id)
            .then((res) => {
                setNotice(`「${task.title}」客户确认已记录`);
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(`「${task.title}」记录确认失败：${failMsg(err)}`);
            })
            .finally(() => setBusy(null));
    };

    return { notice, setNotice, busy, setBusy, confirmReq, setConfirmReq, dispatchRun, outboundDraft, transmitDelivery, acceptDelivery, resumeTask };
}
