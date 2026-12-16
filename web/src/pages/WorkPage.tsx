import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import {
  Bot,
  Brain,
  ChevronDown,
  ChevronRight,
  CirclePause,
  Clock,
  Download,
  FileBox,
  FileText,
  Gauge,
  Loader2,
  Menu,
  MessageSquare,
  Mic,
  Network,
  Paperclip,
  Pencil,
  Plus,
  Trash2,
  Rocket,
  Send,
  Users,
  X,
} from "lucide-react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { api, streamPOST, ApiError, streamCoworkRun, type AgentInfo, type ChatTurn, type Conversation, type CoworkRun, type DispatchRun, type Provider, type WorkerSettings, type WorkerStatus } from "../api";
import { applyAgentEvent, applyChatEvent, approvalAfter, createPacer, emptyTurn, followDelay, FOLLOW_MAX_FAILURES, isNetworkError, messageEntry, newTurnId, replayTurn, type ChatEntry, type TurnKind, type TurnView } from "../chatTurn";
import { mergeEntries, sameRows, settleLocal, supersedeWith } from "../chatTimeline";
import { useStudio, StudioStatusCard } from "../StudioBootstrap";
import { notifyFeedbackError, notifyFeedbackSuggestion } from "../feedbackBus";
import { Button, ConfirmDialog, Input, PromptDialog, Select, Textarea, type ConfirmRequest, type PromptRequest } from "../components/ui";
import RunDrawer from "../components/RunDrawer";
import DispatchPanel from "../components/DispatchPanel";
import { beginBrainTurn, brainEvent, endBrainTurn, type BrainActivity } from "../components/brainActivity";
import TurnProgress, { Elapsed, turnState } from "../components/TurnProgress";
import TurnRail, { type RailTurn } from "../components/TurnRail";
import FoldBody from "../components/FoldBody";
import { DispatchFloat, useDispatchRail } from "../components/DispatchStatus";
import { toolLabel } from "../agents/workerModel";
import { artifactUrl, extractArtifactPaths, linkifyArtifactPaths, normalizeArtifactPath } from "../components/artifactLinks";

import { tl } from "../i18n";
const chatMarkdownComponents: Components = {
  a({ children, href, title }) {
    // Artifact links open in a new tab so the conversation stays put; file://
    // and raw workspace paths route through /api/artifact.
    if (href && (href.startsWith("/api/artifact?path=") || /^file:\/\//i.test(href) || /^\/(?:Users|home|Volumes|private|tmp)\//.test(href))) {
      const target = href.startsWith("/api/artifact?path=") ? href : artifactUrl(normalizeArtifactPath(href));
      return <a href={target} title={title} target="_blank" rel="noreferrer">{children}</a>;
    }
    return <a href={href} title={title}>{children}</a>;
  },
};

// Palette -> ChatPage request carried down from the Shell (Task 8): the
// conversation list lives in Shell now, so intents travel as props instead
// of the old fc:* window-event bridge.
export type ChatIntent = { kind: "open"; id: string; nonce: number } | { kind: "new"; nonce: number };

type ChatPageProps = {
  convs: Conversation[];
  setConvs: Dispatch<SetStateAction<Conversation[]>>;
  refreshConvs: () => Promise<void>;
  intent: ChatIntent | null;
  onIntentDone: () => void;
};

// Work = the home surface: chat + dispatch feed. Live counts and usage
// charts live on the Dashboard page (restored per the 2026-12-01 ruling).
export default function WorkPage(props: ChatPageProps) {
  return (
    <div className="h-full">
      <ChatPage {...props} />
    </div>
  );
}

// local: a row this browser added that the server has not confirmed yet
// (see chatTimeline.supersedeWith) — "failed" rows offer a retry.
const activeRunState = (run?: CoworkRun) => run && !["SUCCEEDED", "SUCCEEDED_DEGRADED", "FAILED", "CANCELLED", "APPROVAL_EXPIRED", "REJECTED"].includes(run.run_state);

// runStateLabel: every cowork RunState value gets a human-readable label;
// unknown values fall back to the raw state so nothing ever renders empty.
const runStateLabels: Record<string, string> = {
  QUEUED: "排队中",
  RUNNING: "运行中",
  WAITING_HUMAN_APPROVAL: "等待人工审批",
  SUCCEEDED: "已成功",
  SUCCEEDED_DEGRADED: "已成功（有降级）",
  FAILED: "已失败",
  CANCELLED: "已取消",
  APPROVAL_EXPIRED: "审批超时",
  REJECTED: "已拒绝",
};
const runStateLabel = (run?: CoworkRun) => (run ? tl(runStateLabels[run.run_state] ?? run.run_state) : "");

// The open conversation survives a remount (switching to Pipeline and back)
// and a reload (phones reload backgrounded tabs): without it the page came
// back blank while the message sat in the first conversation of the list,
// and the next send split the chat into a second conversation.
const ACTIVE_KEY = "fc.chat.active";
const readActive = () => { try { return sessionStorage.getItem(ACTIVE_KEY); } catch { return null; } };
const rememberActive = (id: number | null) => {
  try {
    if (id === null) sessionStorage.removeItem(ACTIVE_KEY);
    else sessionStorage.setItem(ACTIVE_KEY, String(id));
  } catch { /* storage disabled — the session just is not restored */ }
};
const BUSY_HINT = "上一条回复还在生成，结束后再发";

const RESUME_RECONNECTING = "连接断了，正在重连… 这一轮在后台继续，不用重发";
const RESUME_FOLLOWING = "已重新连上，回复还在后台生成";
const NETWORK_DOWN = "连不上 console，请检查网络后重试";
const sleep = (ms: number) => new Promise((done) => setTimeout(done, ms));
// Fetch aborted by the screen-off resume watchdog (AbortError is a
// DOMException, not a TypeError, so isNetworkError does not see it).
const isAbort = (ex: unknown) => ex instanceof DOMException && ex.name === "AbortError";
// A hidden page this long comes back with a dead SSE socket: Android freezes
// the tab and silently drops the connection, and the pending fetch may then
// hang forever without an error to recover from.
const SCREEN_OFF_MIN_MS = 5000;

function ChatPage({ convs, setConvs, refreshConvs, intent, onIntentDone }: ChatPageProps) {
  // Sidebar history tabs: chats vs teams. The Teams tab bootstraps the
  // agent-studio integration (status + consented install) and lists live
  // teams as conversation-like entry points.
  const [sideTab, setSideTab] = useState<"chat" | "team">("chat");
  const [teamsLive, setTeamsLive] = useState<{ name: string }[]>([]);
  const { studio } = useStudio();
  const [active, setActive] = useState<Conversation | null>(null);
  const [entries, setEntries] = useState<ChatEntry[]>([]);
  const [gwProvider, setGwProvider] = useState<Provider | null>(null);
  const [providers, setProviders] = useState<Provider[]>([]);
  const [agents, setAgents] = useState<AgentInfo[]>([]);
  const [input, setInput] = useState("");
  const [attachments, setAttachments] = useState<{ name: string; size: number; artifact_id: string }[]>([]);
  const [uploading, setUploading] = useState(false);
  const [listening, setListening] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);
const composerRef = useRef<HTMLTextAreaElement>(null);
  const requiresRepo = useRef<HTMLInputElement>(null);
  const recogRef = useRef<any>(null);
  const [orchestrate, setOrchestrate] = useState(true);
  const [busy, setBusy] = useState(false);
  // Messages sent while a reply is still streaming queue up, bound to the
  // conversation they were typed in, and go out in order once it ends: the
  // composer never blocks and nothing typed is dropped. `at` delays a retry
  // after the server said the conversation is still busy.
  const [queued, setQueued] = useState<{ conv: number | null; text: string; at: number }[]>([]);
  // The pending tool approval, bound to the conversation whose turn asked:
  // the bar only shows there, never on another conversation's screen.
  const [approval, setApproval] = useState<{ id: string; detail: string; conv: number; jobID?: string; version?: number } | null>(null);
  // Budget meter (issue #66): live conversation token spend from the harness
  // pre_llm/post_llm gate events.
  const [budget, setBudget] = useState<{ spent: number; limit: number } | null>(null);
  const [err, setErr] = useState("");
  // Shown while a turn is followed after its stream broke (phone locked,
  // network switched): the server keeps running it, the bubble keeps filling.
  const [resumeNote, setResumeNote] = useState("");
  // Short-lived gray hint under the timeline (e.g. Enter pressed mid-reply).
  const [hint, setHint] = useState("");
  const hintTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const flashHint = (text: string) => {
    setHint(text);
    clearTimeout(hintTimer.current);
    hintTimer.current = setTimeout(() => setHint(""), 2600);
  };
  const activeRef = useRef(active);
  activeRef.current = active;
  // Conversation to reopen after a remount / reload, until the list serves it.
  const restoreId = useRef<string | null>(readActive());
  // Row that just received its first message: plays the arrival highlight.
  const [arrivedId, setArrivedId] = useState<number | null>(null);
  useEffect(() => { if (active) rememberActive(active.ID); }, [active?.ID]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (arrivedId === null) return;
    const t = setTimeout(() => setArrivedId(null), 1500);
    return () => clearTimeout(t);
  }, [arrivedId]);
  const followTok = useRef(0);
  const followingConv = useRef<number | null>(null);
  // Live stream abort handle for the screen-off resume watchdog (null unless
  // a chat / agent stream is in flight in this page).
  const streamCtl = useRef<AbortController | null>(null);
  const coworkStreamCtl = useRef<{ conv: number; ctl: AbortController } | null>(null);
  const hiddenAt = useRef(0);
  const [unread, setUnread] = useState<Record<string, number>>({});
  // H5 (mobile) drawers: the conversation rail and the dispatch rail are
  // hidden below md/lg — on phones they open as overlay drawers instead.
  const [convDrawer, setConvDrawer] = useState(false);
  const rail = useDispatchRail();
  const [runs, setRuns] = useState<DispatchRun[] | null>(null);
  const [dispatchStale, setDispatchStale] = useState(false);
  const [busyWorkers, setBusyWorkers] = useState<WorkerStatus[]>([]);
  const [brainActivity, setBrainActivity] = useState<BrainActivity | null>(null);
  const workingWorkers = runs?.some(r => r.status === "running" || r.status === "queued")
    ? [] : busyWorkers.map(w => w.name);
  const dispatchVersion = useRef(0);
  const messageListRef = useRef<HTMLDivElement>(null);
  // Run drawer (issue #45 F2): "View run" on team-chat bubbles whose meta
  // carries a task_id. Hidden for good once the daemon lacks the run RPCs.
  const [runDrawerTask, setRunDrawerTask] = useState<string | null>(null);
  const [teamRunsHidden, setTeamRunsHidden] = useState(false);

  const [approvalBusy, setApprovalBusy] = useState(false);
  const resolveApproval = async (ok: boolean) => {
    if (!approval || approvalBusy) return;
    setApprovalBusy(true);
    try {
      if (approval.jobID) {
        await api.decideCoworkApproval(approval.id, ok ? "approve" : "reject", approval.version ?? 0);
        setApproval(null);
      } else {
        try {
          await api.approve(approval.id, ok);
        } catch {
          /* gate also resolves via timeout */
        }
        setApproval(null);
      }
    } catch (ex) {
      const error = ex as ApiError;
      setErr(error.message);
      if (error.status === 409) {
        const pending = await api.coworkApprovals().catch((refreshError) => {
          setErr((refreshError as Error).message);
          return null;
        });
        const next = pending?.approvals.find((item) => item.approval_id === approval.id);
        setApproval(next ? { id: next.approval_id, version: next.version, jobID: next.job_id ?? approval.jobID, detail: next.tool_name || next.approval_id, conv: approval.conv } : null);
      }
    } finally {
      setApprovalBusy(false);
    }
  };


  useEffect(() => {
    api.providers().then((r) => {
      const list = (r.providers ?? []).filter((p) => p.enabled);
      setProviders(list);
      const gw = list.find((p) => p.type === "gateway") ?? null;
      setGwProvider(gw);
    }).catch(() => {});
    api.agents().then((r) => {
      setAgents(r.agents ?? []);
    }).catch(() => {});
  }, []);

  useEffect(() => {
    const list = messageListRef.current;
    if (list) list.scrollTo({ top: list.scrollHeight, behavior: "smooth" });
  }, [entries]);

  // The toolbar, badges and rail share a single feed, including while the rail is closed.
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      const version = dispatchVersion.current;
      await Promise.allSettled([
        api.dispatches().then(data => {
          if (stopped || version !== dispatchVersion.current) return;
          setRuns(data.dispatches ?? []);
          setUnread(data.unread_by_conv ?? {});
          setDispatchStale(false);
        }).catch(() => { if (!stopped) setDispatchStale(true); }),
        api.workersStatus().then(data => { if (!stopped) setBusyWorkers((data.workers ?? []).filter(w => w.busy)); }),
        api.conversations().then(data => {
          if (stopped) return;
          const list = data.conversations ?? [];
          setConvs(list);
          // A remembered conversation that was deleted meanwhile: start fresh.
          if (restoreId.current && !list.some((c) => String(c.ID) === restoreId.current)) {
            restoreId.current = null;
            rememberActive(null);
          }
        }),
      ]);
      if (!stopped) timer = setTimeout(poll, 4000);
    };
    void poll();
    return () => { stopped = true; clearTimeout(timer); };
  }, []);

  // Shell palette intent (Task 8): the conversation list lives in Shell now,
  // so the old fc:chat-sessions / fc:chat-action window bridge is gone. The
  // palette sets an intent; "new" runs at once, "open" waits until the
  // conversation list carries the target id (the poll fills it async). The
  // nonce ref keeps StrictMode's double effect pass from consuming the same
  // intent twice.
  const consumedIntent = useRef(0);
  useEffect(() => {
    if (!intent || intent.nonce === consumedIntent.current) return;
    consumedIntent.current = intent.nonce;
    restoreId.current = null;
    if (intent.kind === "new") { onIntentDone(); void newChat(); return; }
    const c = convs.find((x) => String(x.ID) === intent.id);
    if (c) { onIntentDone(); void openConv(c); }
  }, [intent, convs]); // eslint-disable-line react-hooks/exhaustive-deps

  // Reopen the remembered conversation as soon as the list carries it (at
  // once after a page switch — Shell keeps the list — or after the first
  // poll on a reload). A conversation opened or a message sent in the
  // meantime wins.
  useEffect(() => {
    const id = restoreId.current;
    if (!id) return;
    if (active) { restoreId.current = null; return; }
    const c = convs.find((x) => String(x.ID) === id);
    if (c) { restoreId.current = null; void openConv(c); }
  }, [convs]); // eslint-disable-line react-hooks/exhaustive-deps

  // Completed runs post a receipt into their originating conversation.
  useEffect(() => {
    let stop = false;
    const tick = async () => {
      try {
        if (active && !busy) {
          const mr = await api.messages(active.ID);
          if (stop) return;
          const fresh = (mr.messages ?? []).map(messageEntry);
          const latest = fresh.at(-1);
          const receipt = latest?.meta && JSON.parse(latest.meta).background_run;
          // issue #100 N1: the server list is authoritative; a refresh that
          // changes nothing keeps the current array (and any live turn
          // bubble) untouched.
          setEntries((cur) => {
            if (fresh.length === cur.length && latest?.meta === cur.at(-1)?.meta) return cur;
            const next = supersedeWith(cur, fresh);
            return sameRows(next, cur) ? cur : next;
          });
        }
      } catch { /* transient — next tick retries */ }
    };
    const t = setInterval(tick, 6000);
    return () => { stop = true; clearInterval(t); };
  }, [active, busy]);

  function forgetRuns(id?: number) {
    // A poll started before the dismissal must not restore the cleared cards.
    dispatchVersion.current++;
    setRuns(current => current?.filter(run => id !== undefined ? run.id !== id
      : run.status === "running" || run.status === "queued") ?? null);
  }

  const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);
  const [promptReq, setPromptReq] = useState<(PromptRequest & { onConfirm: (value: string) => void }) | null>(null);

  const deleteConv = async (c: Conversation) => {
    try {
      await api.deleteConversation(c.ID);
      if (active?.ID === c.ID) { setActive(null); setEntries([]); rememberActive(null); }
      await refreshConvs();
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  const renameConv = async (c: Conversation, title: string) => {
    try {
      await api.renameConversation(c.ID, title);
      await refreshConvs();
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  // Leaving a conversation stops following its turn there (the server keeps
  // running it; coming back picks it up again).
  useEffect(() => {
    const stream = coworkStreamCtl.current;
    if (stream && stream.conv !== active?.ID) {
      stream.ctl.abort();
      if (coworkStreamCtl.current === stream) coworkStreamCtl.current = null;
      setResumeNote("");
      setBusy(false);
    }
    if (followingConv.current !== null && followingConv.current !== active?.ID) {
      followTok.current++;
      followingConv.current = null;
      setResumeNote("");
      setBusy(false);
    }
  }, [active?.ID]);

  // showTurn renders the in-progress turn into the trailing assistant bubble.
  const showTurn = (view: TurnView) => setEntries((e) => {
    const i = e.length - 1;
    if (i < 0 || e[i].role !== "assistant") return e;
    const copy = e.slice();
    copy[i] = { ...copy[i], content: view.content, meta: view.meta, jobID: view.jobID, run: view.run };
    return copy;
  });

  const applyCoworkRun = (conv: number, run: CoworkRun) => {
    if (activeRef.current?.ID !== conv) return;
    if (!run.job_id || !run.run_state) return;
    setEntries((rows) => rows.map((row) => row.jobID === run.job_id ? { ...row, run } : row));
    const pending = run.run_state === "WAITING_HUMAN_APPROVAL" ? run.pending_approvals?.[0] : null;
    setApproval((current) => {
      if (pending) return { id: pending.approval_id, version: pending.version, jobID: run.job_id, detail: pending.tool_name || pending.approval_id, conv };
      // A late snapshot must not erase a newer pending approval from SSE.
      return current?.jobID === run.job_id && current.conv === conv ? null : current;
    });
  };

  const followCoworkRun = async (conv: number, initial: CoworkRun) => {
    const ctl = new AbortController();
    const previous = coworkStreamCtl.current;
    if (previous && previous.conv !== conv) previous.ctl.abort();
    coworkStreamCtl.current = { conv, ctl };
    setBusy(true);
    let lastEventID = initial.event_seq ? String(initial.event_seq) : "";
    try {
      await streamCoworkRun(initial.job_id, ({ data }) => {
        const run = data as unknown as CoworkRun;
        lastEventID = run.event_seq ? String(run.event_seq) : lastEventID;
        applyCoworkRun(conv, run);
      }, {
        lastEventID, signal: ctl.signal,
        onState: (state) => {
          if (activeRef.current?.ID !== conv || coworkStreamCtl.current?.ctl !== ctl) return;
          if (state === "reconnecting") setResumeNote(tl(RESUME_RECONNECTING));
          if (state === "connected") setResumeNote("");
        },
      });
    } catch (ex) {
      if (activeRef.current?.ID === conv && coworkStreamCtl.current?.ctl === ctl) setErr((ex as Error).message);
    } finally {
      if (coworkStreamCtl.current?.ctl === ctl) {
        coworkStreamCtl.current = null;
        setResumeNote("");
        setBusy(false);
      }
    }
  };

  const cancelCoworkRun = async (jobID: string) => {
    try {
      await api.cancelCoworkRun(jobID);
      const run = await api.coworkRun(jobID);
      if (active) applyCoworkRun(active.ID, run);
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  // followTurn keeps showing a turn the server runs on after its stream broke,
  // or one that was already running when the conversation was opened. It
  // returns false when a conversation switch took over (busy is not ours to
  // clear then). sent/restore: the message this browser just sent — when it
  // never reached the server it goes back into the input box.
  const followTurn = async (f: { conv: number; kind: TurnKind; turnId: string | null; sent: string | null; restore: string | null }) => {
    const tok = ++followTok.current;
    followingConv.current = f.conv;
    const mine = () => followTok.current === tok && activeRef.current?.ID === f.conv;
    let failures = 0;
    setErr("");
    setResumeNote(tl(RESUME_RECONNECTING));
    try {
      while (mine()) {
        let turn: ChatTurn | null;
        try {
          turn = (await api.conversationTurn(f.conv)).turn;
        } catch (ex) {
          if (!isNetworkError(ex) || ++failures >= FOLLOW_MAX_FAILURES) {
            if (mine()) setErr(isNetworkError(ex) ? tl("一直连不上 console。这一轮可能还在后台跑，网络恢复后刷新页面查看结果") : (ex as Error).message);
            return mine();
          }
          if (mine()) setResumeNote(tl(RESUME_RECONNECTING));
          await sleep(followDelay(failures));
          continue;
        }
        failures = 0;
        if (!mine()) break;
        if (!turn || (f.turnId !== null && turn.id !== f.turnId)) {
          // No turn of ours on the server: show what it kept.
          const r = await api.messages(f.conv).catch(() => null);
          if (r && mine()) {
            const fresh = (r.messages ?? []).map(messageEntry);
            const lost = f.sent !== null && fresh.filter((m) => m.role === "user").at(-1)?.content !== f.sent;
            // A message that never arrived goes back into the composer
            // instead of staying on screen as a pending row.
            setEntries((cur) => lost ? supersedeWith(cur.filter((m) => !m.local), fresh) : supersedeWith(cur, fresh));
            if (lost) {
              if (f.restore) setInput((cur) => cur || f.restore!);
              setErr(tl("消息没发出去，已放回输入框，网络恢复后再发"));
            }
          }
          return mine();
        }
        const replay = replayTurn(f.kind, turn.events);
        showTurn(replay.view);
        if (f.kind === "chat") {
          setApproval(replay.approval && { ...replay.approval, conv: f.conv });
          if (replay.budget) setBudget(replay.budget);
          const act = turn.events.reduce<BrainActivity>((a, ev) => brainEvent(a, ev), beginBrainTurn(f.conv, turn.request));
          setBrainActivity(turn.running ? act : endBrainTurn(act));
        }
        if (!turn.running) {
          if (mine()) setEntries((e) => e.map((m) => (m.local ? { ...m, local: undefined } : m)));
          return mine();
        }
        setResumeNote(tl(RESUME_FOLLOWING));
        await sleep(2000);
      }
      return false;
    } finally {
      if (followTok.current === tok) {
        followingConv.current = null;
        setResumeNote("");
      }
    }
  };

  // A turn still running on the server (another tab, or this page reloaded
  // after the phone dropped it) is picked up when its conversation opens.
  const resumeRunningTurn = async (c: Conversation) => {
    const r = await api.conversationTurn(c.ID).catch(() => null);
    const turn = r?.turn;
    if (!turn?.running || activeRef.current?.ID !== c.ID || followingConv.current !== null) return;
    setBusy(true);
    setEntries((e) => [...e, { role: "assistant", content: "" }]);
    if (await followTurn({ conv: c.ID, kind: turn.kind, turnId: turn.id, sent: null, restore: null })) setBusy(false);
  };

  // Screen-off resume: when the phone comes back after the page was frozen,
  // the SSE socket is silently dead. A live stream (no follow loop yet) hangs
  // forever with no error, so the watchdog aborts it — the send catch then
  // replays through followTurn. A follow loop that was mid-probe may hang the
  // same way, so it is restarted from the server's turn snapshot. Short
  // visibility flickers (notification shade, app switch) leave streams alone.
  useEffect(() => {
    const onHide = () => { hiddenAt.current = Date.now(); };
    const onShow = () => {
      const gone = hiddenAt.current;
      hiddenAt.current = 0;
      if (!gone || Date.now() - gone < SCREEN_OFF_MIN_MS) return;
      const conv = activeRef.current;
      if (!conv) return;
      const cowork = coworkStreamCtl.current;
      if (cowork?.conv === conv.ID) {
        cowork.ctl.abort();
        void (async () => {
          const messages = await api.messages(conv.ID).catch(() => null);
          const activeMessage = [...(messages?.messages ?? [])].reverse().find((m) => m.job_id && activeRunState(m.Run));
          if (activeRef.current?.ID === conv.ID && activeMessage?.Run) void followCoworkRun(conv.ID, activeMessage.Run);
        })();
        return;
      }
      if (streamCtl.current !== null) {
        streamCtl.current.abort();
        return;
      }
      if (followingConv.current === null) return;
      followTok.current++; // orphan the possibly-hung follow loop
      followingConv.current = null;
      setResumeNote("");
      (async () => {
        const r = await api.conversationTurn(conv.ID).catch(() => null);
        if (!activeRef.current || activeRef.current.ID !== conv.ID) return;
        if (r?.turn?.running) {
          setBusy(true);
          setEntries((e) => (e.at(-1)?.role === "assistant" ? e : [...e, { role: "assistant" as const, content: "" }]));
          if (await followTurn({ conv: conv.ID, kind: r.turn.kind, turnId: r.turn.id, sent: null, restore: null })) setBusy(false);
          return;
        }
        const r2 = await api.messages(conv.ID).catch(() => null);
        if (!activeRef.current || activeRef.current.ID !== conv.ID) return;
        if (r2) {
          const fresh = (r2.messages ?? []).map(messageEntry);
          setEntries((cur) => supersedeWith(cur, fresh));
        }
        setBusy(false);
      })();
    };
    const onVis = () => { if (document.hidden) onHide(); else onShow(); };
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, [busy]); // eslint-disable-line react-hooks/exhaustive-deps

  const openConv = async (c: Conversation) => {
    restoreId.current = null;
    setActive(c);
    activeRef.current = c;
    setErr("");
    setConvDrawer(false);
    const r = await api.messages(c.ID);
    // A quicker click on another conversation already took over the view.
    if (activeRef.current?.ID !== c.ID) return;
    setEntries((r.messages ?? []).map(messageEntry));
    const pending = [...(r.messages ?? [])].reverse().find((m) => m.Run?.run_state === "WAITING_HUMAN_APPROVAL" && m.Run.pending_approvals?.length);
    const pendingApproval = pending?.Run?.pending_approvals?.[0];
    setApproval(pending && pendingApproval ? { id: pendingApproval.approval_id, version: pendingApproval.version, jobID: pending.job_id ?? pendingApproval.job_id ?? "", detail: pendingApproval.tool_name || pendingApproval.approval_id, conv: c.ID } : null);
    const activeMessage = [...(r.messages ?? [])].reverse().find((m) => m.job_id && activeRunState(m.Run));
    setTeamTyped([]);
    if (unread[c.ID] > 0) {
      api.ackDispatches(c.ID).then(() => setUnread((u) => ({ ...u, [c.ID]: 0 }))).catch(() => {});
    }
    if (activeMessage?.Run) void followCoworkRun(c.ID, activeMessage.Run);
    if (c.Kind !== "team" && !busy && !activeMessage) void resumeRunningTurn(c);
  };

  // Live teams polling for the Teams sidebar tab (studio status comes from
  // the shared useStudio hook).
  useEffect(() => {
    if (sideTab !== "team") return;
    const read = () => api.teamTeams().then((r) => setTeamsLive((r.teams ?? []).map((x: Record<string, any>) => ({ name: String(x.name || "") })))).catch(() => setTeamsLive([]));
    read();
    const t = setInterval(read, 10000);
    return () => clearInterval(t);
  }, [sideTab]);
  // Team group chat: clicking a team row opens (or creates) a conversation
  // bound to that team — no page navigation. Each message there assigns a
  // task to the team; replies come back via inbox polling.
  // Team replies: poll the operator inbox while a team conversation is open
  // and append new messages (server dedupes by msg_id).
  useEffect(() => {
    if (active?.Kind !== "team") return;
    const pull = async () => {
      try {
        const r = await api.teamChatPoll(active.ID);
        if ((r.messages ?? []).length) {
          // issue #100 N1: live appends dedupe against the view — a poll
          // racing the authoritative refresh cannot duplicate a row.
          setEntries((e) => mergeEntries(e, r.messages.map((m: any) => ({ role: m.role, content: m.content, meta: m.meta }))));
        }
      } catch { /* daemon offline — next tick retries */ }
      // console#79 R4: kernel-typed inbox cards (plan_approval /
      // shutdown_request) ride their own projection, not chat text.
      try {
        const t = await api.teamOp({ op: "inbox_typed", team: active.AgentName });
        setTeamTyped(((t.messages ?? []) as Record<string, any>[]).filter((c) => c && c.msg_id));
      } catch { setTeamTyped([]); }
    };
    pull();
    const t = setInterval(pull, 5000);
    return () => clearInterval(t);
  }, [active?.ID, active?.Kind]); // eslint-disable-line react-hooks/exhaustive-deps

  // Team banner: roster of the open team conversation + the daemon's
  // registered agents for the add-member picker. Reloads on switch/edit.
  const [teamRoster, setTeamRoster] = useState<string[]>([]);
// console#79 R4: pending kernel-typed inbox cards for the operator member
// (plan_approval / shutdown_request) — actionable approve/reject, not chat text.
const [teamTyped, setTeamTyped] = useState<Record<string, any>[]>([]);
const respondTyped = async (messageId: string, decision: "approve" | "reject") => {
  if (!active || active.Kind !== "team") return;
  setTeamTyped((cs) => cs.map((c) => (c.msg_id === messageId ? { ...c, pending: decision } : c)));
  try {
    await api.teamOp({ op: "inbox_respond", team: active.AgentName, message_id: messageId, decision });
    setTeamTyped((cs) => cs.filter((c) => c.msg_id !== messageId));
  } catch (ex) {
    setErr((ex as Error).message);
    setTeamTyped((cs) => cs.map((c) => (c.msg_id === messageId ? { ...c, pending: undefined } : c)));
  }
};
  const [teamPanelOpen, setTeamPanelOpen] = useState(false);
  const [teamAgentList, setTeamAgentList] = useState<Record<string, any>[]>([]);
  const [teamPickAdd, setTeamPickAdd] = useState<string[]>([]);
  const [teamPanelBusy, setTeamPanelBusy] = useState(false);
  // Steer context (issue #45 F3): the running task of the open team, if any —
  // while one is live the composer becomes a [STEER] composer and sends go
  // through teams.supplement instead of creating another task.
  const [teamRunning, setTeamRunning] = useState<{ task_id: string; title: string } | null>(null);
  const loadTeamRoster = useCallback(async (name: string) => {
    try {
      const r = await api.teamView(name);
      setTeamRoster((r.roster ?? []).map((m) => String(m.name || m.agent_id || "")).filter(Boolean));
      const running = (r.tasks ?? []).find((t) => String(t.status || "").toLowerCase() === "running");
      setTeamRunning(running ? { task_id: String(running.task_id || running.id || ""), title: String(running.title || running.description || "") } : null);
    } catch { setTeamRoster([]); setTeamRunning(null); }
  }, []);
  useEffect(() => {
    setTeamPanelOpen(false);
    if (active?.Kind !== "team" || !active.AgentName) { setTeamRoster([]); setTeamRunning(null); return; }
    loadTeamRoster(active.AgentName);
    // Keep the steer context live: a task finishing flips the composer back
    // to task-assignment mode on the next tick.
    const t = setInterval(() => loadTeamRoster(active.AgentName), 5000);
    return () => clearInterval(t);
  }, [active?.ID, active?.Kind, active?.AgentName, loadTeamRoster]); // eslint-disable-line react-hooks/exhaustive-deps
  // Team SPEC panel (issue #41): the group-chat entry point for the shared
  // SPEC.md. Read via teams.spec_read; edits persist through teams.spec_write
  // (human-direct write path, v1). A failed read (no SPEC yet) still allows
  // writing the first version.
  const [specPanelOpen, setSpecPanelOpen] = useState(false);
  const [specText, setSpecText] = useState("");
  const [specBusy, setSpecBusy] = useState(false);
  const [specErr, setSpecErr] = useState("");
  const openSpecPanel = async () => {
    if (!active?.AgentName) return;
    setSpecPanelOpen(true);
    setSpecBusy(true);
    setSpecErr("");
    try {
      const r = await api.teamOp({ op: "spec_read", team: active.AgentName });
      setSpecText(String(r.spec ?? ""));
    } catch (e) {
      setSpecText("");
      setSpecErr((e as Error).message);
    } finally {
      setSpecBusy(false);
    }
  };
  const saveSpec = async () => {
    if (!active?.AgentName || !specText.trim()) return;
    setSpecBusy(true);
    setSpecErr("");
    try {
      await api.teamOp({ op: "spec_write", team: active.AgentName, text: specText });
      setSpecPanelOpen(false);
    } catch (e) {
      setSpecErr((e as Error).message);
    } finally {
      setSpecBusy(false);
    }
  };
  // Brain indicator chip: read-only view of the chat brain configured under
  // Agents -> Workers -> Brain. Editing lives there (single owner).
  const [brainLabel, setBrainLabel] = useState("");
  useEffect(() => {
    api.orchestration().then((r) => {
      const o = r.orchestrator ?? {};
      const prov = String(o.brain_provider_id || "gateway default");
      const mdl = String(o.brain_model || "");
      setBrainLabel(mdl ? `${prov} · ${mdl}` : prov);
    }).catch(() => setBrainLabel(""));
  }, []);
  const openTeamPanel = async () => {
    setTeamPickAdd([]);
    setTeamPanelOpen(true);
    // Member picks come from the console fleet (orchestrator workers) — the
    // same source the team-creation modal uses, so create and modify always
    // offer the same roster candidates (never the daemon's raw agents).
    api.orchestration()
      .then((r) => setTeamAgentList((r.orchestrator?.workers ?? []).map((w: Record<string, any>) => ({
        agent_id: String(w.name || w.agent),
        name: String(w.name || w.agent),
        enabled: w.enabled,
      }))))
      .catch(() => setTeamAgentList([]));
  };
  const addTeamMembers = async () => {
    if (teamPickAdd.length === 0 || !active?.AgentName) return;
    setTeamPanelBusy(true);
    try {
      // One roster_register call per picked worker — partial failures stay
      // visible, the roster reloads from the daemon afterwards.
      for (const id of teamPickAdd) {
        const a = teamAgentList.find((x) => String(x.agent_id || x.name || "") === id);
        const nm = String(a?.name || id);
        await api.teamOp({
          op: "register_member",
          agent_id: id,
          name: nm,
          team: active.AgentName,
          status: "idle",
          capabilities: Array.isArray(a?.capabilities) ? a.capabilities.map(String) : [],
        });
      }
      setTeamPickAdd([]);
      setTeamPanelOpen(false);
      await loadTeamRoster(active.AgentName);
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setTeamPanelBusy(false);
    }
  };

  const openTeamChat = async (name: string) => {
    setConvDrawer(false);
    const existing = convs.find((c) => c.Kind === "team" && c.AgentName === name);
    if (existing) { await openConv(existing); return; }
    try {
      const r = await api.createConversation(`team: ${name}`, "team", name);
      await refreshConvs();
      setActive({ ID: r.id, Title: `team: ${name}`, Kind: "team", User: "", AgentName: name, Workdir: "", CreatedAt: "" });
      setEntries([]);
      setErr("");
    } catch (ex) {
      setErr((ex as Error).message);
    }
  };

  // New team modal: name + worker selection, created in place.
  const [teamModalOpen, setTeamModalOpen] = useState(false);
  const [teamName, setTeamName] = useState("");
  const [teamPicked, setTeamPicked] = useState<string[]>([]);
  const [teamWorkers, setTeamWorkers] = useState<WorkerSettings[]>([]);
  const [teamErr, setTeamErr] = useState("");
  const [teamCreating, setTeamCreating] = useState(false);
  const [teamMode, setTeamMode] = useState("default");
  // Initial SPEC (issue #41): optional textarea, collapsed by default —
  // passed through to teams.register, the daemon seeds SPEC.md with it.
  const [teamSpec, setTeamSpec] = useState("");
  const [teamSpecOpen, setTeamSpecOpen] = useState(false);
  // console#79 R1/R2/R3: per-member economics (budget/permission/allowlist),
  // playbook toggle, and the kernel #124 fan-out ladder. All opt-in —
  // defaults match the previous hardcoded payload byte-for-byte.
  const [teamMemberCfg, setTeamMemberCfg] = useState<Record<string, { budget: number; mode: string; tools: string[]; skills: string[] }>>({});
  const [teamLeadBudget, setTeamLeadBudget] = useState(200000);
  const [teamPlaybook, setTeamPlaybook] = useState(false);
  // console#79 R6: topology preset rides team metadata; max_depth is the
  // advanced kernel field (default 2 preserved); skills chips list the
  // installed SKILL.md surface (member.skills is also the persona gate).
  const [teamSkills, setTeamSkills] = useState<{ name: string }[]>([]);
  const [teamTopology, setTeamTopology] = useState("hub");
  const [teamMaxDepth, setTeamMaxDepth] = useState(2);
  const TEAM_FANOUT = { simpleMax: 5, complexMax: 15, hardMax: 20 };
  const TEAM_TOOLS = ["file_read", "file_write", "shell_exec", "web_search", "kb_search"];
  const memberCfg = (wn: string) => teamMemberCfg[wn] ?? { budget: 50000, mode: teamMode, tools: ["file_read"], skills: [] as string[] };
  const setMemberCfg = (wn: string, patch: Partial<{ budget: number; mode: string; tools: string[]; skills: string[] }>) =>
    setTeamMemberCfg((m) => ({ ...m, [wn]: { ...memberCfg(wn), ...patch } }));
  useEffect(() => {
    if (!teamModalOpen) return;
    api.orchestration().then((r) => setTeamWorkers(r.orchestrator?.workers ?? [])).catch(() => setTeamWorkers([]));
    api.skills().then((r) => setTeamSkills(r.skills ?? [])).catch(() => setTeamSkills([]));
  }, [teamModalOpen]);
  // Member context mapping (issue #41): the register payload carries a
  // resident per-member context derived from the worker config (role
  // description + key conventions). Console never reads filesystems for
  // this — workers have no per-worker AGENTS.md semantics.
  const workerContext = (w: WorkerSettings | undefined, wn: string): string =>
    [
      w?.agent ? `Role: ${w.agent} worker (${wn})` : `Role: team member (${wn})`,
      w?.model ? `Model: ${w.model}` : "",
      w?.repo ? `Repo: ${w.repo}${w.repo_branch ? ` @ ${w.repo_branch}` : ""}` : "",
      w?.isolation ? `Isolation: ${w.isolation}` : "",
      w?.memory ? `Memory: ${w.memory}` : "",
      w?.work_dir ? `Workdir: ${w.work_dir}` : "",
    ].filter(Boolean).join("\n");
  const createTeam = async () => {
    const nm = teamName.trim();
    if (!nm) { setTeamErr("team name required"); return; }
    // console#79 R3: client-side pre-validation of the kernel #124 ladder —
    // validate_brief hard-errors above FANOUT_HARD_MAX server-side.
    if (teamPicked.length > TEAM_FANOUT.hardMax) {
      setTeamErr(`fan-out ${teamPicked.length} exceeds the kernel hard max ${TEAM_FANOUT.hardMax} — split into phases or subteams`);
      return;
    }
    const members = teamPicked.map((wn) => {
      const w = teamWorkers.find((x) => (x.name || x.agent) === wn);
      const cfg = memberCfg(wn);
      return {
        name: (w?.name || w?.agent || wn).replace(/[^A-Za-z0-9_-]/g, "-"),
        role: w?.agent || "",
        skills: cfg.skills,
        // file_read by default (issue #41): members without it cannot read
        // the full SPEC.md and degrade to the injected section only.
        tool_allowlist: cfg.tools.length > 0 ? cfg.tools : ["file_read"],
        permission_mode: cfg.mode,
        budget_tokens: cfg.budget,
        max_concurrency: 1,
        context: workerContext(w, wn),
      };
    });
    if (members.length === 0) { setTeamErr("pick at least one worker"); return; }
    // console#79 R1: mirror the kernel TeamDefError rule (member budget must
    // stay <= lead budget, Deadline.child semantics) before the server does.
    const over = members.filter((m) => m.budget_tokens > teamLeadBudget);
    if (over.length > 0) {
      setTeamErr(`member budget exceeds lead budget ${teamLeadBudget}: ${over.map((m) => m.name).join(", ")}`);
      return;
    }
    setTeamCreating(true);
    setTeamErr("");
    try {
      await api.teamCreate({
        team: { name: nm, namespace_key: nm, members, lead_budget_tokens: teamLeadBudget, playbook: teamPlaybook, max_depth: teamMaxDepth, metadata: { topology: teamTopology } },
        tasks: [], lead_start: false, lead_goal: "",
        spec: teamSpec.trim(),
      });
      setTeamModalOpen(false);
      setTeamName("");
      setTeamPicked([]);
      setTeamMemberCfg({});
      setTeamSpec("");
      setTeamSpecOpen(false);
      await openTeamChat(nm);
    } catch (ex) {
      setTeamErr((ex as Error).message);
    } finally {
      setTeamCreating(false);
    }
  };
  const studioReady = studio?.daemon_running || studio?.installed;

  // New chat is a draft: no server conversation until the first message,
  // so the list never fills with empty "chat <date>" rows; send() creates
  // the conversation and selects it.
  const newChat = () => {
    restoreId.current = null;
    rememberActive(null);
    setActive(null);
    setEntries([]);
    setErr("");
    setConvDrawer(false);
    if (!matchMedia("(pointer: coarse)").matches) requestAnimationFrame(() => composerRef.current?.focus());
  };

  const pickFiles = () => fileInputRef.current?.click();
  const onFiles = async (files: FileList | null) => {
    if (!files?.length) return;
    setUploading(true);
    try {
      for (const f of Array.from(files)) {
        const r = await api.uploadAttachment(f);
        setAttachments((a) => [...a, r]);
      }
    } catch (e) {
      console.error("attachment upload failed", e);
      setErr((e as Error).message);
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  // Voice dictation via the browser Web Speech API (Chrome/Edge, on-device).
  // A local fusion-speech daemon is the fallback path later — the button
  // disables itself with a hint when the browser has no recognizer.
  const voiceSupported = typeof window !== "undefined" &&
    !!((window as any).webkitSpeechRecognition || (window as any).SpeechRecognition);
  const toggleVoice = () => {
    const SR = (window as any).webkitSpeechRecognition || (window as any).SpeechRecognition;
    if (!SR) return;
    if (listening) {
      recogRef.current?.stop();
      return;
    }
    const rec = new SR();
    rec.lang = navigator.language || "zh-CN";
    rec.interimResults = true;
    rec.continuous = false;
    rec.onresult = (ev: any) => {
      let t = "";
      for (let i = ev.resultIndex; i < ev.results.length; i++) t += ev.results[i][0].transcript;
      setInput((cur) => (cur ? cur + t : t));
    };
    rec.onend = () => setListening(false);
    rec.onerror = (ev: any) => {
      console.error("speech recognition error", ev?.error);
      setListening(false);
    };
    recogRef.current = rec;
    setListening(true);
    rec.start();
  };

  // settleSent ends the local life of the rows send() added. A clean turn
  // just drops the markers (the streamed bubble stays as it is); a turn that
  // reported an error asks the server what it kept, and a message it never
  // stored stays on screen as "not delivered" with a retry.
  const settleSent = async (conv: number, check: boolean) => {
    if (activeRef.current?.ID !== conv) return;
    if (!check) {
      setEntries((e) => e.map((m) => (m.local ? { ...m, local: undefined } : m)));
      return;
    }
    const r = await api.messages(conv).catch(() => null);
    if (!r || activeRef.current?.ID !== conv) return;
    const fresh = (r.messages ?? []).map(messageEntry);
    setEntries((cur) => settleLocal(cur, fresh));
  };

  const retrySend = (index: number) => {
    const row = entries[index];
    if (!row || busy) { if (busy) flashHint(tl(BUSY_HINT)); return; }
    // Drop the failed question and its error bubble, then send it again.
    setEntries((e) => e.filter((m, i) => !(m.local === "failed" && i >= index)));
    void send(row.content);
  };

  const withAttachments = (text: string) => text + attachments.map((a) =>
    `\n\n[attachment: ${a.name} (${Math.max(1, Math.round(a.size / 1024))} KB) — GET /api/attachments/read?artifact_id=${a.artifact_id}&offset=0&max_bytes=65536; follow next_offset until eof, do not read the whole file at once]`).join("");

  // send posts the composer text, or `retry` — a message that was not
  // delivered, re-sent from its bubble (the composer is left alone then).
  const send = async (retry?: string) => {
    const text = (retry ?? input).trim();
    if (!text) return;
    if (busy) {
      if (retry !== undefined) { flashHint(tl(BUSY_HINT)); return; }
      setQueued((q) => [...q, { conv: activeRef.current?.ID ?? null, text: withAttachments(text), at: 0 }]);
      setInput("");
      setAttachments([]);
      return;
    }
    if (matchMedia("(pointer: coarse)").matches && document.activeElement instanceof HTMLTextAreaElement) {
      document.activeElement.blur();
    }
    // Mid-run steering (issue #45 F3): while the open team has a running
    // task, a plain send becomes a supplement into that run instead of a new
    // task — receipt states render on the steer bubble.
    if (active?.Kind === "team" && teamRunning && !text.startsWith("@")) {
      await sendSteer(text);
      return;
    }
    // Attachments pass the artifact_id reference, never the content: the
    // model pulls segments through the read API (byte-range with continuation
    // metadata), so a single call can never push a whole large document into
    // the context and the chat bubble stays small.
    const full = retry === undefined ? withAttachments(text) : text;
    // @agent mention hands the message off explicitly; anything else is a
    // plain brain chat turn (orchestration lets the brain dispatch workers).
    // Named workers dispatch in the background — same pipeline as a brain
    // run_agent with no brain turn in front, so the chat stays usable —
    // while bare CLI agents keep the live-streaming foreground run.
    const mm = text.match(/@([a-zA-Z0-9_-]+)/);
    const mentioned = mm ? detectedAgents.find((a) => a.name === mm[1]) : null;
    if (mentioned?.is_worker) {
      await dispatchWorkerTask(text, mentioned.name, requiresRepo.current?.checked ?? false);
      return;
    }
    if (mentioned) {
      await runAgentTask(text, mentioned.name);
      return;
    }
    if (active?.Kind !== "team" && !gwProvider && providers.length === 0) {
      setErr("no enabled provider — set one up on the Models page first");
      return;
    }
    setBusy(true);
    setErr("");
    if (retry === undefined) {
      setInput("");
      setAttachments([]);
    }
    let brainConversation: number | undefined;
    let ownBusy = true;
    let sawError = false;
    const turnId = newTurnId();
    const ctl = new AbortController();
    streamCtl.current = ctl;
    try {
      let conv = active;
      if (!conv) {
        // Show the message at once, before the conversation round trip.
        setEntries([{ role: "user", content: full, local: "sending" }, { role: "assistant", content: "", local: "sending" }]);
        const r = await api.createConversation(text.slice(0, 40), "chat");
        conv = { ID: r.id, Title: text.slice(0, 40), Kind: "chat", User: "", AgentName: "", Workdir: "", CreatedAt: "" };
        restoreId.current = null;
        setActive(conv);
        activeRef.current = conv;
        setArrivedId(conv.ID);
        await refreshConvs();
      } else {
        setEntries((e) => [...e, { role: "user", content: full, local: "sending" }, { role: "assistant", content: "", local: "sending" }]);
      }
      const idx = conv.ID;
      // The user may switch conversations while this turn streams (switching
      // is never blocked). Every view write below must confirm this
      // conversation is still the one on screen, or conv A's stream paints
      // into conv B's timeline until the turn ends.
      const onConv = () => activeRef.current?.ID === idx;
      if (conv.Kind !== "team") {
        brainConversation = idx;
        setBrainActivity(beginBrainTurn(idx, text));
      }
      let view = emptyTurn();
      // issue #100 N2: render at most once per reveal window — arrival
      // lumps smooth out; the final flushNow keeps the last text exact.
      const reveal = createPacer(() => { if (onConv()) showTurn(view); });
      await streamPOST("/api/chat", { conversation_id: idx, content: full, orchestrate, turn_id: turnId }, (ev) => {
        if (brainConversation !== undefined) {
          setBrainActivity(prev => prev && prev.conversation === brainConversation ? brainEvent(prev, ev) : prev);
        }
        view = applyChatEvent(view, ev);
        reveal.tick();
        if (ev.type === "approval" || ev.type === "tool" || ev.type === "cowork_run") {
          setApproval((cur) => {
            const next = approvalAfter(cur && cur.conv === idx ? cur : null, ev);
            if (next) return { ...next, conv: idx };
            return cur && cur.conv !== idx ? cur : null;
          });
        }
        if (ev.type === "budget") setBudget({ spent: (ev.spent as number) ?? 0, limit: (ev.limit as number) ?? 0 });
        // Feedback trigger paths: stream errors offer to draft an issue; the
        // suggest_feedback tool fetches the stashed brain draft for the card.
        if (ev.type === "error") { sawError = true; notifyFeedbackError(String(ev.text ?? "")); }
        if (ev.type === "tool" && ev.tool === "suggest_feedback") {
          api.feedbackDraftLatest(idx).then((d) => notifyFeedbackSuggestion(d)).catch(() => {});
        }
      }, ctl.signal);
      reveal.flushNow();
      await settleSent(idx, sawError);
    } catch (ex) {
      if ((isNetworkError(ex) || isAbort(ex)) && brainConversation !== undefined) {
        // The stream broke, not the turn: the server keeps running it.
        ownBusy = await followTurn({ conv: brainConversation, kind: "chat", turnId, sent: full, restore: text });
      } else if (ex instanceof ApiError && ex.status === 409 && brainConversation !== undefined) {
        // The server is still finishing another turn here (e.g. the brain
        // reporting on a finished worker): nothing was stored, so the
        // message waits at the head of the queue and goes out after it.
        const conv = brainConversation;
        setEntries((e) => e.filter((m) => !m.local));
        setQueued((q) => [{ conv, text: full, at: Date.now() + 3000 }, ...q]);
      } else {
        const message = isNetworkError(ex) || isAbort(ex) ? tl(NETWORK_DOWN) : (ex as Error).message;
        if (isNetworkError(ex) || isAbort(ex)) {
          // Never reached the server: the text goes back into the composer.
          setInput((cur) => cur || text);
          setEntries((e) => e.filter((m) => !m.local));
        } else if (brainConversation !== undefined) {
          await settleSent(brainConversation, true);
        } else {
          // The conversation could not even be created: keep the question.
          setEntries((e) => e.filter((m) => !(m.local && m.role === "assistant" && !m.content))
            .map((m) => (m.local ? { ...m, local: "failed" as const } : m)));
        }
        setErr(message);
        notifyFeedbackError(message);
        setBrainActivity(prev => prev && prev.conversation === brainConversation ? brainEvent(prev, { type: "error", text: message }) : prev);
      }
    } finally {
      if (streamCtl.current === ctl) streamCtl.current = null;
      setBrainActivity(prev => prev && prev.conversation === brainConversation ? endBrainTurn(prev) : prev);
      if (ownBusy) setBusy(false);
    }
  };

  const sendRef = useRef(send);
  sendRef.current = send;
  useEffect(() => {
    if (busy || queued.length === 0) return;
    const next = queued[0];
    if (next.conv !== null && next.conv !== active?.ID) return;
    const t = setTimeout(() => {
      setQueued((q) => q.filter((x) => x !== next));
      void sendRef.current(next.text);
    }, Math.max(0, next.at - Date.now()));
    return () => clearTimeout(t);
  }, [busy, queued, active?.ID]);
  const queuedHere = queued.filter((q) => q.conv === null || q.conv === active?.ID);

  // sendSteer pushes one supplement into the running task and renders the
  // receipt transition on the steer bubble (pending -> delivered n/3 /
  // delivered_as_inbox). Cap errors surface the reason copy.
  const sendSteer = async (text: string) => {
    if (!active || active.Kind !== "team" || !teamRunning) return;
    const task = teamRunning;
    setBusy(true);
    setErr("");
    setInput("");
    setAttachments([]);
    const meta = JSON.stringify({ steer: true, task_id: task.task_id, receipt: "pending" });
    setEntries((e) => [...e, { role: "user", content: text, meta }]);
    try {
      const r = await api.teamOp({ op: "supplement", team: active.AgentName, task_id: task.task_id, text });
      const receipt = String(r.receipt || "delivered");
      const used = Number(r.steers_used || 0);
      setEntries((e) =>
        e.map((m) =>
          m.meta === meta
            ? { ...m, meta: JSON.stringify({ steer: true, task_id: task.task_id, receipt, steers_used: used }) }
            : m
        )
      );
    } catch (ex) {
      const ae = ex as ApiError;
      setEntries((e) =>
        e.map((m) =>
          m.meta === meta
            ? { ...m, meta: JSON.stringify({ steer: true, task_id: task.task_id, receipt: "failed", error: ae.message }) }
            : m
        )
      );
      setErr(ae.reason_code ? `${ae.message} [${ae.reason_code}]` : ae.message);
    } finally {
      setBusy(false);
    }
  };

  // @worker mention fires a direct background dispatch (POST /api/agent/run
  // with background) — the run lands in the dispatch panel and its result is
  // appended to this conversation when finished, no brain turn in front.
  const dispatchWorkerTask = async (text: string, worker: string, requiresRepo: boolean) => {
    if (!text || busy || !worker) return;
    setBusy(true);
    setErr("");
    setInput("");
    setAttachments([]);
    try {
      let conv = active;
      if (!conv) {
        const r = await api.createConversation(text.slice(0, 40), "agent", worker, "");
        conv = { ID: r.id, Title: text.slice(0, 40), Kind: "agent", User: "", AgentName: worker, Workdir: "", CreatedAt: "" };
        setActive(conv);
        await refreshConvs();
      }
      const r = await api.agentRun({ conversation_id: conv.ID, agent: worker, task: text, workdir: "", background: true, requires_repo: requiresRepo });
      setEntries((e) => [...e, { role: "user", content: text }, { role: "assistant", content: r.note || "dispatched as background run — progress in the dispatch panel" }]);
    } catch (ex) {
      setErr((ex as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const runAgentTask = async (text: string, agent: string) => {
    if (!text || busy || !agent) return;
    setBusy(true);
    setErr("");
    setInput("");
    let convId: number | undefined;
    let ownBusy = true;
    const turnId = newTurnId();
    const ctl = new AbortController();
    streamCtl.current = ctl;
    try {
      let conv = active;
      if (!conv || conv.Kind !== "agent" || conv.AgentName !== agent) {
        const r = await api.createConversation(text.slice(0, 40), "agent", agent, "");
        conv = { ID: r.id, Title: text.slice(0, 40), Kind: "agent", User: "", AgentName: agent, Workdir: "", CreatedAt: "" };
        setActive(conv);
        setEntries([]);
        await refreshConvs();
      }
      convId = conv.ID;
      // Same conversation guard as the chat send: the stream must not paint
      // into another conversation's timeline if the user switches away.
      const onConv = () => activeRef.current?.ID === convId;
      if (onConv()) setEntries((e) => [...e, { role: "user", content: text }, { role: "assistant", content: "" }]);
      let view = emptyTurn();
      const reveal = createPacer(() => { if (onConv()) showTurn(view); });
      await streamPOST("/api/agent/run", { conversation_id: conv.ID, agent, task: text, workdir: "", turn_id: turnId }, (ev) => {
        view = applyAgentEvent(view, ev);
        reveal.tick();
        if (ev.type === "error") notifyFeedbackError(String(ev.text ?? ""));
      }, ctl.signal);
      reveal.flushNow();
    } catch (ex) {
      if ((isNetworkError(ex) || isAbort(ex)) && convId !== undefined) {
        ownBusy = await followTurn({ conv: convId, kind: "agent", turnId, sent: text, restore: text });
      } else {
        if (isNetworkError(ex) || isAbort(ex)) setInput((cur) => cur || text);
        const agentErr = isNetworkError(ex) || isAbort(ex) ? tl(NETWORK_DOWN) : (ex as Error).message;
        setErr(agentErr);
        notifyFeedbackError(agentErr);
      }
    } finally {
      if (streamCtl.current === ctl) streamCtl.current = null;
      if (ownBusy) setBusy(false);
    }
  };

  // Only the workers the user created are @-mention targets; the bare CLI
  // adapters (claude, codex, agy…) are tools those workers run on.
  const detectedAgents = agents.filter((a) => a.detected && a.is_worker);

  // @mention: while typing an "@name" token at the end of the input, offer
  // completing agents; sending a message that @mentions one hands it off.
  // Matching is fuzzy: names starting with the query rank first, names
  // containing it anywhere follow ("code" offers fusion-code, then
  // anything with "code" in the name).
  const mm = /@([a-zA-Z0-9_-]*)$/.exec(input);
  const mentionQuery = mm ? mm[1] : null;
  const mentionOptions = mentionQuery === null
    ? []
    : detectedAgents
        .filter((a) => a.name.toLowerCase().includes(mentionQuery.toLowerCase()))
        .sort((x, y) => {
          const qx = x.name.toLowerCase().startsWith(mentionQuery.toLowerCase()) ? 0 : 1;
          const qy = y.name.toLowerCase().startsWith(mentionQuery.toLowerCase()) ? 0 : 1;
          return qx - qy || x.name.localeCompare(y.name);
        });
  const insertMention = (name: string) => {
    const next = input.replace(/@([a-zA-Z0-9_-]*)$/, `@${name} `);
    setInput(next);
    // Restore composer focus with the caret right after "@name " so the
    // user keeps typing the task without re-clicking the textarea.
    const pos = next.length;
    requestAnimationFrame(() => {
      const el = composerRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(pos, pos);
    });
  };
  const mentionedAgent = (() => {
    const m = input.match(/@([a-zA-Z0-9_-]+)/);
    return m ? detectedAgents.find((a) => a.name === m[1]) : null;
  })();

  // Progress line: on the reply bubble of the turn the brain is (or was
  // last) working on in this conversation.
  const brainHere = brainActivity && active && active.Kind !== "team" && brainActivity.conversation === active.ID ? brainActivity : null;
  const progressUser = brainHere
    ? entries.reduce((at, m, i) => (m.role === "user" && m.content.startsWith(brainHere.request) ? i : at), -1)
    : -1;
  const progressAt = progressUser < 0 ? -1 : entries.findIndex((m, i) => i > progressUser && m.role === "assistant");
  const railTurns: RailTurn[] = [];
  entries.forEach((m, i) => {
    if (m.role !== "user") return;
    let reply = "";
    for (let j = i + 1; j < entries.length && entries[j].role !== "user"; j++) {
      if (entries[j].role === "assistant" && entries[j].content) { reply = entries[j].content; break; }
    }
    const state = m.local === "failed" ? "fail" : i === progressUser && brainHere && !brainHere.finished ? turnState(brainHere) : "done";
    railTurns.push({ entry: i, question: m.content, reply, state });
  });
  // Conversation list: what a conversation is doing right now — the live
  // brain turn (this browser streams it) or background runs it dispatched.
  const convLive = (id: number): { state: "run" | "wait"; text: string; since: number } | null => {
    if (brainActivity && !brainActivity.finished && brainActivity.conversation === id) {
      const step = brainActivity.steps.at(-1);
      return {
        state: turnState(brainActivity) === "wait" ? "wait" : "run",
        text: step ? (step.detail ? `${step.label} · ${step.detail}` : step.label) : brainActivity.phase,
        since: brainActivity.startedAt,
      };
    }
    const bg = (runs ?? []).filter((r) => r.conversation_id === id && (r.status === "running" || r.status === "queued"));
    if (!bg.length) return null;
    const r = bg[0];
    return {
      state: "run",
      text: `@${r.worker} ${r.status === "queued" ? "queued" : "running"}${bg.length > 1 ? ` +${bg.length - 1}` : ""}`,
      since: r.status === "running" ? Date.now() - r.elapsed_s * 1000 : 0,
    };
  };
  // Phones keep the list in a drawer: the menu button carries a dot when
  // another conversation is working, finished something unseen, or waits.
  const others = convs.filter((c) => c.ID !== active?.ID);
  const elsewhere = others.some((c) => convLive(c.ID)?.state === "wait") ? "wait"
    : others.some((c) => unread[c.ID] > 0 || convLive(c.ID)) ? "news" : null;

  const activeCoworkJob = [...entries].reverse().find((m) => m.jobID && activeRunState(m.run))?.jobID;

  return (
    <div className="chat-layout flex h-full">
      {convDrawer && (
        <div className="fixed inset-0 z-30 bg-black/40 lg:hidden" onClick={() => setConvDrawer(false)} />
      )}
      {/* Leftmost vertical rail: Chats / Teams switcher. Clicking an icon
          swaps the history column beside it — no top tabs. */}
      <div className="hidden w-12 shrink-0 flex-col items-center gap-1.5 border-r lg:flex border-zinc-200/80 bg-zinc-100/60 py-3 dark:border-zinc-800 dark:bg-zinc-900/60">
        <button
          onClick={() => setSideTab("chat")}
          title={tl("Chats")}
          className={`flex h-9 w-9 items-center justify-center rounded-xl transition-colors ${
            sideTab === "chat"
              ? "bg-indigo-600 text-white shadow-sm"
              : "text-zinc-400 hover:bg-zinc-200/60 hover:text-zinc-600 dark:hover:bg-zinc-800/60 dark:hover:text-zinc-300"
          }`}
        >
          <MessageSquare size={17} />
        </button>
        <button
          onClick={() => setSideTab("team")}
          title={tl("Teams")}
          className={`flex h-9 w-9 items-center justify-center rounded-xl transition-colors ${
            sideTab === "team"
              ? "bg-indigo-600 text-white shadow-sm"
              : "text-zinc-400 hover:bg-zinc-200/60 hover:text-zinc-600 dark:hover:bg-zinc-800/60 dark:hover:text-zinc-300"
          }`}
        >
          <Users size={17} />
        </button>
      </div>
      <aside
        className={`${convDrawer ? "fixed inset-y-0 left-0 z-40 flex w-72 shadow-xl" : "hidden"} flex-col border-r border-zinc-200/80 dark:border-zinc-800 bg-white lg:static lg:flex lg:w-64 lg:shadow-none lg:bg-white/40 dark:bg-zinc-900 dark:lg:bg-zinc-900/40`}
      >
        {/* Below lg the icon rail is hidden (it cost 48px of a phone width and
            switched a column that is only visible inside the drawer); the
            drawer carries the Chats / Teams switch itself. */}
        <div className="flex gap-1 px-3 pt-3 lg:hidden" role="tablist" aria-label={tl("History")}>
          {([["chat", "Chats", MessageSquare], ["team", "Teams", Users]] as const).map(([id, label, Icon]) => (
            <button key={id} type="button" role="tab" aria-selected={sideTab === id} onClick={() => setSideTab(id)}
              className={`flex flex-1 items-center justify-center gap-1.5 rounded-lg py-1.5 text-sm font-medium transition-colors ${
                sideTab === id ? "bg-indigo-600 text-white shadow-sm" : "text-zinc-500 hover:bg-zinc-200/60 dark:text-zinc-400 dark:hover:bg-zinc-800/60"}`}>
              <Icon size={15} /> {label}
            </button>
          ))}
        </div>
        <div className="p-3">
          {sideTab === "chat" ? (
            <Button variant="outline" className="w-full" onClick={newChat}>
              <Plus size={14} /> {tl("New chat")}
            </Button>
          ) : (
            <Button variant="outline" className="w-full" onClick={() => setTeamModalOpen(true)} disabled={!studioReady}>
              <Plus size={14} /> {tl("New team")}
            </Button>
          )}
        </div>
        {sideTab === "team" && <div className="mx-3 mb-2"><StudioStatusCard showRunningChip /></div>}
        <div className="flex-1 overflow-y-auto px-2 pb-3 space-y-1">
          {sideTab === "team" && studioReady && teamsLive.map((t) => (
            <button
              key={String(t.name)}
              onClick={() => openTeamChat(String(t.name))}
              className="flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-sm hover:bg-zinc-200/60 dark:hover:bg-zinc-800/60"
            >
              <Users size={14} className="shrink-0 text-indigo-500" />
              <span className="truncate">{String(t.name)}</span>
            </button>
          ))}
          {sideTab === "team" && studioReady && teamsLive.length === 0 && (
            <p className="px-3 py-2 text-xs text-zinc-400">{tl("No live teams yet — create one from chat (orchestrate on) or with New team.")}</p>
          )}
          {sideTab === "chat" && convs.map((c) => {
            const live = convLive(c.ID);
            return (
            <div
              key={c.ID}
              className={`group flex w-full items-center gap-1 rounded-xl pr-1 text-sm ${
                active?.ID === c.ID
                  ? "bg-indigo-500/10 text-indigo-600 dark:text-indigo-400"
                  : "hover:bg-zinc-200/60 dark:hover:bg-zinc-800/60"
              } ${arrivedId === c.ID ? "conv-sent" : ""}`}
            >
              <button
                onClick={() => openConv(c)}
                className={`flex min-w-0 flex-1 gap-2 rounded-xl px-3 py-2 text-left ${live ? "items-start" : "items-center"}`}
              >
                {c.Kind === "agent" ? <Bot size={14} className={`shrink-0 ${live ? "mt-0.5" : ""}`} /> : <MessageSquare size={14} className={`shrink-0 ${live ? "mt-0.5" : ""}`} />}
                {live ? (
                  <span className="min-w-0 flex-1">
                    <span className="block truncate">{c.Title || `#${c.ID}`}</span>
                    <span className="conv-live" data-state={live.state} title={live.text}>
                      <span className="conv-bars" aria-hidden="true"><i /><i /><i /></span>
                      <span className="min-w-0 flex-1 truncate">{live.text}</span>
                      {live.since > 0 && <Elapsed since={live.since} />}
                    </span>
                  </span>
                ) : (
                  <span className="truncate">{c.Title || `#${c.ID}`}</span>
                )}
                {unread[c.ID] > 0 && (
                  <span className="ml-auto flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-indigo-500 px-1.5 text-[10px] font-semibold text-white" title={`${unread[c.ID]} finished background run(s) not seen yet`}>
                    {unread[c.ID]}
                  </span>
                )}
              </button>
              <button
                onClick={() => setPromptReq({ title: "Rename conversation", initial: c.Title, confirmLabel: "Rename", onConfirm: (title) => { void renameConv(c, title); } })}
                title={tl("Rename")}
                className="hidden shrink-0 rounded-lg p-1 text-zinc-400 hover:text-indigo-500 group-hover:block"
              >
                <Pencil size={13} />
              </button>
              <button
                onClick={() => setConfirmReq({ title: "Delete conversation", body: `Delete "${c.Title || "#" + c.ID}" and its messages?`, confirmLabel: "Delete", danger: true, onConfirm: () => { void deleteConv(c); } })}
                title={tl("Delete")}
                className="hidden shrink-0 rounded-lg p-1 text-zinc-400 hover:text-red-500 group-hover:block"
              >
                <Trash2 size={13} />
              </button>
            </div>
            );
          })}
        </div>
      </aside>
      <ConfirmDialog request={confirmReq} onCancel={() => setConfirmReq(null)} />
      <PromptDialog request={promptReq} onCancel={() => setPromptReq(null)} />

      <div className="flex flex-1 flex-col min-w-0">
        <div className="chat-toolbar border-b border-zinc-200/80 dark:border-zinc-800 text-sm">
          <button
            onClick={() => setConvDrawer(true)}
            title={tl("Conversations")}
            className="relative lg:hidden flex items-center rounded-xl border border-zinc-200/80 px-2.5 py-1.5 text-xs text-zinc-500 dark:border-zinc-800 dark:text-zinc-400"
          >
            <Menu size={16} />
            {elsewhere && (
              <span className={`absolute right-1 top-1 h-2 w-2 rounded-full ring-2 ring-white dark:ring-zinc-950 ${elsewhere === "wait" ? "bg-amber-500" : "bg-indigo-500"}`}
                aria-label={tl("Another conversation has news")} />
            )}
          </button>
          <div className="chat-tool-settings">
            <button
              onClick={() => setOrchestrate((v) => !v)}
              aria-pressed={orchestrate}
              title={orchestrate ? tl("Orchestration ON — the brain can dispatch workers (list_agents / run_agent / read_artifact). Click to turn off.") : tl("Orchestration OFF — plain chat with the brain model. Click to let the brain dispatch workers.")}
              className={`flex items-center gap-1.5 rounded-xl border px-2.5 py-1.5 text-xs transition-colors ${
                orchestrate
                  ? "border-indigo-500/40 bg-indigo-500/10 text-indigo-500"
                  : "border-zinc-200/80 text-zinc-400 hover:text-zinc-600 dark:border-zinc-800 dark:hover:text-zinc-300"
              }`}
            >
              <Network size={14} aria-hidden="true" /><span className="chat-orchestration-label">orchestrate: {orchestrate ? "on" : "off"}</span>
            </button>
            {brainLabel && (
              <span
                title={`Chat brain: ${brainLabel} — change it under Agents > Workers > Brain`}
                className="flex items-center gap-1.5 rounded-xl border border-zinc-200/80 px-2.5 py-1.5 text-xs text-zinc-500 dark:border-zinc-800 dark:text-zinc-400"
              >
                <Brain size={14} className="text-indigo-500" /><span className="chat-brain-label">{tl("Brain")}</span>
              </span>
            )}
            {budget && budget.limit > 0 && (() => {
              const pct = Math.min(100, Math.round((budget.spent / budget.limit) * 100));
              return (
                <span
                  data-chat-budget=""
                  title={`Conversation token budget: ${budget.spent.toLocaleString()} / ${budget.limit.toLocaleString()} tokens (${pct}%)`}
                  className="flex items-center gap-1.5 rounded-xl border border-zinc-200/80 px-2.5 py-1.5 text-xs text-zinc-500 dark:border-zinc-800 dark:text-zinc-400"
                >
                  <Gauge size={14} className={pct >= 90 ? "text-red-500" : pct >= 70 ? "text-amber-500" : "text-emerald-500"} />
                  <span className="tabular-nums">{pct}%</span>
                  <span className="h-1 w-14 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-700">
                    <span
                      className={`block h-full rounded-full ${pct >= 90 ? "bg-red-500" : pct >= 70 ? "bg-amber-500" : "bg-emerald-500"}`}
                      style={{ width: `${pct}%` }}
                    />
                  </span>
                </span>
              );
            })()}
          </div>
        </div>
        {active?.Kind === "team" && (
          <div className="border-b border-zinc-200/80 dark:border-zinc-800 bg-indigo-500/5 px-4 py-2">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="flex items-center gap-1.5 text-sm font-medium text-indigo-600 dark:text-indigo-400" title={tl("Team conversation — each message assigns a task to the team; replies appear here via inbox polling")}>
                <Users size={15} /> team: {active.AgentName}
              </span>
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                {teamRoster.map((m) => (
                  <span key={m} className="rounded-lg border border-zinc-200/80 bg-white px-2 py-0.5 text-xs text-zinc-600 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300">{m}</span>
                ))}
                {teamRoster.length === 0 && <span className="text-xs text-zinc-400">{tl("no roster yet")}</span>}
              </div>
            </div>
            {teamTyped.length > 0 && (
              <div className="mt-2 flex flex-wrap gap-2">
                {teamTyped.map((card) => (
                  <div key={String(card.msg_id)} className="rounded-xl border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-xs">
                    <div className="flex items-center gap-1.5 font-medium text-amber-600 dark:text-amber-400">
                      {String(card.kind || card.type) === "shutdown_request" ? <CirclePause size={13} /> : <FileText size={13} />}
                      {String(card.kind || card.type)} {tl("· from")} {String(card.sender || card.from || "?")}
                    </div>
                    <p className="mt-1 max-w-md whitespace-pre-wrap text-zinc-600 dark:text-zinc-300">{String(card.body || "")}</p>
                    {card.answered ? (
                      <span className="mt-1 inline-block text-zinc-400">answered</span>
                    ) : (
                      <div className="mt-1.5 flex gap-1.5">
                        <button
                          onClick={() => respondTyped(String(card.msg_id), "approve")}
                          disabled={!!card.pending}
                          className="rounded-lg bg-emerald-500/10 px-2 py-0.5 font-medium text-emerald-600 hover:bg-emerald-500/20 disabled:opacity-50 dark:text-emerald-400"
                        >approve</button>
                        <button
                          onClick={() => respondTyped(String(card.msg_id), "reject")}
                          disabled={!!card.pending}
                          className="rounded-lg bg-red-500/10 px-2 py-0.5 font-medium text-red-600 hover:bg-red-500/20 disabled:opacity-50 dark:text-red-400"
                        >reject</button>
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <button
                onClick={openSpecPanel}
                title={tl("View / edit the team SPEC.md (shared conventions injected into every member turn)")}
                className="ml-auto flex items-center gap-1 rounded-xl border border-zinc-200/80 px-2.5 py-1.5 text-xs text-zinc-500 hover:text-indigo-600 dark:border-zinc-800 dark:text-zinc-400 dark:hover:text-indigo-400"
              >
                <FileText size={13} /> SPEC
              </button>
              <button
                onClick={openTeamPanel}
                title={tl("Manage members")}
                className="flex items-center gap-1 rounded-xl border border-zinc-200/80 px-2.5 py-1.5 text-xs text-zinc-500 hover:text-indigo-600 dark:border-zinc-800 dark:text-zinc-400 dark:hover:text-indigo-400"
              >
                <Pencil size={13} /> members
              </button>
            </div>
            {teamPanelOpen && (
              <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onClick={() => !teamPanelBusy && setTeamPanelOpen(false)}>
                <div className="w-full max-w-md rounded-2xl border border-zinc-200/80 bg-white p-5 shadow-lg dark:border-zinc-800 dark:bg-zinc-900" onClick={(e) => e.stopPropagation()}>
                  <h3 className="mb-3 flex items-center gap-2 text-sm font-semibold"><Users size={16} /> {tl("Manage members — team:")} {active.AgentName}</h3>
                  <p className="mb-2 text-xs font-medium text-zinc-500">{tl("Current members (")}{teamRoster.length})</p>
                  <div className="mb-3 flex flex-wrap gap-1.5">
                    {teamRoster.map((m) => (
                      <span key={m} className="rounded-lg bg-zinc-100 px-2 py-0.5 text-xs dark:bg-zinc-800">{m}</span>
                    ))}
                    {teamRoster.length === 0 && <span className="text-xs text-zinc-400">{tl("no roster yet")}</span>}
                  </div>
                  <p className="mb-2 text-xs font-medium text-zinc-500">{tl("Workers — check to add to the team")}</p>
                  {teamAgentList.length === 0 && (
                    <p className="mb-2 text-xs text-amber-600 dark:text-amber-400">{tl("no workers configured — add them on the Dashboard Workers tab")}</p>
                  )}
                  <div className="mb-3 max-h-56 space-y-1 overflow-y-auto">
                    {teamAgentList.filter((a) => a.enabled !== false && !teamRoster.includes(String(a.agent_id || a.name || ""))).map((a) => {
                      const id = String(a.agent_id || a.name || "");
                      const on = teamPickAdd.includes(id);
                      return (
                        <label key={id} className="flex cursor-pointer items-center gap-2 rounded-xl px-2 py-1.5 text-sm hover:bg-zinc-200/60 dark:hover:bg-zinc-800/60">
                          <input type="checkbox" checked={on} className="h-4 w-4 rounded border-zinc-300 text-indigo-600"
                            onChange={() => setTeamPickAdd(on ? teamPickAdd.filter((x) => x !== id) : [...teamPickAdd, id])} />
                          <span className="font-medium">{String(a.name || id)}</span>
                          <span className="text-xs text-zinc-500">{id}</span>
                        </label>
                      );
                    })}
                  </div>
                  <div className="flex justify-end gap-2">
                    <Button variant="outline" onClick={() => setTeamPanelOpen(false)} disabled={teamPanelBusy}>{tl("Cancel")}</Button>
                    <Button onClick={addTeamMembers} disabled={teamPickAdd.length === 0 || teamPanelBusy}>
                      {teamPanelBusy ? <Loader2 size={14} className="animate-spin" /> : <Plus size={14} />}
                      {tl("Add")} {teamPickAdd.length > 0 ? `${teamPickAdd.length} member${teamPickAdd.length > 1 ? "s" : ""}` : "members"}
                    </Button>
                  </div>
                </div>
              </div>
            )}
            {specPanelOpen && (
              <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onClick={() => !specBusy && setSpecPanelOpen(false)}>
                <div className="w-full max-w-2xl rounded-2xl border border-zinc-200/80 bg-white p-5 shadow-lg dark:border-zinc-800 dark:bg-zinc-900" onClick={(e) => e.stopPropagation()}>
                  <h3 className="mb-1 flex items-center gap-2 text-sm font-semibold"><FileText size={16} /> {tl("Team SPEC —")} {active.AgentName}</h3>
                  <p className="mb-3 text-xs text-zinc-400">{tl("Shared conventions injected into every member turn; members also read the full file with file_read. Saving writes SPEC.md on the daemon.")}</p>
                  {specErr && <p className="mb-2 text-sm text-red-500">{specErr}</p>}
                  {specBusy && !specText ? (
                    <p className="mb-3 flex items-center gap-1.5 text-sm text-zinc-400"><Loader2 size={14} className="animate-spin" /> {tl("loading…")}</p>
                  ) : (
                    <Textarea rows={14} value={specText} onChange={(e) => setSpecText(e.target.value)}
                      className="font-mono text-xs" placeholder="# SPEC" />
                  )}
                  <div className="mt-3 flex justify-end gap-2">
                    <Button variant="outline" onClick={() => setSpecPanelOpen(false)} disabled={specBusy}>{tl("Cancel")}</Button>
                    <Button onClick={saveSpec} disabled={specBusy || !specText.trim()}>
                      {specBusy ? <Loader2 size={14} className="animate-spin" /> : <FileText size={14} />} {tl("Save SPEC")}
                    </Button>
                  </div>
                </div>
              </div>
            )}
          </div>
        )}


        <div className="relative flex min-h-0 flex-1 flex-col overflow-x-clip">
        <DispatchFloat runs={runs} stale={dispatchStale} open={rail.open} onToggle={() => rail.setOpen(!rail.open)} />
        <div ref={messageListRef} className="min-h-0 flex-1 overflow-y-auto p-4 space-y-3">
          {entries.length === 0 && (
            <div className="flex h-full items-center justify-center text-sm text-zinc-400">
              {tl("Send a message to chat — type @ to hand the task to a coding agent.")}
            </div>
          )}
          {entries.map((m, i) => (
            <div key={i} data-turn={m.role === "user" ? i : undefined}
              className={`flex ${m.role === "user" ? "flex-col items-end" : "justify-start"}`}>
              <div
                className={`max-w-[85%] rounded-2xl px-4 py-2.5 text-sm shadow-sm ${
                  m.role === "user"
                    ? `bg-indigo-600 text-white ${m.local === "failed" ? "opacity-70" : ""}`
                    : "bg-white dark:bg-zinc-900 border border-zinc-200/80 dark:border-zinc-800"
                } ${progressAt === i ? "min-w-[min(18rem,85%)]" : ""}`}
              >
                {progressAt === i && brainActivity && <TurnProgress key={brainActivity.startedAt} activity={brainActivity} />}
                {m.role === "user" ? (
                  <FoldBody id={`${active?.ID ?? 0}:${i}`} live={false}>
                    <p className="whitespace-pre-wrap">{m.content}</p>
                  </FoldBody>
                ) : progressAt === i && !m.content ? null : (
                  <FoldBody id={`${active?.ID ?? 0}:${i}`} live={progressAt === i || (busy && i === entries.length - 1)}>
                    <div className="md">
                      <ReactMarkdown remarkPlugins={[remarkGfm]} components={chatMarkdownComponents}>{linkifyArtifactPaths(m.content || "…")}</ReactMarkdown>
                    </div>
                  </FoldBody>
                )}
                {m.role !== "user" && m.content && (() => {
                  const files = extractArtifactPaths(m.content);
                  if (files.length === 0) return null;
                  return (
                    <div className="mt-2 flex flex-wrap gap-1.5 border-t border-zinc-100 pt-2 dark:border-zinc-800">
                      {files.map((f) => (
                        <a key={f.path} href={artifactUrl(f.path, true)} download={f.name} title={tl("下载 {0}", f.path)}
                          className="inline-flex max-w-full items-center gap-1.5 rounded-lg border border-zinc-200/80 bg-zinc-50 px-2.5 py-1 text-xs font-medium text-zinc-700 transition-colors hover:border-indigo-300 hover:bg-indigo-50/70 hover:text-indigo-700 dark:border-zinc-700 dark:bg-zinc-800/70 dark:text-zinc-200 dark:hover:border-indigo-500/50 dark:hover:bg-indigo-950/40 dark:hover:text-indigo-300">
                          <Download size={12} className="shrink-0 text-indigo-500" />
                          <span className="truncate">{f.name}</span>
                        </a>
                      ))}
                    </div>
                  );
                })()}
                {m.role !== "user" && m.run?.artifacts?.length ? (() => {
                  const arts = m.run.artifacts;
                  return (
                    <div className="mt-2 flex flex-wrap gap-1.5 border-t border-zinc-100 pt-2 dark:border-zinc-800">
                      <span className="text-xs text-zinc-400">{tl("产物")}:</span>
                      {arts.map((a) => (
                        <span key={a.artifact_id} title={a.artifact_id}
                          className="inline-flex max-w-full items-center gap-1.5 rounded-lg border border-zinc-200/80 bg-zinc-50 px-2.5 py-1 text-xs font-medium text-zinc-700 dark:border-zinc-700 dark:bg-zinc-800/70 dark:text-zinc-200">
                          <FileBox size={12} className="shrink-0 text-indigo-500" />
                          <span className="truncate">{a.name || a.artifact_id}{a.size ? ` · ${(a.size / 1024).toFixed(1)} KB` : ""}</span>
                        </span>
                      ))}
                    </div>
                  );
                })() : null}
                {m.meta && (() => {
                  try {
                    const j = JSON.parse(m.meta);
                    // Steer bubble receipt line (issue #45 F3).
                    if (j.steer) {
                      const label =
                        j.receipt === "pending" ? "steer · pending…"
                        : j.receipt === "delivered" ? `steer · ✓ delivered (${j.steers_used ?? "?"}/3)`
                        : j.receipt === "delivered_as_inbox" ? "steer · ✓ delivered as inbox (run already finished)"
                        : j.receipt === "failed" ? "steer · failed"
                        : `steer · ${j.receipt}`;
                      return (
                        <p className={`mt-1 text-xs ${j.receipt === "failed" ? "text-red-500" : "text-zinc-400"}`}>
                          {label}
                          {j.error ? ` — ${j.error}` : ""}
                        </p>
                      );
                    }
                    return (
                      <p className="mt-1 text-xs text-zinc-400">
                        {j.cost_usd ? `$${Number(j.cost_usd).toFixed(4)} · ` : ""}
                        {j.tokens_in ? `${j.tokens_in}→${j.tokens_out} tok` : ""}
                        {j.model ? ` · ${j.model}` : ""}
                        {j.task_id && active?.Kind === "team" && !teamRunsHidden && (
                          <button
                            className="ml-1 text-indigo-500 hover:underline"
                            onClick={() => setRunDrawerTask(String(j.task_id))}
                          >
                            {tl("· View run")}
                          </button>
                        )}
                      </p>
                    );
                  } catch { return null; }
                })()}
              </div>
              {m.role === "user" && m.local === "failed" && (
                <button type="button" onClick={() => retrySend(i)}
                  className="mt-1 rounded-md px-1 text-xs text-red-500 hover:underline">
                  {tl("未送达 · 重试")}
                </button>
              )}
            </div>
          ))}
          {busy && progressAt < 0 && (
            <div className="flex items-center gap-2 px-4 py-2 text-xs text-zinc-400">
              <Loader2 size={14} className="animate-spin text-indigo-500" /> {tl("working…")}
            </div>
          )}
          {!busy && workingWorkers.length > 0 && (
            <div className="flex items-center gap-2 px-4 py-2 text-xs text-zinc-400">
              <Loader2 size={14} className="animate-spin text-indigo-500" />
              {workingWorkers.length} agent{workingWorkers.length > 1 ? "s" : ""} {tl("working in background:")} {workingWorkers.join(", ")}
            </div>
          )}
        </div>
        <TurnRail turns={railTurns} listRef={messageListRef} />
        </div>

        {activeCoworkJob && (
          <div className="flex items-center justify-between gap-3 border-t border-indigo-500/20 bg-indigo-500/5 px-4 py-2 text-xs text-zinc-600 dark:text-zinc-300">
            <span>{tl("Cowork run")}: {activeCoworkJob} · {runStateLabel([...entries].reverse().find((m) => m.jobID === activeCoworkJob)?.run)}</span>
            <Button variant="outline" className="h-8 px-3" onClick={() => cancelCoworkRun(activeCoworkJob)}>{tl("Cancel task")}</Button>
          </div>
        )}

        {approval && approval.conv === active?.ID && (
          <div className="flex flex-wrap items-center gap-3 border-t border-amber-500/30 bg-amber-500/5 px-4 py-2 text-sm">
            <span className="flex-1 min-w-40 text-zinc-700 dark:text-zinc-300">
              {tl("Awaiting approval:")} <strong>{approval.detail}</strong>
            </span>
            <Button disabled={approvalBusy} onClick={() => resolveApproval(true)}>{tl("Approve")}</Button>
            <Button variant="outline" disabled={approvalBusy} onClick={() => resolveApproval(false)}>{tl("Deny")}</Button>
          </div>
        )}

        {resumeNote && (
          <p role="status" className="flex items-center gap-1.5 px-4 pb-1 text-sm text-amber-600 dark:text-amber-400">
            <Loader2 size={14} className="shrink-0 animate-spin" />
            {resumeNote}
          </p>
        )}
        {err && <p className="px-4 pb-1 text-sm text-red-500">{err}</p>}
        {hint && !err && <p role="status" className="px-4 pb-1 text-sm text-zinc-400">{hint}</p>}

        <div className="relative border-t border-zinc-200/80 dark:border-zinc-800 p-3">
          {mentionOptions.length > 0 && (
            <div className="absolute bottom-full left-3 right-3 mb-1 max-h-48 overflow-y-auto rounded-xl border border-zinc-200/80 bg-white p-1 shadow-md shadow-zinc-900/5 dark:border-zinc-800 dark:bg-zinc-900">
              {mentionOptions.map((a) => (
                <button key={a.name} onClick={() => insertMention(a.name)}
                  className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800">
                  <Bot size={14} className="text-indigo-500" /> @{a.name}
                  {a.agent_type && <span className="text-xs text-zinc-400">{toolLabel(a.agent_type)}</span>}
                </button>
              ))}
            </div>
          )}
          {queuedHere.length > 0 && (
            <div className="mb-2 flex flex-wrap gap-1.5">
              {queuedHere.map((q, i) => (
                <span key={i} title={tl("上一条回复结束后自动发送")}
                  className="queued-chip flex max-w-full items-center gap-1 rounded-lg bg-indigo-500/10 py-0.5 pl-2 pr-1 text-xs text-indigo-700 dark:text-indigo-300">
                  <Clock size={12} className="shrink-0" aria-hidden="true" />
                  <span className="truncate">{q.text.split("\n")[0]}</span>
                  <button type="button" aria-label={tl("取消发送")} onClick={() => setQueued((cur) => cur.filter((x) => x !== q))}
                    className="rounded p-0.5 hover:bg-indigo-500/15"><X size={12} /></button>
                </span>
              ))}
            </div>
          )}
          {attachments.length > 0 && (
            <div className="mb-2 flex flex-wrap gap-1.5">
              {attachments.map((a, i) => (
                <span key={a.artifact_id + i} className="flex items-center gap-1 rounded-lg bg-zinc-100 px-2 py-0.5 text-xs text-zinc-600 dark:bg-zinc-800 dark:text-zinc-300">
                  <Paperclip size={10} /> {a.name}
                  <button className="ml-0.5 text-zinc-400 hover:text-red-500"
                    onClick={() => setAttachments((arr) => arr.filter((_, j) => j !== i))}>×</button>
                </span>
              ))}
            </div>
          )}
          <div className="flex gap-2">
            <input ref={fileInputRef} type="file" multiple className="hidden" onChange={(e) => onFiles(e.target.files)} />
            <Button variant="outline" className="self-end px-2.5" onClick={pickFiles} disabled={uploading}
              title={tl("Attach files (text files are inlined into the message)")}>
              {uploading ? <Loader2 size={16} className="animate-spin" /> : <Paperclip size={16} />}
            </Button>
            <Textarea
              ref={composerRef}
              rows={2}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                // IME safety: while the input method is composing (e.g.
                // typing English inside a Chinese IME), Enter confirms the
                // composition — it must never send the message.
                if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                if (mentionOptions.length > 0 && (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey))) {
                  e.preventDefault();
                  insertMention(mentionOptions[0].name);
                  return;
                }
                if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); send(); }
              }}
              placeholder={
                listening ? tl("listening…")
                : active?.Kind === "team" && teamRunning ? `[STEER] into ${teamRunning.title.slice(0, 40) || teamRunning.task_id}…`
                : tl("Message…  (@ to hand off to an agent)")
              }
            />
            <div className="flex flex-col gap-2">
              <Button onClick={() => send()} disabled={!input.trim()}
                title={mentionedAgent ? `Run with ${mentionedAgent.name}` : tl("Send as chat")}>
                {mentionedAgent ? <Bot size={16} /> : <Send size={16} />}
              </Button>
              <Button variant="outline" className="px-2.5" onClick={toggleVoice}
                disabled={!voiceSupported}
                title={voiceSupported ? (listening ? tl("Stop dictation") : tl("Voice input (browser speech)")) : tl("Voice input needs Chrome/Edge (fusion-speech integration pending)")}>
                <Mic size={16} className={listening ? "animate-pulse text-red-500" : ""} />
              </Button>
            </div>
          </div>
          {mentionedAgent?.is_worker && (
            <label className="mt-2 flex items-center gap-2 text-xs text-zinc-500">
              <input key={mentionedAgent.name} type="checkbox" ref={requiresRepo} /> {tl("Requires Git repository")}
            </label>
          )}
        </div>
      </div>
      {teamModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onClick={() => !teamCreating && setTeamModalOpen(false)}>
          <div className="w-full max-w-md rounded-2xl border border-zinc-200/80 bg-white p-5 shadow-lg dark:border-zinc-800 dark:bg-zinc-900" onClick={(e) => e.stopPropagation()}>
            <h3 className="mb-3 flex items-center gap-2 text-sm font-semibold"><Users size={16} /> {tl("New team")}</h3>
            <Input className="mb-3" placeholder={tl("team name")} value={teamName} onChange={(e) => setTeamName(e.target.value)} autoFocus />
            <div className="mb-3 grid grid-cols-2 gap-2">
              <label className="flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                {tl("lead budget")}
                <input type="number" value={teamLeadBudget} min={1} onChange={(e) => setTeamLeadBudget(parseInt(e.target.value) || 0)}
                  className="w-full rounded-lg border border-zinc-200 bg-transparent px-2 py-1 text-xs dark:border-zinc-700"
                  title={tl("Lead budget (tokens). Kernel rule: every member budget must stay <= this (Deadline.child semantics)")} />
              </label>
              <label className="flex cursor-pointer items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400" title={tl("Kernel Playbook ops — renders the playbook panel on the Team page")}>
                <input type="checkbox" checked={teamPlaybook} onChange={(e) => setTeamPlaybook(e.target.checked)}
                  className="h-4 w-4 rounded border-zinc-300 text-indigo-600" />
                playbook
              </label>
            </div>
            <label className="mb-3 flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
              {tl("default permission mode")}
              <Select className="w-40" value={teamMode} onChange={(e) => setTeamMode(e.target.value)}
                title={tl("Applied to members without an explicit per-member override (console#79 R1: override per member below)")}>
                <option value="default">{tl("default — ask on each tool")}</option>
                <option value="approved">{tl("approved — auto-accept edits")}</option>
                <option value="bypass">{tl("bypass — no prompts")}</option>
                <option value="plan">{tl("plan — read-only")}</option>
              </Select>
            </label>
            <div className="mb-3">
              <button
                onClick={() => setTeamSpecOpen(!teamSpecOpen)}
                className="flex items-center gap-1 text-xs font-medium text-zinc-500 hover:text-indigo-600 dark:text-zinc-400 dark:hover:text-indigo-400"
              >
                {teamSpecOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                {tl("Initial SPEC (optional)")}
              </button>
              {teamSpecOpen && (
                <>
                  <p className="mb-1 mt-1 text-xs text-zinc-400">{tl("Team conventions seeded into SPEC.md at creation — role boundaries, interfaces, delivery norms. Members read it every turn.")}</p>
                  <Textarea rows={4} value={teamSpec} onChange={(e) => setTeamSpec(e.target.value)}
                    placeholder="# SPEC&#10;## Roles&#10;## Conventions&#10;## Interfaces" />
                </>
              )}
            </div>
            <p className="mb-2 text-xs font-medium text-zinc-500">{tl("Members — pick from configured workers")}</p>
            {teamWorkers.filter((w) => w.enabled).length === 0 && (
              <p className="mb-2 text-xs text-amber-600 dark:text-amber-400">{tl("no workers configured — add one on the Agents page first")}</p>
            )}
            <div className="mb-3 max-h-56 space-y-1 overflow-y-auto">
              {teamWorkers.filter((w) => w.enabled).map((w) => {
                const wn = w.name || w.agent;
                const on = teamPicked.includes(wn);
                const cfg = memberCfg(wn);
                return (
                  <div key={wn}>
                    <label className="flex cursor-pointer items-center gap-2 rounded-xl px-2 py-1.5 text-sm hover:bg-zinc-200/60 dark:hover:bg-zinc-800/60">
                      <input type="checkbox" checked={on} className="h-4 w-4 rounded border-zinc-300 text-indigo-600"
                        onChange={() => setTeamPicked(on ? teamPicked.filter((x) => x !== wn) : [...teamPicked, wn])} />
                      <span className="font-medium">{wn}</span>
                      <span className="text-xs text-zinc-500">{w.agent}{w.model ? ` · ${w.model}` : ""}</span>
                    </label>
                    {on && (
                      <div className="mb-1 ml-6 rounded-xl border border-zinc-200/70 bg-zinc-100/60 p-2 dark:border-zinc-800 dark:bg-zinc-800/40">
                        <div className="flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                          <span>budget</span>
                          <input type="number" value={cfg.budget} min={1}
                            onChange={(e) => setMemberCfg(wn, { budget: parseInt(e.target.value) || 0 })}
                            className={`w-24 rounded-lg border bg-transparent px-2 py-0.5 text-xs ${cfg.budget > teamLeadBudget ? "border-red-400 text-red-500" : "border-zinc-200 dark:border-zinc-700"}`}
                            title={`Must stay <= lead budget ${teamLeadBudget} (kernel TeamDefError)`} />
                          <span>mode</span>
                          <select value={cfg.mode} onChange={(e) => setMemberCfg(wn, { mode: e.target.value })}
                            className="rounded-lg border border-zinc-200 bg-transparent px-1.5 py-0.5 text-xs dark:border-zinc-700">
                            <option value="default">default</option>
                            <option value="approved">approved</option>
                            <option value="bypass">bypass</option>
                            <option value="plan">plan</option>
                          </select>
                        </div>
                        <div className="mt-1.5 flex flex-wrap gap-1" title={tl("Tool allowlist (kernel TeamMember.tool_allowlist). file_read kept by default (issue #41)")}>
                          {TEAM_TOOLS.map((t) => {
                            const on = cfg.tools.includes(t);
                            return (
                              <button key={t} type="button"
                                onClick={() => setMemberCfg(wn, { tools: on ? cfg.tools.filter((x) => x !== t) : [...cfg.tools, t] })}
                                className={`rounded-md border px-1.5 py-0.5 text-[10px] ${on ? "border-indigo-400/60 bg-indigo-500/15 text-indigo-600 dark:text-indigo-300" : "border-zinc-300 text-zinc-400 dark:border-zinc-700"}`}>
                                {t}
                              </button>
                            );
                          })}
                        </div>
                        {teamSkills.length > 0 && (
                          <div className="mt-1.5 flex flex-wrap gap-1" title={tl("Skills preload — SKILL.md bodies are injected into the member system prompt, agent-studio #482; the list is also the persona allowlist (#707)")}>
                            {teamSkills.map((s) => {
                              const on = cfg.skills.includes(s.name);
                              return (
                                <button key={s.name} type="button"
                                  onClick={() => setMemberCfg(wn, { skills: on ? cfg.skills.filter((x) => x !== s.name) : [...cfg.skills, s.name] })}
                                  className={`rounded-md border px-1.5 py-0.5 text-[10px] ${on ? "border-violet-400/60 bg-violet-500/15 text-violet-600 dark:text-violet-300" : "border-zinc-300 text-zinc-400 dark:border-zinc-700"}`}>
                                  skill:{s.name}
                                </button>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
            {/* console#79 R3: kernel #124 fan-out ladder — client-side meter,
                validate_brief hard-errors above the hard max server-side. */}
            {teamPicked.length > 0 && (
              <div className={`mb-3 rounded-xl border px-3 py-2 ${teamPicked.length > TEAM_FANOUT.hardMax ? "border-red-400/40 bg-red-500/10" : teamPicked.length > TEAM_FANOUT.simpleMax ? "border-amber-400/30 bg-amber-400/5" : "border-emerald-400/30 bg-emerald-400/5"}`}>
                <div className="mb-1 flex items-center justify-between text-[11px]">
                  <span className={teamPicked.length > TEAM_FANOUT.hardMax ? "text-red-500 dark:text-red-400" : teamPicked.length > TEAM_FANOUT.simpleMax ? "text-amber-600 dark:text-amber-400" : "text-emerald-600 dark:text-emerald-400"}>
                    fan-out {teamPicked.length} {tl("/ hard max")} {TEAM_FANOUT.hardMax}
                  </span>
                  {teamPicked.length > TEAM_FANOUT.simpleMax && (
                    <span className="text-[10px] text-zinc-500">{tl("multi-agent costs ~15× single-chat tokens")}</span>
                  )}
                </div>
                <div className="flex h-1.5 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
                  <div className="h-full bg-emerald-500/70" style={{ width: `${Math.min(teamPicked.length, TEAM_FANOUT.simpleMax) * 5}%` }} />
                  <div className="h-full bg-amber-500/70" style={{ width: `${Math.max(0, Math.min(teamPicked.length, TEAM_FANOUT.complexMax) - TEAM_FANOUT.simpleMax) * 5}%` }} />
                  <div className="h-full bg-red-500/70" style={{ width: `${Math.max(0, teamPicked.length - TEAM_FANOUT.complexMax) * 5}%` }} />
                </div>
              </div>
            )}
            {/* console#79 R6: topology preset + advanced max_depth. The preset
                rides team metadata for the kernel topology scheduler (opt-in
                upstream, #101 phase 2); hub matches the broadcast default. */}
            <div className="mb-3 flex flex-wrap items-center gap-3 text-xs text-zinc-500 dark:text-zinc-400">
              <span className="flex items-center gap-1.5" title={tl("Communication topology preset stored in team metadata — hub (default) broadcasts through the lead")}>
                topology
                <select value={teamTopology} onChange={(e) => setTeamTopology(e.target.value)}
                  className="rounded-lg border border-zinc-200 bg-transparent px-1.5 py-0.5 text-xs dark:border-zinc-700">
                  <option value="hub">hub</option>
                  <option value="chain">chain</option>
                  <option value="mesh">mesh</option>
                </select>
              </span>
              <span className="flex items-center gap-1.5" title={tl("Kernel TeamDefinition.max_depth — how deep subteams may nest")}>
                {tl("max depth")}
                <input type="number" value={teamMaxDepth} min={1} max={10}
                  onChange={(e) => setTeamMaxDepth(Math.max(1, parseInt(e.target.value) || 1))}
                  className="w-16 rounded-lg border border-zinc-200 bg-transparent px-2 py-0.5 text-xs dark:border-zinc-700" />
              </span>
            </div>
            {teamErr && <p className="mb-2 text-sm text-red-500">{teamErr}</p>}
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={() => setTeamModalOpen(false)} disabled={teamCreating}>{tl("Cancel")}</Button>
              <Button onClick={createTeam} disabled={teamCreating}>
                <Rocket size={14} /> {teamCreating ? tl("Creating…") : tl("Create team")}
              </Button>
            </div>
          </div>
        </div>
      )}
      <DispatchPanel
        activity={brainActivity && brainActivity.conversation === active?.ID ? brainActivity : null}
        runs={runs ?? []} loaded={runs !== null} stale={dispatchStale} convs={convs} busyWorkers={busyWorkers}
        onForget={forgetRuns} onOpen={c => { if (!rail.desktop) rail.setOpen(false); openConv(c); }}
        desktop={rail.desktop} open={rail.open} onClose={() => rail.setOpen(false)}
      />
      {runDrawerTask && active?.Kind === "team" && (
        <RunDrawer
          team={active.AgentName}
          taskId={runDrawerTask}
          onClose={() => setRunDrawerTask(null)}
          onUnavailable={() => setTeamRunsHidden(true)}
        />
      )}
    </div>
  );
}
