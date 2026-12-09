// Artifact path detection and download link helpers for chat replies,
// dispatch receipts, and insight deliverables. Supports Unicode/Chinese file
// names, file:// markdown links (e.g. from agy/Claude/Codex), backticked paths
// with spaces, and direct download URLs (?download=1).

export type ArtifactRef = { path: string; name: string };

const ROOT_PREFIX = "(?:~|\\/(?:Users|home|Volumes|private|tmp))";
const PLAIN_PATH_RE = new RegExp(`(?<!\\]\\()(${ROOT_PREFIX}\\/[^\\s\`'"<>()\\[\\]{}，。；：！？、]+)`, "gu");
const BARE_FILE_URL_RE = /(?<!\]\()(file:\/\/(?:localhost)?\/[^\s`'"<>()[\]{}，。；：！？、]+)/giu;
const MD_FILE_LINK_RE = /\[([^\]]+)\]\((file:\/\/(?:localhost)?\/[^)\n]+)\)/giu;
const MD_ARTIFACT_LINK_RE = /\[([^\]]+)\]\((\/api\/artifact\?path=[^)\s]+)\)/gi;
const MD_ABS_LINK_RE = new RegExp(`\\[([^\\]]+)\\]\\((${ROOT_PREFIX}\\/[^)\\n]+)\\)`, "gu");
const BACKTICK_PATH_RE = new RegExp("`(" + ROOT_PREFIX + "\\/[^`\\n]+)`", "gu");
const DELIVERABLE_EXT_RE = /\.(?:pdf|md|markdown|pptx|docx|xlsx|csv|html|htm|txt|json|png|jpe?g|webp|gif|svg|zip|key|yaml|yml)$/i;

export function artifactUrl(path: string, download = false): string {
  return `/api/artifact?path=${encodeURIComponent(path)}${download ? "&download=1" : ""}`;
}

function safeDecode(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

export function normalizeArtifactPath(raw: string): string {
  let s = raw.trim();
  if (/^file:\/\//i.test(s)) {
    s = s.replace(/^file:\/\/(?:localhost)?/i, "");
    s = safeDecode(s);
  } else if (s.startsWith("/api/artifact?path=")) {
    const q = s.slice("/api/artifact?path=".length).split("&")[0] || "";
    s = safeDecode(q);
  }
  return s.replace(/[.,;:!?、。：；）)\]》」】]+$/u, "");
}

function fileNameOf(path: string): string {
  return path.split("/").filter(Boolean).pop() || path;
}

// linkifyArtifactPaths rewrites file:// markdown links and plain/file:// paths
// outside code spans into /api/artifact?path=... links so ReactMarkdown never
// strips file:// URLs and Chinese/Unicode file names stay clickable.
export function linkifyArtifactPaths(text: string): string {
  return text.split(/(```[\s\S]*?```|`[^`\n]*`)/).map((part) => {
    if (part.startsWith("`")) return part;
    let out = part.replace(MD_FILE_LINK_RE, (_full, label: string, url: string) => {
      const normalized = normalizeArtifactPath(url);
      if (!normalized) return _full;
      return `[${label}](${artifactUrl(normalized)})`;
    });
    out = out.replace(BARE_FILE_URL_RE, (raw) => {
      const trimmed = normalizeArtifactPath(raw);
      const rawDecodedLen = raw.replace(/[.,;:!?、。：；）)\]》」】]+$/u, "");
      const trail = raw.slice(rawDecodedLen.length);
      if (!/\.[A-Za-z0-9]{1,8}$/.test(trimmed)) return raw;
      return `[${fileNameOf(trimmed)}](${artifactUrl(trimmed)})${trail}`;
    });
    out = out.replace(PLAIN_PATH_RE, (raw) => {
      const trimmed = raw.replace(/[.,;:!?、。：；）)\]》」】]+$/u, "");
      const trail = raw.slice(trimmed.length);
      if (!/\.[A-Za-z0-9]{1,8}$/.test(trimmed)) return raw;
      return `[${fileNameOf(trimmed)}](${artifactUrl(trimmed)})${trail}`;
    });
    return out;
  }).join("");
}

// extractArtifactPaths returns unique deliverable file references cited in a
// message or dispatch result (including file:// links, backticked paths with
// spaces, and Unicode/Chinese file names) for rendering direct download chips.
export function extractArtifactPaths(text: string, max = 12): ArtifactRef[] {
  if (!text) return [];
  const seen = new Set<string>();
  const out: ArtifactRef[] = [];
  const push = (raw: string) => {
    if (out.length >= max) return;
    const p = normalizeArtifactPath(raw);
    if (!p || !DELIVERABLE_EXT_RE.test(p) || seen.has(p)) return;
    seen.add(p);
    out.push({ path: p, name: fileNameOf(p) });
  };

  for (const m of text.matchAll(MD_FILE_LINK_RE)) push(m[2]);
  for (const m of text.matchAll(MD_ARTIFACT_LINK_RE)) push(m[2]);
  for (const m of text.matchAll(MD_ABS_LINK_RE)) push(m[2]);
  for (const m of text.matchAll(BACKTICK_PATH_RE)) push(m[1]);
  for (const m of text.matchAll(BARE_FILE_URL_RE)) push(m[1]);
  // Strip fenced code blocks, inline backticks, markdown links, and file://
  // URLs before plain-path scanning so already-extracted URLs aren't re-matched
  // in raw percent-encoded form.
  const plainText = text
    .replace(/```[\s\S]*?```|`[^`\n]*`/g, " ")
    .replace(MD_FILE_LINK_RE, " ")
    .replace(MD_ARTIFACT_LINK_RE, " ")
    .replace(MD_ABS_LINK_RE, " ")
    .replace(BARE_FILE_URL_RE, " ");
  for (const m of plainText.matchAll(PLAIN_PATH_RE)) push(m[1]);

  return out;
}
