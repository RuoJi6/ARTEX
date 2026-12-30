import type { TFunction } from "i18next";

export type ToolDetailPart = { kind: "command" | "output"; text: string; failed?: boolean };

// Known failure causes checked against a failed tool result's first line. Order
// matters: a proxy config error must win over the generic proxy-connect rule,
// and proxy failures must be recognized before their nested dial/TLS errors.
const ERROR_REASONS: [RegExp, string][] = [
  [/invalid proxy url/i, "chatUI.errorReason.proxyConfig"],
  [/blocked by artex egress policy|egress policy/i, "chatUI.errorReason.blocked"],
  [/proxyconnect|proxy connect|socks connect|proxy authentication/i, "chatUI.errorReason.proxy"],
  [/no such host|name or service not known|temporary failure in name resolution|server misbehaving/i, "chatUI.errorReason.dns"],
  [/unreachable network|network is unreachable|no route to host/i, "chatUI.errorReason.unreachable"],
  [/actively refused|connection refused/i, "chatUI.errorReason.refused"],
  [/connection reset|unexpected eof|\beof\b|forcibly closed|broken pipe/i, "chatUI.errorReason.reset"],
  [/x509|certificate signed by unknown authority|certificate has expired|\btls:/i, "chatUI.errorReason.tls"],
  [/deadline exceeded|timed out|i\/o timeout|did not properly respond|failed to respond/i, "chatUI.errorReason.timeout"],
];

// toolErrorSummary condenses a failed tool result into the one-line reason shown
// in the collapsed tool card. `summary` is the backend's first line of the tool
// output (already capped at ~200 runes). Known egress/proxy/network failures map
// to a fixed localized label; anything else falls back to the raw line with the
// generic tool prefixes stripped. Full output stays behind the expand toggle.
export function toolErrorSummary(summary: string, translate: TFunction): string {
  const raw = (summary || "").trim().split("\n")[0].trim();
  if (!raw) return "";
  for (const [re, key] of ERROR_REASONS) {
    if (re.test(raw)) return translate(key);
  }
  const detail = raw
    .replace(/^error fetching url:\s*/i, "")
    .replace(/^error:\s*/i, "")
    .replace(/^get\s+"[^"]*":\s*/i, "")
    .trim();
  return detail || raw;
}

// toolInputText renders a tool_use input for display. For Bash it pulls the shell
// command out of the raw input JSON ({"command":…,"description":…}) so the UI shows
// the command itself instead of JSON; other tools fall back to the raw text.
export function toolInputText(tool: string, raw: string): string {
  if (tool !== "Bash") return raw;
  // full input (expanded detail): parse and pull the command out.
  try {
    const o = JSON.parse(raw);
    if (o && typeof o.command === "string") return o.command;
  } catch {
    // collapsed-row summaries are truncated to ~200 chars by the backend, so the
    // JSON tail is cut off and JSON.parse fails — fall through and extract the
    // "command" field by hand, tolerating the missing closing quote.
  }
  const m = raw.match(/"command"\s*:\s*"((?:\\.|[^"\\])*)/);
  if (m) {
    try {
      // re-wrap the captured body and parse to unescape \n, \", \\, etc.
      return JSON.parse('"' + m[1] + '"');
    } catch {
      // truncated mid-escape — unescape the common sequences best-effort.
      return m[1].replace(/\\(["\\/nrt])/g, (_s, c) => (c === "n" ? "\n" : c === "r" ? "\r" : c === "t" ? "\t" : c));
    }
  }
  return raw;
}

// Cache raw data, then format display labels using the current language.
// Commands, tool results and AI text never enter the translation dictionary.
export function formatToolDetail(
  parts: ToolDetailPart[],
  toolName: string,
  outputIsError: boolean,
  translate: TFunction,
): string {
  return parts
    .map((part) => {
      const label = translate(part.kind === "command" ? "chatUI.command" : "chatUI.output");
      const status = part.kind === "output" ? (outputIsError ? " ✕" : " ✓") : "";
      const body = part.failed ? translate("chatUI.loadFailed") : part.text || translate("chatUI.empty");
      return `【${label}${status}】\n${part.kind === "command" ? toolInputText(toolName, body) : body}`;
    })
    .join("\n\n");
}
