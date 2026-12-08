export type UpdateProxyErrorCode = "invalid_format" | "invalid_scheme" | "invalid_host_or_parts" | "invalid_port";

const ALLOWED_SCHEMES: Record<string, true> = { "http:": true, "https:": true, "socks5:": true, "socks5h:": true };
const OFFICIAL_RELEASE_RE = /^[vV]?((?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*))$/;

/**
 * Normalizes an official release version (e.g. "0.3.38" or "v0.3.38") to a canonical
 * v-prefixed tag ("v0.3.38"). Returns null when missing or not an official release version.
 */
export function normalizeReleaseTag(version?: string | null): string | null {
  const trimmed = (version ?? "").trim();
  const match = OFFICIAL_RELEASE_RE.exec(trimmed);
  if (!match) return null;
  return `v${match[1]}`;
}
function hasWhitespaceOrControlChar(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f) return true;
  }
  return /\s/.test(s);
}

/**
 * Validates an optional update proxy URL using the same rules as backend selfupdate.ParseProxy.
 * Returns null when empty (direct connection) or valid.
 */
export function validateUpdateProxy(raw: string): UpdateProxyErrorCode | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (hasWhitespaceOrControlChar(trimmed)) return "invalid_format";

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return "invalid_format";
  }

  if (!ALLOWED_SCHEMES[parsed.protocol]) {
    return "invalid_scheme";
  }

  if (
    !parsed.hostname ||
    (parsed.pathname !== "" && parsed.pathname !== "/") ||
    parsed.search !== "" ||
    parsed.hash !== "" ||
    trimmed.includes("?") ||
    trimmed.includes("#")
  ) {
    return "invalid_host_or_parts";
  }

  // Reject trailing empty port like "http://127.0.0.1:" which URL normalizes away.
  const withoutScheme = trimmed.slice(parsed.protocol.length + 2);
  const authority = withoutScheme.split("/")[0] ?? "";
  const hostPort = authority.includes("@") ? (authority.slice(authority.lastIndexOf("@") + 1) ?? "") : authority;
  if (hostPort.endsWith(":")) {
    return "invalid_port";
  }

  if (parsed.port !== "") {
    const portNum = Number(parsed.port);
    if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) {
      return "invalid_port";
    }
  }

  return null;
}

/** POSIX single-quote escaping so a validated proxy URL can be pasted directly into a shell. */
export function shellSingleQuote(value: string): string {
  return `'${value.replace(/'/g, "'\\''")}'`;
}

export interface DockerHostUpgradeCommand {
  /** Final copy-ready host shell command, or null until the latest official release tag is known. */
  command: string | null;
  /** Base upgrade command without proxy environment variables, or null until targetTag is known. */
  baseCommand: string | null;
  /** Non-null when .env ARTEX_TAG is pinned to a specific version rather than empty or latest. */
  pinnedTag: string | null;
  /** Normalized v-prefixed latest official release tag passed to --tag, or null when unavailable. */
  targetTag: string | null;
  /** Validated proxy string included in command, or empty string when direct, invalid, or command is unavailable. */
  proxy: string;
  /** Validation error code for proxy, or null when valid/empty. */
  proxyError: UpdateProxyErrorCode | null;
}

export function buildDockerHostUpgradeCommand(opts: {
  deployTag?: string | null;
  latestVersion?: string | null;
  proxy?: string | null;
}): DockerHostUpgradeCommand {
  const rawDeployTag = (opts.deployTag ?? "").trim();
  const pinnedTag = rawDeployTag === "" || rawDeployTag.toLowerCase() === "latest" ? null : rawDeployTag;

  const targetTag = normalizeReleaseTag(opts.latestVersion);
  const baseCommand = targetTag ? `./update.sh --upgrade --tag ${targetTag}` : null;

  const trimmedProxy = (opts.proxy ?? "").trim();
  const proxyError = validateUpdateProxy(trimmedProxy);

  if (!baseCommand) {
    return {
      command: null,
      baseCommand: null,
      pinnedTag,
      targetTag: null,
      proxy: "",
      proxyError,
    };
  }

  if (!trimmedProxy || proxyError) {
    return {
      command: baseCommand,
      baseCommand,
      pinnedTag,
      targetTag,
      proxy: "",
      proxyError,
    };
  }

  const quoted = shellSingleQuote(trimmedProxy);
  return {
    command: `HTTP_PROXY=${quoted} HTTPS_PROXY=${quoted} ALL_PROXY=${quoted} ${baseCommand}`,
    baseCommand,
    pinnedTag,
    targetTag,
    proxy: trimmedProxy,
    proxyError: null,
  };
}
