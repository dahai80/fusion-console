import { useCallback, useEffect, useState } from "react";
import { Code2, Cpu, Database, Download, ExternalLink, KeyRound, Network, Workflow } from "lucide-react";
import { api, type GatewayKey, type GatewayModelItem, type Provider } from "../api";
import { CodePage } from "../CodePage";
import { FactoryAISection } from "../FactoryAISection";
import { GatewayBackendsPanel } from "../GatewayBackends";
import { ModelsPage } from "../ModelsPage";
import { RagPage } from "../RagPage";
import { Badge, Button, Card } from "../components/ui";

// Setup page: five inner tabs — Gateway status/keys, Models (providers),
// Knowledge Base (fusion-rag), Coding Agent (fusion-code + CLIs) and the
// Pipeline (factory-ai daemon install/lifecycle).
type SetupTab = "gateway" | "models" | "knowledge" | "code" | "pipeline";
const TABS: { id: SetupTab; label: string; icon: typeof Network }[] = [
  { id: "gateway", label: "Gateway", icon: Network },
  { id: "models", label: "Models", icon: Cpu },
  { id: "knowledge", label: "Knowledge Base", icon: Database },
  { id: "code", label: "Coding Agent", icon: Code2 },
  { id: "pipeline", label: "Pipeline", icon: Workflow },
];
const TAB_KEY = "fc-setup-tab";

function initialTab(): SetupTab {
  try {
    const t = sessionStorage.getItem(TAB_KEY);
    if (TABS.some((x) => x.id === t)) return t as SetupTab;
  } catch { /* storage blocked */ }
  return "gateway";
}

export default function SetupPage() {
  const [tab, setTabState] = useState<SetupTab>(initialTab);
  const setTab = (t: SetupTab) => {
    setTabState(t);
    try { sessionStorage.setItem(TAB_KEY, t); } catch { /* storage blocked */ }
  };
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-4xl px-6 pt-6">
        <div role="tablist" aria-label="Setup sections" className="flex gap-1 overflow-x-auto rounded-xl bg-zinc-200/60 p-1 dark:bg-zinc-800/60 sm:inline-flex">
          {TABS.map(({ id, label, icon: Icon }) => (
            <button key={id} role="tab" aria-selected={tab === id} onClick={() => setTab(id)}
              className={`inline-flex min-w-0 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg px-3 py-2 text-sm font-medium transition-colors sm:flex-none sm:py-1.5 ${
                tab === id ? "bg-white text-zinc-900 shadow-sm dark:bg-zinc-900 dark:text-white" : "text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"}`}>
              <Icon size={15} className="shrink-0" /> {label}
            </button>
          ))}
        </div>
      </div>
      {tab === "gateway" && <GatewaySection />}
      {tab === "models" && <ModelsPage />}
      {tab === "knowledge" && <RagPage />}
      {tab === "code" && <CodePage />}
      {tab === "pipeline" && <FactoryAISection />}
    </div>
  );
}

function GatewaySection() {
  const [status, setStatus] = useState<Awaited<ReturnType<typeof api.gatewayStatus>> | null>(null);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");
  const [adminUser, setAdminUser] = useState("");
  const [adminPass, setAdminPass] = useState("");
  const [keys, setKeys] = useState<GatewayKey[]>([]);
  const [providers, setProviders] = useState<Provider[]>([]);
  const [brainModel, setBrainModel] = useState("");
  const [gwModels, setGwModels] = useState<GatewayModelItem[]>([]);

  const load = useCallback(() => {
    api.gatewayStatus().then(setStatus).catch((e) => setErr((e as Error).message));
  }, []);
  useEffect(() => { load(); }, [load]);

  const loadKeys = useCallback(() => {
    api.gatewayKeys().then((r) => setKeys(r.keys ?? [])).catch(() => setKeys([]));
  }, []);
  const loadBrainModel = useCallback(() => {
    api.providers().then((r) => {
      setProviders(r.providers ?? []);
      const gw = (r.providers ?? []).find((p) => p.type === "gateway" && p.enabled);
      if (gw) setBrainModel(gw.model || "");
    }).catch(() => {});
    api.gatewayModels().then((r) => setGwModels(r.items ?? [])).catch(() => setGwModels([]));
  }, []);
  useEffect(() => {
    if (!status?.reachable) return;
    loadKeys();
    loadBrainModel();
  }, [status?.reachable, loadKeys, loadBrainModel]);

  const install = async () => {
    setBusy(true);
    setMsg("");
    setErr("");
    try {
      const r = await api.gatewayInstall();
      setMsg(`${r.note} (v${r.version}, ${r.binary})`);
      load();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const saveAdminCreds = async () => {
    setMsg("");
    setErr("");
    try {
      await api.storeApiKey("gateway-admin-user", adminUser);
      await api.storeApiKey("gateway-admin-pass", adminPass);
      setMsg("Gateway admin credentials saved (OS keychain).");
      setAdminPass("");
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  const openAdmin = async () => {
    setMsg("");
    setErr("");
    try {
      await api.gatewaySSO();
    } catch (ex) {
      setErr(`Gateway admin auto-login failed: ${(ex as Error).message}`);
    } finally {
      window.open(status?.admin_url, "_blank");
    }
  };

  // One click: gateway admin login + key creation; raw key shown once.
  const [rawKey, setRawKey] = useState("");
  const [keyCopied, setKeyCopied] = useState(false);
  const provisionKey = async () => {
    setBusy(true); setMsg(""); setErr(""); setRawKey(""); setKeyCopied(false);
    try {
      const r = await api.provisionGatewayKey();
      setRawKey(r.raw_key || "");
      setMsg(`gateway API key ready (${r.key_prefix}...) — stored in the OS keychain`);
      loadKeys();
      loadBrainModel();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const copyKey = async () => {
    try {
      await navigator.clipboard.writeText(rawKey);
      setKeyCopied(true);
    } catch {
      setKeyCopied(false);
    }
  };
  const deleteKey = async (name: string) => {
    setMsg(""); setErr("");
    try {
      await api.deleteGatewayKey(name);
      setMsg(`API key "${name}" deleted`);
      loadKeys();
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  const deleteProvider = async (p: Provider) => {
    setMsg(""); setErr("");
    try {
      await api.deleteProvider(p.id);
      setMsg(`provider "${p.id}" deleted from console config`);
      loadBrainModel();
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  const gwStart = async () => {
    setBusy(true); setMsg(""); setErr("");
    try {
      const r = await api.gatewayStart();
      setMsg(`gateway start: ${r.note || "ok"}`);
      load();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally { setBusy(false); }
  };
  const gwStop = async () => {
    setBusy(true); setMsg(""); setErr("");
    try {
      const r = await api.gatewayStop();
      setMsg(`gateway stop: ${r.note || "ok"}`);
      load();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally { setBusy(false); }
  };

  return (
    <div className="mx-auto max-w-3xl space-y-4 p-6">
      <h2 className="text-lg font-semibold">Gateway</h2>
      <Card className="space-y-3 p-4">
        <div className="flex items-center justify-between">
          <div>
            <p className="font-medium flex items-center gap-2">
              <Network size={16} /> {status?.base_url || "…"}
              {status?.reachable ? <Badge tone="ok">running</Badge> : <Badge tone="warn">not reachable</Badge>}
            </p>
            <p className="text-xs text-zinc-500 mt-1">
              {status?.installed ? `installed: ${status.binary}` : "binary not installed by console"}
            </p>
          </div>
          <span className="ml-auto flex gap-1.5">
            {status?.reachable ? (
              <>
                <Button onClick={openAdmin}>
                  <ExternalLink size={14} /> Open Admin GUI
                </Button>
                <Button variant="outline" onClick={gwStop} disabled={busy}>Stop</Button>
              </>
            ) : (
              status?.installed && (
                <Button onClick={gwStart} disabled={busy}>Start</Button>
              )
            )}
          </span>
        </div>
      </Card>

      {status?.reachable && (
        <Card className="space-y-3 p-4">
          <h3 className="font-medium">Gateway models</h3>
          <GatewayBackendsPanel compact />
        </Card>
      )}

      {status?.reachable && gwModels.length > 0 && (
        <Card className="space-y-3 p-4">
          <h3 className="font-medium flex items-center gap-2"><Cpu size={16} /> Brain model</h3>
          <p className="text-sm text-zinc-500">
            The gateway provider's default model: <span className="font-medium text-zinc-700 dark:text-zinc-200">{brainModel || "not set"}</span>.
            Chat reads it per conversation — change the default in the Gateway tab {'>'} Models (single owner
            of provider.Model), or set the brain provider/model under Agents {'>'} Workers {'>'} Brain.
            Cloud models are pinned to their backend via the qualified <code>backend/model</code> id.
          </p>
        </Card>
      )}

      {!status?.reachable && (
        <Card className="space-y-3 p-4">
          <h3 className="font-medium flex items-center gap-2"><Download size={16} /> Install gateway</h3>
          <p className="text-sm text-zinc-500">
            Downloads the latest <a className="underline" href="https://github.com/dahai80/fusion-gateway/releases" target="_blank" rel="noreferrer">fusion-gateway release</a> for this
            host (detected automatically) into <code>~/.fusion/fusion-console/bin/</code>. Then start it with your
            gateway <code>config.yaml</code> and refresh this page.
          </p>
          <Button onClick={install} disabled={busy}>
            {busy ? "Downloading…" : "Download & install"}
          </Button>
        </Card>
      )}

      {status?.reachable && (
        <Card className="space-y-3 p-4">
          <h3 className="font-medium flex items-center gap-2"><KeyRound size={16} /> Gateway admin login</h3>
          <p className="text-sm text-zinc-500">
            Save the gateway admin account here once — "Open Admin GUI" then signs in automatically,
            no second login. Credentials live in the OS keychain.
          </p>
          <div className="flex flex-wrap gap-2">
            <input
              className="w-40 rounded-lg border border-zinc-200/80 bg-white px-3 py-2 text-sm dark:border-zinc-700 dark:bg-zinc-900"
              placeholder="admin username"
              value={adminUser}
              onChange={(e) => setAdminUser(e.target.value)}
            />
            <input
              className="w-40 rounded-lg border border-zinc-200/80 bg-white px-3 py-2 text-sm dark:border-zinc-700 dark:bg-zinc-900"
              type="password"
              placeholder="admin password"
              value={adminPass}
              onChange={(e) => setAdminPass(e.target.value)}
            />
            <Button onClick={saveAdminCreds} disabled={!adminUser || !adminPass}>
              Save credentials
            </Button>
          </div>
        </Card>
      )}

      {status?.reachable && (
        <Card className="space-y-3 p-4">
          <h3 className="font-medium flex items-center gap-2"><KeyRound size={16} /> API key</h3>
          <p className="text-sm text-zinc-500">
            One click — the console logs into the gateway admin and issues an API key, stored in the
            OS keychain (<code>gateway-key</code>). Chat, brain and workers all use this key against
            the gateway.
          </p>
          <Button onClick={provisionKey} disabled={busy}>
            {busy ? "Creating..." : "Create API key"}
          </Button>
          {rawKey && (
            <div className="space-y-2 rounded-xl border border-amber-300 bg-amber-50 p-3 dark:border-amber-500/30 dark:bg-amber-500/5">
              <p className="text-xs font-medium text-amber-700 dark:text-amber-400">
                Copy and save this key now — it is shown only once (the console keeps its copy in the OS keychain).
              </p>
              <div className="flex items-center gap-2">
                <code className="min-w-0 flex-1 truncate rounded-lg bg-white px-2 py-1.5 font-mono text-xs dark:bg-zinc-900">{rawKey}</code>
                <Button variant="outline" onClick={copyKey} disabled={keyCopied}>
                  {keyCopied ? "copied" : "Copy"}
                </Button>
              </div>
            </div>
          )}
          {keys.length > 0 && (
            <div className="space-y-1">
              <p className="text-xs font-medium text-zinc-500">API keys in the gateway</p>
              {keys.map((k) => (
                <div key={k.name} className="flex items-center gap-2 text-xs">
                  <span className="font-medium">{k.name}</span>
                  {k.key_prefix && <span className="text-zinc-400">{k.key_prefix}…</span>}
                  {k.in_use ? (
                    <span className="ml-auto rounded-lg px-2 py-0.5 text-zinc-300 dark:text-zinc-600" title="This key is used by the console itself (chat, brain, workers). Deleting it would break the console.">
                      in use
                    </span>
                  ) : (
                    <button onClick={() => deleteKey(k.name)} title={`Delete API key ${k.name}`}
                      className="ml-auto rounded-lg px-2 py-0.5 text-zinc-400 hover:bg-zinc-100 hover:text-red-500 dark:hover:bg-zinc-800">
                      delete
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}
        </Card>
      )}

      {providers.length > 0 && (
        <Card className="space-y-3 p-4">
          <h3 className="font-medium flex items-center gap-2"><Cpu size={16} /> Console providers</h3>
          <p className="text-sm text-zinc-500">
            Provider entries in the console <code>config.json</code>. The <code>gateway</code> entry
            is managed automatically. Old direct entries (openai/anthropic) whose API key is not in
            this machine's keychain can be deleted here.
          </p>
          <div className="space-y-1">
            {providers.map((p) => (
              <div key={p.id} className="flex items-center gap-2 text-xs">
                <span className="font-medium">{p.id}</span>
                <Badge>{p.type}</Badge>
                {!p.enabled && <Badge>disabled</Badge>}
                <span className="min-w-0 truncate text-zinc-400">{p.model || p.base_url}</span>
                {p.type === "gateway" ? (
                  <span className="ml-auto rounded-lg px-2 py-0.5 text-zinc-300 dark:text-zinc-600" title="Managed by the console — chat, brain and workers all use it.">
                    managed
                  </span>
                ) : (
                  <button onClick={() => deleteProvider(p)} title={`Delete provider ${p.id}`}
                    className="ml-auto rounded-lg px-2 py-0.5 text-zinc-400 hover:bg-zinc-100 hover:text-red-500 dark:hover:bg-zinc-800">
                    delete
                  </button>
                )}
              </div>
            ))}
          </div>
        </Card>
      )}

      {msg && <p className="text-sm text-indigo-500">{msg}</p>}
      {err && <p className="text-sm text-red-500">{err}</p>}
    </div>
  );
}
