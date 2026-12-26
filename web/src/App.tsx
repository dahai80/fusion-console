import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, type Conversation } from "./api";
import FeedbackPage, { type FeedbackEntry } from "./FeedbackPage";
import Onboarding from "./Onboarding";
import Dashboard from "./Dashboard";
import SetupPage from "./pages/SetupPage";
import WorkPage, { type ChatIntent } from "./pages/WorkPage";
import AgentsSurface from "./pages/AgentsSurface";
import Login from "./pages/Login";
import PipelinePage from "./pipeline/PipelinePage";
import { THEME_LABELS, ThemeProvider, nextThemeMode, useTheme } from "./components/ui";
import TopBar from "./components/TopBar";
import FeedbackToastHost from "./components/FeedbackToastHost";
import CommandPalette from "./components/CommandPalette";
import { buildPaletteItems } from "./lib/palette";
import { teamHref } from "./lib/teamLink";
import { useHotkeys } from "./hooks/useHotkeys";
import { useLang, tl } from "./i18n";

export type Page = "work" | "agents" | "dashboard" | "pipeline" | "setup" | "onboard";
type Navigation = { page: Page; feedbackOpen: boolean; feedbackEntry?: FeedbackEntry & { id: number } };

// Legacy tab values map onto the five-page IA on load (chat → work,
// team → agents, gateway/rag → setup; feedback opens the overlay over work).
const PAGE_ALIAS: Record<string, Page> = {
  chat: "work",
  dashboard: "dashboard",
  work: "work",
  team: "agents",
  agents: "agents",
  pipeline: "pipeline",
  gateway: "setup",
  rag: "setup",
  setup: "setup",
};
function aliasPage(raw: string | null): Page | null {
  return (raw && PAGE_ALIAS[raw]) || null;
}
function initialNavigation(): Navigation {
  const q = new URLSearchParams(window.location.search);
  const tab = q.get("tab");
  // Legacy feedback deep link reopens as the overlay on the Work page.
  if (tab === "feedback") return { page: "work", feedbackOpen: true };
  // ?team=<name> deep links straight into the Agents surface, teams tab.
  if (q.has("team")) return { page: "agents", feedbackOpen: false };
  // Legacy bare ?dashboard deep link (old App read q.has("dashboard")).
  if (q.has("dashboard")) return { page: "dashboard", feedbackOpen: false };
  // Pipeline invite links (?pipeline_invite=<code>) land on the Pipeline page,
  // which redeems the code and strips it from the URL.
  if (q.has("pipeline_invite")) return { page: "pipeline", feedbackOpen: false };
  return { page: aliasPage(tab) ?? "work", feedbackOpen: false };
}

export default function App() {
  return (
    <ThemeProvider>
      <Shell />
    </ThemeProvider>
  );
}

function Shell() {
  // Re-render the whole console when the UI language changes.
  useLang();
  // undefined = session check in flight, null = logged out, string = logged in
  const [user, setUser] = useState<string | null | undefined>(undefined);
  const [{ page, feedbackOpen, feedbackEntry }, setNavigation] = useState<Navigation>(initialNavigation);
  // One shared poll of the pipeline state proxy: drives the palette Gates
  // group (no second poll). Login-gated: no 401 spam from the splash/login
  // screens before a session exists.
  const pipelineTasks = usePipelineLive(!!user);
  const [paletteOpen, setPaletteOpen] = useState(false);
  // Session list (Task 8): the conversation rows live here in Shell — ChatPage
  // renders them through props and keeps them fresh via its existing 4s poll,
  // so the palette reads them directly instead of over a window-event bridge.
  const [convs, setConvs] = useState<Conversation[]>([]);
  const refreshConvs = useCallback(async () => {
    const r = await api.conversations();
    setConvs(r.conversations ?? []);
  }, []);
  const { mode, setMode } = useTheme();
  const setPage = useCallback((page: Page) => {
    setNavigation((current) => current.page === page && !current.feedbackOpen ? current : { page, feedbackOpen: false });
  }, []);
  const openFeedback = (entry: FeedbackEntry) => {
    setNavigation((current) => ({
      page: current.page,
      feedbackOpen: true,
      feedbackEntry: { ...entry, id: (current.feedbackEntry?.id ?? 0) + 1 },
    }));
  };
  const openFeedbackOverlay = useCallback(() => {
    setNavigation((current) => current.feedbackOpen ? current : { ...current, feedbackOpen: true });
  }, []);
  // Closing drops the entry too: the next open (menu, palette) starts blank
  // instead of remounting FeedbackPage with the old error and re-drafting it.
  const closeFeedback = useCallback(() => {
    setNavigation((current) => current.feedbackOpen ? { page: current.page, feedbackOpen: false } : current);
  }, []);
  const clearSession = useCallback(() => {
    setUser(null);
    setNavigation(({ page }) => ({ page, feedbackOpen: false }));
  }, []);
  const onLogout = useCallback(async () => {
    await api.logout();
    clearSession();
  }, [clearSession]);
  // Palette -> ChatPage requests: set a nonce-tagged intent and land on Work.
  // ChatPage consumes it through props (see WorkPage.tsx); an unconsumed
  // intent survives until the conversation list can serve it.
  const intentNonce = useRef(0);
  const [chatIntent, setChatIntent] = useState<ChatIntent | null>(null);
  const requestChatAction = useCallback((a: { kind: "open"; id: string } | { kind: "new" }) => {
    intentNonce.current++;
    setChatIntent({ ...a, nonce: intentNonce.current });
    setPage("work");
  }, [setPage]);
  const clearChatIntent = useCallback(() => setChatIntent(null), []);
  // Global keyboard map (Task 7): g-chords navigate the five pages, "n"
  // starts a new chat, mod+k toggles the palette, Escape closes the feedback
  // overlay (no-op when it is not open). The whole map is disabled while the
  // palette is open so palette typing never navigates; mod+k typed inside
  // the palette input is handled by the palette itself (the editable-target
  // guard here would skip it).
  useHotkeys({
    "mod+k": () => setPaletteOpen((o) => !o),
    "g w": () => setPage("work"),
    "g a": () => setPage("agents"),
    "g d": () => setPage("dashboard"),
    "g p": () => setPage("pipeline"),
    "g s": () => setPage("setup"),
    "n": () => requestChatAction({ kind: "new" }),
    "escape": closeFeedback,
  }, { enabled: () => !paletteOpen });
  const shellRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const shell = shellRef.current;
    const viewport = window.visualViewport;
    if (!shell || page !== "work" || !viewport || !matchMedia("(pointer: coarse)").matches) return;

    // iOS shrinks and can pan the visual viewport while its keyboard is open.
    const fitChat = () => {
      if (Math.abs(viewport.scale - 1) > 0.01) return; // Preserve manual pinch zoom.
      shell.style.height = `${viewport.height}px`;
      shell.style.top = `${viewport.offsetTop}px`;
    };
    fitChat();
    viewport.addEventListener("resize", fitChat);
    viewport.addEventListener("scroll", fitChat);
    return () => {
      viewport.removeEventListener("resize", fitChat);
      viewport.removeEventListener("scroll", fitChat);
      shell.style.removeProperty("height");
      shell.style.removeProperty("top");
    };
  }, [page, user]);

  useEffect(() => {
    // Auto-login: --open now uses /api/autologin/exchange (server-side redirect
    // sets HttpOnly cookie). Legacy ?fc_token= still works for old bookmarks.
    const params = new URLSearchParams(window.location.search);
    const token = params.get("fc_token");
    const stripToken = () => {
      params.delete("fc_token");
      const qs = params.toString();
      window.history.replaceState({}, "", window.location.pathname + (qs ? `?${qs}` : ""));
    };
    const boot = token
      ? api
          .autoLogin(token)
          .then((r) => r.user)
          .catch(() => null)
          .finally(stripToken)
      : api.me().then((r) => r.user).catch(() => null);
    boot.then((u) => setUser(u));
    window.addEventListener("fc:logout", clearSession);
    return () => window.removeEventListener("fc:logout", clearSession);
  }, [clearSession]);

  // Guided setup: explicit ?onboard=1 (first run opens it server-side) or a
  // logged-in session with no enabled provider at all. Keyed on user so a
  // manual login (no auto-login token) also triggers the wizard.
  useEffect(() => {
    if (!user) return;
    const q = new URLSearchParams(window.location.search);
    if (q.get("onboard") === "1") {
      setPage("onboard");
      return;
    }
    // An invite link must reach the Pipeline page even on a fresh console, and
    // any explicit deep link (?tab= / ?team= / ?dashboard) wins over the
    // wizard; it stays one click away in the account menu.
    if (["pipeline_invite", "tab", "team", "dashboard"].some((k) => q.has(k))) return;
    api.providers().then((r) => {
      if (!(r.providers ?? []).some((p) => p.enabled)) {
        setPage("onboard");
      }
    }).catch(() => {});
  }, [user, setPage]);

  // Pending pipeline gates for the palette (gated / approval are
  // non-terminal). There is a single pipeline page — openGate navigates
  // there; no per-gate deep link exists.
  const paletteGates = (pipelineTasks ?? [])
    .filter((t) => t.state === "gated" || t.state === "approval")
    .map((t, i) => ({ id: t.id || String(i), label: t.title || t.id || `task ${i + 1}` }));
  const sessions = convs.map((c) => ({ id: String(c.ID), title: c.Title || `#${c.ID}` }));
  const paletteItems = buildPaletteItems({
    navigate: setPage,
    sessions,
    openSession: (id) => requestChatAction({ kind: "open", id }),
    // Runs group intentionally empty: the dispatch run list lives in
    // ChatPage state and a second bridge was not worth the wiring — the
    // palette adds no poll of its own.
    runs: [],
    openRun: () => {},
    gates: paletteGates,
    openGate: () => setPage("pipeline"),
    actions: [
      { id: "action.new-chat", group: "Actions", label: "New chat", keywords: "conversation compose start", run: () => requestChatAction({ kind: "new" }) },
      { id: "action.theme", group: "Actions", label: `Appearance: ${THEME_LABELS[nextThemeMode(mode)]}`, keywords: "theme dark light toggle appearance", run: () => setMode(nextThemeMode(mode)) },
      { id: "action.feedback", group: "Actions", label: "Give feedback", keywords: "feedback issue report bug", run: openFeedbackOverlay },
      { id: "action.logout", group: "Actions", label: "Log out", keywords: "signout logout session", run: () => void onLogout() },
    ],
  });

  if (user === undefined) return <Splash />;
  if (!user) return <Login onDone={setUser} />;

  return (
    <div ref={shellRef} className={`flex h-dvh flex-col bg-zinc-50 dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100 ${page === "work" ? "pointer-coarse:fixed pointer-coarse:inset-x-0 pointer-coarse:top-0" : ""}`}>
      <TopBar user={user} page={page} setPage={setPage} onLogout={onLogout} onWizard={() => setPage("onboard")} onFeedback={openFeedbackOverlay} />
      <main className="flex-1 min-h-0">
        {page === "onboard" && (
          <Onboarding onExit={(to) => setPage(aliasPage(to) ?? "work")} />
        )}
        {page === "work" && (
          <WorkPage
            convs={convs}
            setConvs={setConvs}
            refreshConvs={refreshConvs}
            intent={chatIntent}
            onIntentDone={clearChatIntent}
          />
        )}
        {page === "agents" && <AgentsSurface />}
        {page === "dashboard" && <Dashboard onOpenTeam={(team) => { window.location.href = teamHref(team); }} onOpenPipeline={() => setPage("pipeline")} />}
        {page === "pipeline" && <PipelinePage />}
        {page === "setup" && <SetupPage />}
        {feedbackOpen && (
          <div className="fixed inset-0 z-50 overflow-y-auto bg-zinc-50 dark:bg-zinc-950">
            <FeedbackPage key={feedbackEntry?.id} entry={feedbackEntry} onClose={closeFeedback} />
          </div>
        )}
        <FeedbackToastHost openFeedback={openFeedback} />
      </main>
      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} items={paletteItems} />
    </div>
  );
}

function Splash() {
  return <div className="flex h-screen items-center justify-center text-zinc-400">{tl("loading…")}</div>;
}

// Minimal pipeline task shape shared by the idle-hide predicate and the
// palette Gates group (id/title ride along from the same poll — no extra
// fields are fetched). null = degraded (daemon down / disabled) — the poll
// lives in Shell so the top bar and the palette read one source without a
// second interval.
type PipelineTasks = { id?: string; title?: string; state?: string }[] | null;

function usePipelineLive(enabled: boolean): PipelineTasks {
  const [tasks, setTasks] = useState<PipelineTasks>(null);
  useEffect(() => {
    if (!enabled) return;
    let stopped = false;
    let locked = false;
    const tick = () => {
      // Invite-locked consoles have no pipeline: check access once a minute
      // instead of polling a route that only answers 403.
      if (locked) return;
      api.pipelineState().then((r) => {
        if (stopped) return;
        setTasks(r.source === "api" ? ((r.config?.tasks as { id?: string; title?: string; state?: string }[] | undefined) ?? []) : null);
      }).catch(() => { if (!stopped) setTasks(null); });
    };
    const checkAccess = () => api.pipelineAccess().then((a) => {
      const was = locked;
      locked = !a.allowed;
      if (was && !locked) tick();
    }).catch(() => undefined);
    void checkAccess().then(() => { if (!locked) tick(); });
    const t = setInterval(tick, 8000);
    const a = setInterval(checkAccess, 60000);
    return () => { stopped = true; clearInterval(t); clearInterval(a); };
  }, [enabled]);
  return tasks;
}
