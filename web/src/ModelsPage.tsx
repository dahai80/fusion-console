import { useCallback, useEffect, useRef, useState } from "react";
import { Box, Check, Cpu, Download, Play, PlugZap, RefreshCw, Square } from "lucide-react";
import { api, type ChatDefault, type ModelCatalogItem, type Provider } from "./api";
import { Button, ConfirmDialog, Input, Select, type ConfirmRequest } from "./components/ui";
import { tl } from "./i18n";

// Models page (design v2 §4/§Phase-0): the single registration surface for
// model sources. Unified logic — every source is {type, base_url, key,
// model pool}; presets differ only in prefills and lifecycle management.
// First-run starter panel: two preset cards + custom, per plan Phase 0.

type Preset = "macfabric" | "fusion-gateway" | "custom";

const PRESETS: { id: Preset; label: string; hint: string; type: Provider["type"]; baseURL: string; lifecycle: string; darwinOnly?: boolean }[] = [
  {
    id: "macfabric", label: "MacFabric", hint: "local Apple-Silicon model pool (:8999), OpenAI + Anthropic dual protocol",
    type: "openai_compat", baseURL: "http://127.0.0.1:8999/v1", lifecycle: "macfabric", darwinOnly: true,
  },
  {
    id: "fusion-gateway", label: "fusion-gateway", hint: "multi-backend gateway (:11432); the console installs and starts it",
    type: "gateway", baseURL: "http://127.0.0.1:11432/v1", lifecycle: "fusion-gateway",
  },
  {
    id: "custom", label: "Custom", hint: "any OpenAI- or Anthropic-compatible endpoint",
    type: "openai_compat", baseURL: "", lifecycle: "",
  },
];

const darwin = navigator.platform.toLowerCase().includes("mac") || navigator.userAgent.includes("Macintosh");

type Draft = {
  id: string;
  name: string;
  type: Provider["type"];
  base_url: string;
  models: string[];
  model: string;
  lifecycle: string;
  enabled: boolean;
};

function draftFromPreset(p: Preset): Draft {
  const t = PRESETS.find((x) => x.id === p)!;
  const name = t.id === "custom" ? "" : t.label.toLowerCase();
  return {
    id: t.id === "custom" ? "" : name,
    name: t.id === "custom" ? "" : t.label,
    type: t.type,
    base_url: t.baseURL,
    models: [],
    model: "",
    lifecycle: t.lifecycle,
    enabled: true,
  };
}

export function ModelsPage({ onSaved }: { onSaved?: () => void }) {
  const [providers, setProviders] = useState<Provider[]>([]);
  const [chatDefault, setChatDefault] = useState<ChatDefault>({});
  const [catalog, setCatalog] = useState<ModelCatalogItem[]>([]);
  const [editing, setEditing] = useState<Draft | null>(null);
  const [editMode, setEditMode] = useState<"add" | "edit">("add");
  const [keyInput, setKeyInput] = useState("");
  const [keyStored, setKeyStored] = useState(false);
  const [msg, setMsg] = useState("");
  const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState("");
  const [job, setJob] = useState<{ phase: string; logs: string[]; error: string } | null>(null);
  const [mlx, setMlx] = useState<{ supported: boolean; installed: boolean; enabled: boolean; healthy: boolean; port: number; model: string; install_dir: string; ram_gb: number; chat_default: boolean; recommendations: { model: string; params: string; gb: number; tier: string }[] } | null>(null);
  const logRef = useRef<HTMLPreElement>(null);

  const refreshMlx = useCallback(async () => {
    try {
      const st = await api.mlxStatus();
      setMlx(st.supported ? st : null);
    } catch {
      setMlx(null);
    }
  }, []);
  useEffect(() => { refreshMlx(); }, [refreshMlx]);
  const mlxOp = async (op: string) => {
    setBusy("mlx:" + op);
    try {
      await api.mlxOp({ op });
      await refreshMlx();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };
  const mlxOpModel = async (op: string, model: string) => {
    setBusy("mlx:" + op);
    try {
      await api.mlxOp({ op, model });
      await refreshMlx();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };

  const refresh = useCallback(async () => {
    try {
      const [pr, cat] = await Promise.all([api.providers(), api.modelCatalog()]);
      setProviders(pr.providers ?? []);
      setChatDefault((pr as { chat_default?: ChatDefault }).chat_default ?? {});
      setCatalog(cat.items ?? []);
    } catch (ex) {
      setErr((ex as Error).message);
    }
  }, []);

  useEffect(() => { refresh(); }, [refresh]);
  // Poll the install job while it runs (macfabric stage-1 installer).
  useEffect(() => {
    if (job?.phase !== "downloading" && job?.phase !== "extracting" && job?.phase !== "installing") return;
    const t = setInterval(async () => {
      try { setJob(await api.sourceInstallJob()); } catch { /* keep last */ }
    }, 1500);
    return () => clearInterval(t);
  }, [job?.phase]);
  useEffect(() => {
    if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight;
  }, [job?.logs?.length]);

  const enabled = providers.filter((p) => p.enabled);
  const detectedMacfabric = catalog.some((i) => i.lifecycle === "macfabric" && i.reachable);
  const detectedGateway = catalog.some((i) => i.kind === "gateway" && i.reachable);

  const startAdd = (p: Preset) => {
    setErr(""); setMsg(""); setKeyInput(""); setKeyStored(false);
    setEditMode("add");
    setEditing(draftFromPreset(p));
  };
  const startEdit = (p: Provider) => {
    setErr(""); setMsg(""); setKeyInput("");
    setEditMode("edit");
    setEditing({
      id: p.id, name: p.name, type: p.type, base_url: p.base_url,
      models: p.models ?? [], model: p.model, lifecycle: (p.lifecycle ?? "") as Draft["lifecycle"], enabled: p.enabled,
    });
    // keychain status is inferred: non-empty api_key_id means a reference exists
    setKeyStored(!!p.api_key_id);
  };

  const save = async () => {
    if (!editing) return;
    setErr(""); setMsg("");
    const p: Provider = {
      id: editing.id, name: editing.name || editing.id, type: editing.type,
      base_url: editing.base_url, model: editing.model || editing.models[0] || "",
      models: editing.models, api_key_id: editing.id,
      enabled: editing.enabled, lifecycle: (editing.lifecycle || undefined) as Provider["lifecycle"],
    };
    try {
      const r = await api.saveProvider(p);
      if (keyInput.trim()) {
        await api.storeApiKey(p.id, keyInput.trim());
      }
      if (editMode === "add" && enabled.length === 0) {
        // First source: suggest (never silently set) as the default chat model.
        const firstModel = p.models?.[0] || p.model;
        if (firstModel) {
          await api.setChatDefault(p.id, firstModel);
          setMsg(`saved — set as default chat model (${p.id} / ${firstModel})`);
        } else {
          setMsg("saved — pick a default model in the pool editor");
        }
      } else {
        setMsg("saved" + ((r as { note?: string }).note ? ` — ${(r as { note?: string }).note}` : ""));
      }
      setEditing(null);
      await refresh();
      onSaved?.();
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  const testCall = async () => {
    if (!editing?.id) return;
    setBusy("test"); setErr("");
    try {
      const r = await api.testCall(editing.id);
      if (r.ok) setMsg(`test call ok in ${r.latency_ms ?? "?"} ms`);
      else setErr(r.error || "test call failed");
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };

  const fetchModels = async () => {
    if (!editing?.id) { setErr("save the source first, then fetch its live model list"); return; }
    setBusy("models"); setErr("");
    try {
      const r = await api.models(editing.id);
      const models = r.models ?? [];
      setEditing({ ...editing, models, model: editing.model || models[0] || "" });
      setMsg(`fetched ${models.length} models from the endpoint`);
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };

  const action = async (p: Provider, act: "start" | "stop" | "install") => {
    setBusy(p.id + act); setErr("");
    try {
      if (act === "install" && p.lifecycle === "macfabric") {
        await api.sourceAction(p.id, "install");
        setJob({ phase: "downloading", logs: [], error: "" });
        setMsg("macfabric installer started");
      } else {
        const r = await api.sourceAction(p.id, act);
        setMsg(`${act}: ${r.note || "ok"}`);
      }
      await refresh();
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy("");
    }
  };

  const del = (p: Provider) => {
    setConfirmReq({
      title: "Delete source",
      body: `Delete source "${p.name || p.id}"? Its stored API key is removed too.`,
      confirmLabel: "Delete",
      danger: true,
      onConfirm: () => { void delConfirmed(p); },
    });
  };

  const delConfirmed = async (p: Provider) => {
    setErr("");
    try {
      await api.deleteProvider(p.id);
      setMsg("deleted");
      await refresh();
    } catch (ex) {
      const m = (ex as Error).message;
      if (m.includes("referenced")) {
        setConfirmReq({
          title: "Delete anyway?",
          body: m + " References keep pointing at nothing.",
          confirmLabel: "Delete (forced)",
          danger: true,
          onConfirm: () => { void delForced(p); },
        });
      } else {
        setErr(m);
      }
    }
  };

  const delForced = async (p: Provider) => {
    try {
      await fetch(`/api/settings/providers/${encodeURIComponent(p.id)}?force=1`, {
        method: "DELETE", credentials: "same-origin",
      });
      setMsg("deleted (forced)");
      await refresh();
    } catch (ex) { setErr((ex as Error).message); }
  };

  const setDefault = async (p: Provider) => {
    const model = p.models?.[0] || p.model;
    if (!model) { setErr(`source ${p.id} has no model in its pool`); return; }
    try {
      await api.setChatDefault(p.id, model);
      setMsg(`default chat model: ${p.id} / ${model}`);
      await refresh();
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  const lifecycleBadge = (p: Provider) => {
    const items = catalog.filter((i) => i.provider_id === p.id);
    const reachable = items.length > 0 && items.every((i) => i.reachable);
    if (p.lifecycle === "fusion-gateway") {
      return reachable
        ? <span className="rounded-lg bg-emerald-500/10 px-1.5 py-0.5 text-xs text-emerald-600 dark:text-emerald-400">{tl("running")}</span>
        : <span className="rounded-lg bg-amber-500/10 px-1.5 py-0.5 text-xs text-amber-600 dark:text-amber-400">{tl("installed, not running")}</span>;
    }
    if (p.lifecycle === "macfabric") {
      return reachable
        ? <span className="rounded-lg bg-emerald-500/10 px-1.5 py-0.5 text-xs text-emerald-600 dark:text-emerald-400">{tl("running")}</span>
        : <span className="rounded-lg bg-amber-500/10 px-1.5 py-0.5 text-xs text-amber-600 dark:text-amber-400">{tl("not running")}</span>;
    }
    return <span className="rounded-lg bg-zinc-100 px-1.5 py-0.5 text-xs text-zinc-500 dark:bg-zinc-800">{tl("external")}</span>;
  };

  return (
    <div className="mx-auto max-w-4xl space-y-4 p-6">
      <div className="flex flex-wrap items-center gap-2">
        <Cpu size={20} className="text-indigo-500" />
        <h1 className="text-lg font-semibold">{tl("Models")}</h1>
        {enabled.length === 0 && (
          <span className="rounded-lg bg-amber-500/10 px-2 py-0.5 text-xs text-amber-600 dark:text-amber-400">
            {tl("no model source yet — add one to start chatting")}
          </span>
        )}
        {chatDefault.default_provider_id && (
          <span className="ml-auto text-xs text-zinc-500">
            {tl("default chat:")} {chatDefault.default_provider_id} / {chatDefault.default_model}
          </span>
        )}
      </div>

      {err && <p className="rounded-xl bg-red-500/10 px-3 py-2 text-sm text-red-500">{err}</p>}
      {msg && <p className="rounded-xl bg-emerald-500/10 px-3 py-2 text-sm text-emerald-600 dark:text-emerald-400">{msg}</p>}

      {/* Starter panel: first-run empty state (plan Phase 0 #1) */}
      {enabled.length === 0 && !editing && (
        <div className="space-y-3 rounded-2xl border border-dashed border-indigo-300 p-4 dark:border-indigo-500/40">
          <p className="text-sm text-zinc-600 dark:text-zinc-300">{tl("Add your first model source — presets pre-fill everything but the key.")}</p>
          <div className="grid gap-3 sm:grid-cols-3">
            {PRESETS.filter((p) => !p.darwinOnly || darwin).map((p) => (
              <button key={p.id} onClick={() => startAdd(p.id)}
                className="rounded-xl border border-zinc-200/80 p-3 text-left text-sm hover:border-indigo-400 dark:border-zinc-800">
                <p className="font-medium flex items-center gap-1.5">
                  <Box size={14} className="text-indigo-500" /> {p.label}
                  {p.id === "macfabric" && <span className="text-xs text-zinc-400">{tl("macOS only")}</span>}
                </p>
                <p className="mt-1 text-xs text-zinc-500">{p.hint}</p>
                {p.id === "macfabric" && detectedMacfabric && (
                  <p className="mt-1 text-xs text-emerald-600">{tl("detected running on :8999")}</p>
                )}
                {p.id === "fusion-gateway" && detectedGateway && (
                  <p className="mt-1 text-xs text-emerald-600">{tl("detected running on :11432")}</p>
                )}
              </button>
            ))}
          </div>
        </div>
      )}

      {/* Source list */}
      {providers.length > 0 && (
        <div className="space-y-2">
          {providers.map((p) => (
            <div key={p.id} className="rounded-xl border border-zinc-200/80 p-3 text-sm dark:border-zinc-800">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{p.name || p.id}</span>
                {!p.enabled && <span className="text-xs text-zinc-400">{tl("disabled")}</span>}
                {lifecycleBadge(p)}
                <span className="text-xs text-zinc-500">{p.type} · {p.base_url}</span>
                <span className="text-xs text-zinc-400">{(p.models?.length || (p.model ? 1 : 0))} {tl("model(s)")}</span>
                {chatDefault.default_provider_id === p.id && (
                  <span className="rounded-lg bg-indigo-500/10 px-1.5 py-0.5 text-xs text-indigo-500">{tl("default chat")}</span>
                )}
                <span className="ml-auto flex gap-1.5">
                  {p.lifecycle === "fusion-gateway" && (
                    catalog.find((i) => i.provider_id === p.id)?.reachable
                      ? <Button variant="outline" onClick={() => action(p, "stop")} disabled={busy !== ""}><Square size={12} /> {tl("Stop")}</Button>
                      : <Button variant="outline" onClick={() => action(p, "start")} disabled={busy !== ""}><Play size={12} /> {tl("Start")}</Button>
                  )}
                  {p.lifecycle === "macfabric" && (
                    catalog.find((i) => i.provider_id === p.id)?.reachable
                      ? <Button variant="outline" onClick={() => action(p, "stop")} disabled={busy !== ""}><Square size={12} /> {tl("Stop")}</Button>
                      : <Button variant="outline" onClick={() => action(p, "start")} disabled={busy !== ""}><Play size={12} /> {tl("Start")}</Button>
                  )}
                  {chatDefault.default_provider_id !== p.id &&
                    <Button variant="outline" onClick={() => setDefault(p)} disabled={busy !== ""}>{tl("Set default")}</Button>}
                  <Button variant="outline" onClick={() => startEdit(p)}>{tl("Edit")}</Button>
                  <Button variant="outline" onClick={() => del(p)} disabled={busy !== ""}>{tl("Delete")}</Button>
                </span>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Add / edit form (design v2 §4.1A: stepped, type-aware, testcall-gated) */}
      {editing && (
        <div className="space-y-3 rounded-2xl border border-zinc-200/80 p-4 dark:border-zinc-800">
          <p className="text-sm font-medium">{editMode === "add" ? tl("Add model source") : `Edit ${editing.name || editing.id}`}</p>
          {editMode === "add" && (
            <p className="text-xs text-zinc-500">
              {editing.type === "anthropic_compat"
                ? tl("Anthropic-compatible base URL must NOT end with /v1 — the protocol appends the path itself.")
                : tl("OpenAI-compatible base URLs usually end with /v1 (the test call verifies).")}
            </p>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="text-xs text-zinc-500">{tl("id (lowercase, unique)")}
              <Input className="mt-1 w-full" placeholder="my-source" value={editing.id} disabled={editMode === "edit"}
                onChange={(e) => setEditing({ ...editing, id: e.target.value.trim().toLowerCase() })} />
            </label>
            <label className="text-xs text-zinc-500">{tl("display name")}
              <Input className="mt-1 w-full" placeholder={tl("My gateway")} value={editing.name}
                onChange={(e) => setEditing({ ...editing, name: e.target.value })} />
            </label>
            <label className="text-xs text-zinc-500">type
              <Select className="mt-1 w-full" value={editing.type}
                onChange={(e) => setEditing({ ...editing, type: e.target.value as Provider["type"] })}>
                <option value="openai_compat">{tl("OpenAI-compatible (most gateways)")}</option>
                <option value="anthropic_compat">{tl("Anthropic-compatible")}</option>
                <option value="gateway">fusion-gateway</option>
              </Select>
            </label>
            <label className="text-xs text-zinc-500">{tl("base URL")}
              <Input className="mt-1 w-full" placeholder={editing.type === "anthropic_compat" ? "https://api.anthropic.com" : "https://api.example.com/v1"}
                value={editing.base_url}
                onChange={(e) => setEditing({ ...editing, base_url: e.target.value.trim() })} />
            </label>
          </div>
          <label className="block text-xs text-zinc-500">
            {tl("API key")} {keyStored ? tl("(stored in the OS keychain — enter only to replace)") : tl("(stored in the OS keychain, never shown again)")}
            <Input className="mt-1 w-full" type="password" placeholder={keyStored ? "••••••••" : "sk-..."} value={keyInput}
              onChange={(e) => setKeyInput(e.target.value)} />
          </label>
          <div className="flex flex-wrap items-end gap-2">
            <label className="min-w-48 flex-1 text-xs text-zinc-500">
              {tl("model pool (default = first)")}
              <Input className="mt-1 w-full" placeholder={tl("model-a, model-b, ...")}
                value={editing.models.join(", ")}
                onChange={(e) => {
                  const models = e.target.value.split(",").map((s) => s.trim()).filter(Boolean);
                  setEditing({ ...editing, models, model: editing.model && models.includes(editing.model) ? editing.model : models[0] || "" });
                }} />
            </label>
            <Button variant="outline" onClick={fetchModels} disabled={busy !== "" || !editing.id}>
              <RefreshCw size={13} className={busy === "models" ? "animate-spin" : ""} /> {tl("Fetch from endpoint")}
            </Button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={save} disabled={busy !== "" || !editing.id || !editing.base_url}><Check size={14} /> {tl("Save")}</Button>
            <Button variant="outline" onClick={testCall} disabled={busy !== "" || !editing.id}>
              <PlugZap size={13} /> {busy === "test" ? tl("testing…") : tl("Test call")}
            </Button>
            <Button variant="ghost" onClick={() => setEditing(null)}>{tl("Cancel")}</Button>
          </div>
        </div>
      )}

      {/* fusion-mlx (macOS Apple Silicon only): local engine card. Start/
          stop via its own start.sh; the toggle opts chat turns into falling
          back here when the cloud gateway is unreachable. Hidden entirely
          off-platform (status.supported = false renders nothing). */}
      {mlx && (
        <div className="flex flex-wrap items-center gap-2 rounded-2xl border border-zinc-200/80 p-4 dark:border-zinc-800">
          <Cpu size={15} className="text-indigo-500" />
          <h3 className="text-sm font-medium">{tl("fusion-mlx (local)")}</h3>
          <span className={`rounded-lg px-2 py-0.5 text-xs ${
            mlx.healthy
              ? "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
              : mlx.installed
                ? "bg-amber-500/10 text-amber-600 dark:text-amber-400"
                : "bg-zinc-100 text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400"
          }`}>
            {mlx.healthy ? tl("running") : mlx.installed ? tl("stopped") : tl("not installed")}
          </span>
          {mlx.enabled && (
            <span className="rounded-lg bg-indigo-500/10 px-2 py-0.5 text-xs text-indigo-600 dark:text-indigo-400">{tl("fallback on")}</span>
          )}
          {mlx.chat_default && (
            <span className="rounded-lg bg-emerald-500/10 px-2 py-0.5 text-xs text-emerald-600 dark:text-emerald-400">{tl("chat default")}</span>
          )}
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {mlx.installed && !mlx.healthy && (
              <Button variant="outline" onClick={() => mlxOp("start")} disabled={busy !== ""}>
                <Play size={13} /> {tl("Start")}
              </Button>
            )}
            {mlx.installed && mlx.healthy && (
              <Button variant="outline" onClick={() => mlxOp("stop")} disabled={busy !== ""}>
                <Square size={13} /> {tl("Stop")}
              </Button>
            )}
            {mlx.installed && (
              <Button variant="ghost" onClick={() => mlxOp(mlx.enabled ? "disable" : "enable")} disabled={busy !== ""}>
                {mlx.enabled ? tl("Disable fallback") : tl("Enable fallback")}
              </Button>
            )}
          </div>
          <p className="w-full text-xs text-zinc-400">
            {tl("When enabled, a chat turn falls back to this local engine if the cloud gateway is unreachable. Engine dir:")} {mlx.install_dir} {tl("· port")} {mlx.port}
          </p>
          {/* RAM-fitted model suggestions (Apple Silicon unified memory).
              "Use" registers the local provider entry and makes it the chat
              default — every new conversation runs on fusion-mlx. */}
          {mlx.recommendations.length > 0 && (
            <div className="w-full space-y-1.5 border-t border-zinc-200/60 pt-3 dark:border-zinc-800">
              <p className="text-xs font-medium text-zinc-500 dark:text-zinc-400">
                {tl("Model suggestions for")} {mlx.ram_gb}{tl("GB unified memory")}
              </p>
              {mlx.recommendations.map((rec) => (
                <div key={rec.model} className="flex flex-wrap items-center gap-2 text-sm">
                  <span className="w-14 text-xs text-zinc-400">{rec.params}</span>
                  <span className="font-mono text-xs">{rec.model}</span>
                  <span className="text-xs text-zinc-400">~{rec.gb}GB</span>
                  <span className={`rounded-lg px-1.5 py-0.5 text-[10px] ${
                    rec.tier === "comfortable"
                      ? "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
                      : rec.tier === "tight"
                        ? "bg-amber-500/10 text-amber-600 dark:text-amber-400"
                        : "bg-zinc-100 text-zinc-400 dark:bg-zinc-800"
                  }`}>
                    {rec.tier === "comfortable" ? tl("fits well") : rec.tier === "tight" ? "tight" : tl("too big")}
                  </span>
                  {rec.tier !== "too_big" && (
                    <Button variant="ghost" className="ml-auto" onClick={() => mlxOpModel("set_primary", rec.model)} disabled={busy !== "" || !mlx.healthy}>
                      {tl("Use as chat model")}
                    </Button>
                  )}
                </div>
              ))}
              <p className="text-xs text-zinc-400">{tl("Download models through fusion-mlx itself (HF mirror) — the console only suggests.")}</p>
            </div>
          )}
        </div>
      )}

      {/* macfabric stage-1 installer log (design v2 §6.1) */}
      {job && (
        <div className="space-y-2 rounded-2xl border border-zinc-200/80 p-4 dark:border-zinc-800">
          <p className="flex items-center gap-2 text-sm text-zinc-600 dark:text-zinc-300">
            <Download size={14} className={job.phase === "installing" || job.phase === "downloading" ? "animate-pulse" : ""} />
            {tl("macfabric installer — phase:")} {job.phase || tl("idle")}
          </p>
          <pre ref={logRef} className="max-h-64 overflow-auto rounded-xl bg-zinc-950 p-3 text-xs leading-5 text-zinc-300">
            {(job.logs ?? []).join("\n")}
          </pre>
          {job.error && <p className="text-sm text-red-500">{job.error}</p>}
        </div>
      )}
      <ConfirmDialog request={confirmReq} onCancel={() => setConfirmReq(null)} />
    </div>
  );
}
