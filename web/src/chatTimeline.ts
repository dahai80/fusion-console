// Timeline merge discipline for the conversation view (issue #100 N1, from
// Paseo's timeline-sync triangle): the authoritative source is the server's
// message list; live appends (team inbox poll, background-run receipts) are
// merged in only when they are not already present, so a poll racing the
// authoritative refresh can never duplicate or reorder a row.

// local marks a row the server has not confirmed yet: "sending" while its
// turn runs, "failed" once the turn ended without the server keeping it.
export type TimelineEntry = { role: string; content: string; meta?: string; local?: "sending" | "failed" };

// entryKey identifies a row. Server messages carry no ids to the client, so
// the meta payload (team_msg_id, background_run, task_id, ...) is the stable
// part when present; role+content is the fallback for plain rows.
export const entryKey = (m: TimelineEntry) => {
  const meta = m.meta ?? "";
  if (meta) {
    try {
      const parsed = JSON.parse(meta) as Record<string, unknown>;
      for (const k of ["team_msg_id", "background_run", "task_id"]) {
        if (parsed[k] !== undefined) return `${m.role}|${k}:${String(parsed[k])}`;
      }
    } catch { /* non-JSON meta — fall through to content key */ }
    return `${m.role}|meta:${meta}`;
  }
  return `${m.role}|c:${m.content}`;
};

// mergeEntries appends incoming rows that the current view does not already
// show. A row already present by key is skipped; everything else keeps its
// arrival order (live appends are chronological by construction).
export function mergeEntries(current: TimelineEntry[], incoming: TimelineEntry[]): TimelineEntry[] {
  if (!incoming.length) return current;
  const seen = new Set(current.map(entryKey));
  const out = current.slice();
  for (const m of incoming) {
    const k = entryKey(m);
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(m);
  }
  return out;
}

const isLivePlaceholder = (m: TimelineEntry) => m.role === "assistant" && m.content === "" && !m.meta;
const isLocal = (m: TimelineEntry) => !!m.local || isLivePlaceholder(m);

// serverHasSent reports whether the authoritative list already holds the
// user message of a local tail: it carries one more user row than the view
// knew of, and its last user row is that message.
function serverHasSent(known: TimelineEntry[], tail: TimelineEntry[], authoritative: TimelineEntry[]): boolean {
  const pending = tail.find((m) => m.role === "user");
  if (!pending) return false;
  const users = authoritative.filter((m) => m.role === "user");
  return users.length > known.filter((m) => m.role === "user").length && users.at(-1)?.content === pending.content;
}

// supersedeWith is the authoritative-refresh path: when the server list
// disagrees with the view, the server wins wholesale — except the trailing
// rows the server cannot have yet: the in-progress assistant bubble (empty
// placeholder for a live turn) and a message this browser sent that the
// server never kept (a turn rejected before it started). Those survive the
// refresh until the server list catches up, so a sent message never
// silently disappears from the view.
export function supersedeWith(current: TimelineEntry[], authoritative: TimelineEntry[]): TimelineEntry[] {
  let i = current.length;
  while (i > 0 && isLocal(current[i - 1])) i--;
  const tail = current.slice(i);
  if (!tail.length) return authoritative;
  if (!tail.some((m) => m.role === "user")) return [...authoritative, ...tail];
  if (!serverHasSent(current.slice(0, i), tail, authoritative)) return [...authoritative, ...tail];
  const live = tail.at(-1)!;
  return isLivePlaceholder(live) && authoritative.at(-1)?.role === "user" ? [...authoritative, live] : authoritative;
}

// settleLocal resolves the local tail once a turn has ended: rows the server
// kept become plain rows (the server list replaces them), rows it did not
// keep are marked failed so the view can offer a retry.
export function settleLocal(current: TimelineEntry[], authoritative: TimelineEntry[]): TimelineEntry[] {
  let i = current.length;
  while (i > 0 && isLocal(current[i - 1])) i--;
  const tail = current.slice(i);
  if (!tail.some((m) => m.role === "user")) return current.map((m) => (m.local ? { ...m, local: undefined } : m));
  if (serverHasSent(current.slice(0, i), tail, authoritative)) {
    // The question was stored but the turn died before any reply was: keep
    // the error bubble so the question does not stand there unexplained.
    const reply = tail.filter((m) => m.role === "assistant" && m.content).at(-1);
    return reply && authoritative.at(-1)?.role === "user" ? [...authoritative, { ...reply, local: "failed" as const }] : authoritative;
  }
  return [...authoritative, ...tail.filter((m) => !isLivePlaceholder(m)).map((m) => ({ ...m, local: "failed" as const }))];
}

// sameRows tells a refresh that changed nothing visible apart from one that
// did, so an idle poll keeps the current array (and the scroll position).
export function sameRows(a: TimelineEntry[], b: TimelineEntry[]): boolean {
  return a.length === b.length && a.every((m, i) => m.role === b[i].role && m.content === b[i].content && m.meta === b[i].meta && m.local === b[i].local);
}
