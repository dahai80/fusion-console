import { useState } from "react";
import { api } from "../api";
import type { ConfirmRequest } from "../components/ui";
import type { PipelineTask } from "./config";

import { tl } from "../i18n";
const failMsg = (err: unknown): string => (err instanceof Error ? err.message : String(err));

// usePipelineActions: the run-mode mutations of the pipeline page — outbound
// draft / transmit / accept and project resume — plus the shared notice /
// busy / confirm surfaces they render through (Task 8 extraction; the gate
// act() stays in PipelinePage because it reads the quote-price input). Run
// dispatch is retired (2026-12-29): the cowork ring drives agent-studio
// members directly.
export function usePipelineActions(refresh: () => void) {
    const [notice, setNotice] = useState<string | null>(null);
    const [busy, setBusy] = useState<string | null>(null);
    const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);

    // M1: outbound draft (outbound.send — the daemon only writes an .eml
    // draft, nothing is sent) and customer acceptance (outbound.accept).
    const outboundDraft = (task: PipelineTask) => {
        setBusy(`out:${task.id}`);
        setNotice(null);
        api.pipelineOutbound(task.project_id ?? task.id, "delivery-package.md")
            .then((res) => {
                setNotice(tl("「{0}」交付邮件草稿已生成，还没发出", task.title));
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(tl("「{0}」生成草稿失败：{1}", task.title, failMsg(err)));
            })
            .finally(() => setBusy(null));
    };

    // M2: outbound.transmit — real send for the latest pending delivery.
    // sent=false + draft_mode=true is the normal sidecar-unavailable fallback
    // (nothing sent, no receipt): the notice must say so instead of failing.
    const transmitDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: tl("发给客户？"),
            body: tl("「{0}」的交付邮件会真实发出；没配好 SMTP 时只保存草稿。", task.title),
            confirmLabel: tl("发送"),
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
                    ? tl("「{0}」已发给客户", task.title)
                    : tl("「{0}」还没配好外发邮箱，只保存了草稿", task.title));
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(tl("「{0}」发送失败：{1}", task.title, failMsg(err)));
            })
            .finally(() => setBusy(null));
    };

    const acceptDelivery = (task: PipelineTask) => {
        setConfirmReq({
            title: tl("客户已确认收货？"),
            body: tl("记录「{0}」客户已确认，项目随后归档，不能撤销。", task.title),
            confirmLabel: tl("确认"),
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
                setNotice(tl("「{0}」已恢复", task.title));
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(tl("「{0}」恢复失败：{1}", task.title, failMsg(err)));
            })
            .finally(() => setBusy(null));
    };

    const acceptDeliveryConfirmed = (task: PipelineTask) => {
        setBusy(`acc:${task.id}`);
        setNotice(null);
        api.pipelineAccept(task.project_id ?? task.id)
            .then((res) => {
                setNotice(tl("「{0}」客户确认已记录", task.title));
                refresh();
            })
            .catch((err: unknown) => {
                setNotice(tl("「{0}」记录确认失败：{1}", task.title, failMsg(err)));
            })
            .finally(() => setBusy(null));
    };

    return { notice, setNotice, busy, setBusy, confirmReq, setConfirmReq, outboundDraft, transmitDelivery, acceptDelivery, resumeTask };
}
