import { useCallback, useEffect, useRef, useState } from "react";
import { Download, Workflow } from "lucide-react";
import { api, type FactoryAIInstallStatus } from "./api";
import { Badge, Button, Card } from "./components/ui";

// FactoryAISection: the factory-ai delivery-pipeline daemon (UDS JSON-RPC)
// that backs the Pipeline page. Mirrors the Knowledge Base card: probe
// /api/pipeline/install/status, one-click install (auto / workspace /
// PyPI / Homebrew) with a live log, then start/stop via the daemon routes.
// Installing or starting here is what turns the Pipeline page from demo
// data into the live daemon.
export function FactoryAISection() {
  const [st, setSt] = useState<FactoryAIInstallStatus | null>(null);
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  const logRef = useRef<HTMLPreElement>(null);

  const refresh = useCallback(async () => {
    try {
      setSt(await api.factoryAIInstallStatus());
    } catch (ex) {
      setErr((ex as Error).message);
    }
  }, []);

  useEffect(() => { refresh(); }, [refresh]);

  // Fast poll while an install job streams; slow poll otherwise.
  const installing = st?.phase === "installing" || st?.phase === "starting";
  useEffect(() => {
    if (!installing) return;
    const t = setInterval(refresh, 1500);
    return () => clearInterval(t);
  }, [installing, refresh]);
  useEffect(() => {
    if (installing) return;
    const t = setInterval(refresh, 10000);
    return () => clearInterval(t);
  }, [installing, refresh]);

  useEffect(() => {
    if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight;
  }, [st?.logs?.length]);

  const action = async (fn: () => Promise<unknown>, label: string) => {
    setBusy(label); setErr("");
    try {
      await fn();
      await refresh();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };

  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <h2 className="text-lg font-semibold">Pipeline (factory-ai)</h2>
      {err && <p className="rounded-xl bg-red-500/10 px-3 py-2 text-sm text-red-500">{err}</p>}
      {!st && <p className="text-sm text-zinc-400">loading…</p>}
      {st && (
        <Card className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <div className="min-w-0 flex-1">
              <p className="font-medium flex items-center gap-2">
                <Workflow size={16} /> factory-ai daemon
                {st.daemon_running
                  ? <Badge tone="ok">running</Badge>
                  : st.installed ? <Badge tone="warn">stopped</Badge> : <Badge tone="warn">not installed</Badge>}
              </p>
              <p className="mt-1 text-xs text-zinc-500">
                {st.installed
                  ? `source: ${st.source} (${st.detail}) · socket: ${st.socket}`
                  : "not installed — needed for the Pipeline page"}
              </p>
            </div>
            {st.installed && !st.daemon_running && !installing && (
              <Button onClick={() => action(() => api.pipelineDaemonStart(), "start")} disabled={busy !== ""}>
                Start
              </Button>
            )}
            {st.installed && st.daemon_running && (
              <Button variant="outline" onClick={() => action(() => api.pipelineDaemonStop(), "stop")} disabled={busy !== ""}>
                Stop
              </Button>
            )}
          </div>

          {!st.installed && !installing && st.phase !== "error" && (
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => action(() => api.factoryAIInstall("auto"), "auto")} disabled={busy !== ""}>
                <Download size={14} /> Install (auto)
              </Button>
              {st.dir && (
                <Button variant="outline" onClick={() => action(() => api.factoryAIInstall("workspace"), "workspace")} disabled={busy !== ""}>
                  workspace build
                </Button>
              )}
              <Button variant="outline" onClick={() => action(() => api.factoryAIInstall("pypi"), "pypi")} disabled={busy !== ""}>
                PyPI (pip install fusion-factory-ai)
              </Button>
              <Button variant="outline" onClick={() => action(() => api.factoryAIInstall("brew"), "brew")} disabled={busy !== ""}>
                Homebrew
              </Button>
            </div>
          )}

          {st.phase === "error" && !installing && (
            <div className="flex items-center gap-2">
              <p className="font-mono text-[10px] text-red-500">install failed: {st.error}</p>
              <Button variant="outline" onClick={() => action(() => api.factoryAIInstall("auto"), "retry")} disabled={busy !== ""}>
                Retry
              </Button>
            </div>
          )}

          {installing && (
            <pre ref={logRef} className="mt-1 max-h-64 overflow-auto whitespace-pre-wrap rounded-xl bg-zinc-950 p-3 font-mono text-[10px] leading-5 text-zinc-300">
              {(st.logs ?? []).join("\n")}
            </pre>
          )}

          <p className="text-xs text-zinc-500">
            Data dir <code>~/.fusion/factory-ai</code> · the Pipeline page (sidebar) proxies this daemon.
            Sources: workspace checkout (<code>go build</code>), <a className="underline" href="https://pypi.org/project/fusion-factory-ai/" target="_blank" rel="noreferrer">PyPI</a>, or
            the <a className="underline" href="https://github.com/dahai80/factory-ai" target="_blank" rel="noreferrer">Homebrew tap</a>.
          </p>
        </Card>
      )}
    </div>
  );
}
