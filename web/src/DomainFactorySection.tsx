import { useCallback, useEffect, useRef, useState } from "react";
import { Loader2, Lock, RotateCw, Workflow } from "lucide-react";
import { api, ApiError, type PipelineSetup } from "./api";
import { Badge, Button, Card } from "./components/ui";
import { SetupError, SetupSteps } from "./pipeline/Onboarding";
import { tl } from "./i18n";

// DomainFactorySection: Setup > Pipeline. Shows the same one-click setup job the
// Pipeline page drives (GET/POST /api/pipeline/setup: engine install, control
// plane, team service) plus control-plane start/stop. A failed read shows the
// error with a retry instead of an endless "loading…", and polling keeps going
// so the card recovers on its own once the server answers again.
type View =
  | { kind: "loading" }
  | { kind: "ok"; setup: PipelineSetup }
  | { kind: "locked"; reason: string }
  | { kind: "failed"; message: string; last?: PipelineSetup };

export function DomainFactorySection() {
  const [view, setView] = useState<View>({ kind: "loading" });
  const [busy, setBusy] = useState("");
  const [actionErr, setActionErr] = useState("");
  const running = useRef(false);

  const refresh = useCallback(async () => {
    try {
      const s = await api.pipelineSetup();
      running.current = s.running;
      setView({ kind: "ok", setup: s });
    } catch (ex) {
      running.current = false;
      const e = ex as ApiError;
      if (e.status === 403) {
        setView({ kind: "locked", reason: e.message });
        return;
      }
      const message = e.message || tl("读取 Pipeline 状态失败");
      setView((v) => ({ kind: "failed", message, last: v.kind === "ok" ? v.setup : v.kind === "failed" ? v.last : undefined }));
    }
  }, []);

  // Fast poll while the setup job runs, slow otherwise; errors keep polling.
  useEffect(() => {
    let stop = false;
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      refresh().finally(() => { if (!stop) timer = setTimeout(tick, running.current ? 1500 : 10000); });
    };
    tick();
    return () => { stop = true; clearTimeout(timer); };
  }, [refresh]);

  const action = async (label: string, fn: () => Promise<unknown>) => {
    setBusy(label); setActionErr("");
    try {
      const r = await fn();
      if (r && typeof r === "object" && "steps" in r) {
        const s = r as PipelineSetup;
        running.current = s.running;
        setView({ kind: "ok", setup: s });
      } else {
        await refresh();
      }
    } catch (ex) {
      setActionErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };

  if (view.kind === "loading") {
    return (
      <div className="mx-auto max-w-4xl p-6">
        <p className="flex items-center gap-2 text-sm text-zinc-400"><Loader2 size={14} className="animate-spin" />{tl("loading…")}</p>
      </div>
    );
  }

  if (view.kind === "locked") {
    return (
      <div className="mx-auto max-w-4xl p-6">
        <Card className="flex items-center gap-3 p-4">
          <Lock size={16} className="shrink-0 text-zinc-400" />
          <div className="min-w-0 flex-1">
            <p className="font-medium">{tl("Pipeline 未开通")}</p>
            <p className="mt-1 text-xs text-zinc-500">{tl("在侧栏 Pipeline 页输入邀请码开通")}{view.reason ? ` · ${view.reason}` : ""}</p>
          </div>
        </Card>
      </div>
    );
  }

  const st = view.kind === "ok" ? view.setup : view.last;
  const status = !st ? null
    : st.running ? <Badge tone="warn">{tl("配置中")}</Badge>
      : st.error ? <Badge tone="err">{tl("异常")}</Badge>
        : st.ready ? <Badge tone="ok">{tl("就绪")}</Badge>
          : !st.enabled ? <Badge tone="warn">{tl("未配置")}</Badge>
            : <Badge tone="warn">{tl("已停止")}</Badge>;

  return (
    <div className="mx-auto max-w-4xl space-y-4 p-6">
      {view.kind === "failed" && (
        <div role="alert" className="flex items-center gap-2 rounded-xl bg-red-500/10 px-3 py-2 text-sm text-red-600 dark:text-red-400">
          <span className="min-w-0 flex-1">{tl("读取 Pipeline 状态失败")}: {view.message}</span>
          <Button variant="outline" onClick={() => action("reload", refresh)} disabled={busy !== ""}>
            {busy === "reload" ? <Loader2 size={14} className="animate-spin" /> : <RotateCw size={14} />}{tl("Retry")}
          </Button>
        </div>
      )}
      {actionErr && <p role="alert" className="rounded-xl bg-red-500/10 px-3 py-2 text-sm text-red-600 dark:text-red-400">{actionErr}</p>}
      {st && (
        <Card className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <div className="min-w-0 flex-1">
              <p className="flex items-center gap-2 font-medium">
                <Workflow size={16} /> {tl("Pipeline 引擎")} {status}
              </p>
              <p className="mt-1 text-xs text-zinc-500">
                {st.engine_version ? `v${st.engine_version}` : tl("未安装")}
                {" · "}{tl("控制面")} {st.daemon_running ? tl("运行中") : tl("已停止")}
                {" · "}{tl("执行团队服务")} {st.studio_running ? tl("运行中") : tl("未运行")}
              </p>
            </div>
            {!st.ready && (
              <Button onClick={() => action("setup", () => api.pipelineSetupStart())} disabled={busy !== "" || st.running}>
                {st.running || busy === "setup" ? <Loader2 size={14} className="animate-spin" /> : <RotateCw size={14} />}
                {st.enabled ? tl("检查并修复") : tl("一键配置")}
              </Button>
            )}
            {st.enabled && !st.running && (
              <Button variant="outline" disabled={busy !== ""}
                onClick={() => action("daemon", () => st.daemon_running ? api.pipelineDaemonStop() : api.pipelineDaemonStart())}>
                {busy === "daemon" && <Loader2 size={14} className="animate-spin" />}
                {st.daemon_running ? tl("停止控制面") : tl("启动控制面")}
              </Button>
            )}
          </div>
          {!st.ready && <SetupSteps steps={st.steps} />}
          <SetupError setup={st} />
          {st.running && (st.logs?.length ?? 0) > 0 && (
            <pre className="max-h-64 overflow-auto whitespace-pre-wrap rounded-xl bg-zinc-950 p-3 font-mono text-[10px] leading-5 text-zinc-300">
              {(st.logs ?? []).join("\n")}
            </pre>
          )}
        </Card>
      )}
    </div>
  );
}
