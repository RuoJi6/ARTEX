"use client";
import * as React from "react";

import {
  Loader2Icon,
  PlugZapIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SaveIcon,
  StarIcon,
  Trash2Icon,
  ZapIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { type UITranslate, useUITranslation } from "@/i18n/use-ui-translation";
import { api } from "@/lib/api";
import type { LLMPoolMember, LLMPoolStatus, LLMProfile, LLMRetryOverride } from "@/lib/types";
import { cn } from "@/lib/utils";

import { ProfileRetryFields, RetryPolicyPanel, ZERO_OVERRIDE } from "./_components/retry";

// 思考开关(thinking.type)与思考强度(reasoning_effort)是两个【互相独立】的字段，
// 各自单独设置——有些接口没有 thinking 字段、只靠强度参数就能激活思考，故需解耦。
// 存库空字符串 = 该字段【不发送】；Radix Select 不接受空 value，故 UI 用 "none"
// 哨兵表示不发送，存取时与 "" 互转（NONE / fromStore / toStore）。
const NONE = "none";
const fromStore = (v?: string) => (v ? v : NONE);
const toStore = (v: string) => (v === NONE ? "" : v);
const THINKING_TYPES = (ui: UITranslate): { value: string; label: string }[] => [
  { value: NONE, label: ui("screen.d703a9bcd8b626") },
  { value: "disabled", label: ui("screen.3fd47edce45b36") },
  { value: "enabled", label: ui("screen.8da97ddda990e7") },
];
// 输出上限用哪个请求字段名（仅 openai 格式有意义）。NONE ↔ "" 走同一套哨兵转换。
const MAX_TOKENS_FIELDS = (ui: UITranslate): { value: string; label: string }[] => [
  { value: NONE, label: ui("screen.af7202f4ddd9ce") },
  { value: "max_completion_tokens", label: "max_completion_tokens" },
];
// 另外几种格式各自定死了字段名，选项对它们无意义，说明文案里直接讲清楚。
const MAX_TOKENS_FIELD_HINTS = (ui: UITranslate): Record<string, string> => ({
  openai: ui("screen.8565b2d7398535"),
  anthropic: ui("screen.55138cdb37fe16"),
  "openai-responses": ui("screen.82b05dbd905574"),
  gemini: ui("llm.maxTokensFieldHint.gemini"),
  vertex: ui("llm.maxTokensFieldHint.vertex"),
});
const EFFORT_LEVELS = (ui: UITranslate): { value: string; label: string }[] => [
  { value: NONE, label: ui("screen.d703a9bcd8b626") },
  { value: "low", label: "low" },
  { value: "medium", label: "medium" },
  { value: "high", label: "high" },
  { value: "xhigh", label: "xhigh" },
  { value: "max", label: "max" },
];

function cooldownText(secs: number) {
  if (secs <= 0) return "";
  if (secs < 60) return `${secs}s`;
  return `${Math.ceil(secs / 60)}min`;
}

// 一个配置在卡片上显示的「是否正常」。没填 Key 的配置根本发不出请求，比熔断更该先说；
// 其余状态来自轮询的熔断记录（轮询关着时不会产生新记录，此时「正常」= 没有已知故障）。
type Health = { label: string; cls: string; hint?: string };
function healthOf(p: LLMProfile, m: LLMPoolMember | undefined, ui: UITranslate): Health {
  const missingCreds =
    p.format === "vertex"
      ? !p.vertex_project || (p.vertex_auth_mode === "service_account" && !p.api_key_hint)
      : !p.api_key_hint;
  if (missingCreds) {
    return {
      label: ui("screen.3c87680f913852"),
      cls: "border-muted-foreground/40 text-muted-foreground",
      hint: ui("screen.2ca6df78a192e6"),
    };
  }
  if (m?.state === "tripped") {
    return {
      label:
        m.cooldown_secs > 0
          ? ui("screen.68c534490c4ad4", { v0: cooldownText(m.cooldown_secs) })
          : ui("screen.230ae98a62aa44"),
      cls: "border-destructive/50 text-destructive",
      hint: m.last_error,
    };
  }
  if (m?.state === "degraded") {
    return {
      label: ui("screen.c00b3a9fb3e0b1", { v0: m.fails }),
      cls: "border-amber-500/50 text-amber-600 dark:text-amber-400",
      hint: m.last_error,
    };
  }
  return { label: ui("screen.296de0e31f8c22"), cls: "border-emerald-500/50 text-emerald-600 dark:text-emerald-400" };
}

// ─────────────────────────────────────────────────────────────────────────────
// 轮询配置抽屉
// ─────────────────────────────────────────────────────────────────────────────

function PoolSheet({
  open,
  onOpenChange,
  pool,
  onReload,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  pool: LLMPoolStatus | null;
  onReload: () => Promise<void>;
}) {
  const { ui } = useUITranslation();

  const [busy, setBusy] = React.useState(false);

  // 冷却倒计时是后端算出的剩余秒数——抽屉开着且有配置不正常时才定时拉，让它走起来。
  React.useEffect(() => {
    if (!open || !pool?.enabled || !pool.chain.some((m) => m.state !== "ok")) return;
    const t = setInterval(() => void onReload(), 10_000);
    return () => clearInterval(t);
  }, [open, pool, onReload]);

  async function toggle(patch: { llm_pool_enabled?: boolean; llm_pool_bind_fallback?: boolean }) {
    if (busy) return;
    setBusy(true);
    try {
      await api.setSettings(patch);
      await onReload();
      if (patch.llm_pool_enabled !== undefined) {
        toast.success(patch.llm_pool_enabled ? ui("screen.6ad92e056b6315") : ui("screen.d610844e23520e"));
      } else {
        toast.success(ui("screen.1bca47356a9bb2"));
      }
    } catch (e) {
      toast.error(ui("screen.f2270e97e1dbe8", { v0: (e as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  async function recover(id?: string) {
    try {
      await api.resetLLMPool(id);
      await onReload();
      toast.success(id ? ui("screen.e8f2d98a9307ed") : ui("screen.462e8191ab7472"));
    } catch (e) {
      toast.error(ui("screen.b50e3ec91f5284", { v0: (e as Error).message }));
    }
  }

  const enabled = pool?.enabled ?? false;
  const chain = pool?.chain ?? [];
  // 参与轮询的成员（排除被标记「不参与轮询」的），顺序即后端实际的尝试顺序。
  const inChain = chain.filter((m) => m.active || !m.excluded);
  const tripped = chain.filter((m) => m.state === "tripped");

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex flex-col gap-0 p-0 data-[side=right]:sm:max-w-lg">
        <SheetHeader className="px-4">
          <SheetTitle className="flex items-center gap-2">
            <ZapIcon className="size-4" /> {ui("screen.ee0d6c3483126c")}
          </SheetTitle>
          <SheetDescription>
            {ui("screen.74040e7db47c5f")}
            <b>{ui("screen.2a26d0dfb00d18")}</b>
            {ui("screen.5d7d896c053816")}
          </SheetDescription>
        </SheetHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-6">
          <div className="flex items-center justify-between gap-4 rounded-lg border p-3">
            <div className="grid gap-0.5">
              <Label className="text-sm">{ui("screen.dc35671c955127")}</Label>
              <p className="text-muted-foreground text-xs">{ui("screen.4e7d9533dde487")}</p>
            </div>
            <Switch
              checked={enabled}
              disabled={busy}
              onCheckedChange={(v) => void toggle({ llm_pool_enabled: v })}
              aria-label={ui("screen.ff0ba9711f9c43")}
            />
          </div>

          {enabled && (
            <>
              <div className="flex items-center justify-between gap-4 rounded-lg border p-3">
                <div className="grid gap-0.5">
                  <Label className="text-sm">{ui("screen.55f46803c3cc2e")}</Label>
                  <p className="text-muted-foreground text-xs">{ui("screen.649a58eb0d3e5e")}</p>
                </div>
                <Switch
                  checked={pool?.bind_fallback ?? false}
                  disabled={busy}
                  onCheckedChange={(v) => void toggle({ llm_pool_bind_fallback: v })}
                  aria-label={ui("screen.297f6440e9bfc7")}
                />
              </div>

              <Separator />

              <div className="grid gap-2">
                <div className="flex items-center justify-between">
                  <Label className="text-sm">{ui("screen.10377d21cbd87a")}</Label>
                  {tripped.length > 0 && (
                    <Button size="sm" variant="ghost" onClick={() => void recover()}>
                      <RotateCcwIcon /> {ui("screen.45dc341db3efb2")}
                    </Button>
                  )}
                </div>
                {inChain.length < 2 && (
                  <p className="text-muted-foreground text-xs">
                    {ui("screen.f009a13b8b7ab0")}
                    {inChain.length} {ui("screen.0796c6e039a0cb")}
                  </p>
                )}
                {chain.map((m) => {
                  const excluded = m.excluded && !m.active;
                  const order = excluded ? null : inChain.findIndex((x) => x.profile_id === m.profile_id) + 1;
                  return (
                    <div
                      key={m.profile_id}
                      className={cn(
                        "grid gap-1 rounded-lg border p-2.5 text-sm",
                        excluded && "opacity-55",
                        m.state === "tripped" && "border-destructive/40",
                      )}
                    >
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="w-5 shrink-0 text-center font-mono text-muted-foreground text-xs">
                          {order ?? "—"}
                        </span>
                        <span className="font-medium">{m.name}</span>
                        {m.active && (
                          <Badge variant="outline" className="border-amber-400/50 text-amber-500">
                            {ui("screen.dd1286c29e9b15")}
                          </Badge>
                        )}
                        {excluded && <Badge variant="outline">{ui("screen.91dc49e5d5ca23")}</Badge>}
                        <div className="ml-auto flex items-center gap-2">
                          {m.state === "tripped" && m.cooldown_secs > 0 && (
                            <span className="text-muted-foreground text-xs">
                              {ui("screen.6cac16b3978937")}
                              {cooldownText(m.cooldown_secs)}
                            </span>
                          )}
                          {m.state === "degraded" && (
                            <span className="text-muted-foreground text-xs">
                              {ui("screen.22f09c41b5a958")}
                              {m.fails} {ui("screen.172fb7e67b9b09")}
                            </span>
                          )}
                          {m.state !== "ok" && (
                            <Button
                              size="icon"
                              variant="ghost"
                              className="size-7"
                              aria-label={ui("screen.904310a2a27a38")}
                              title={ui("screen.73fe1d255e3c1b")}
                              onClick={() => void recover(m.profile_id)}
                            >
                              <RotateCcwIcon className="size-3.5" />
                            </Button>
                          )}
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 pl-7 text-muted-foreground text-xs">
                        <code className="truncate font-mono">{m.model}</code>
                        {!m.active && (
                          <span>
                            {ui("screen.565d64601d4d17")}
                            {m.priority}
                          </span>
                        )}
                      </div>
                      {m.last_error && (
                        <p className="truncate pl-7 font-mono text-muted-foreground text-xs" title={m.last_error}>
                          {m.last_error}
                        </p>
                      )}
                    </div>
                  );
                })}
                {chain.length === 0 && (
                  <div className="rounded-lg border border-dashed p-4 text-center text-muted-foreground text-sm">
                    {ui("screen.038591ac8878c5")}
                  </div>
                )}
              </div>

              <div className="rounded-lg border border-dashed p-3 text-muted-foreground text-xs leading-relaxed">
                {ui("screen.10dc4f02ad4731")}
              </div>
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}

// ─────────────────────────────────────────────────────────────────────────────
// 模型配置抽屉（新建 / 编辑共用同一套表单）
// ─────────────────────────────────────────────────────────────────────────────

function ProfileSheet({
  profile,
  open,
  onOpenChange,
  onSaved,
}: {
  profile: LLMProfile | null; // null = 新建
  open: boolean;
  onOpenChange: (o: boolean) => void;
  onSaved: (id: string) => void;
}) {
  const { ui } = useUITranslation();

  const isNew = !profile;
  const [name, setName] = React.useState("");
  const [format, setFormat] = React.useState<"anthropic" | "openai" | "openai-responses" | "gemini" | "vertex" | "jev">(
    "anthropic",
  );
  const [model, setModel] = React.useState("");
  const [baseUrl, setBaseUrl] = React.useState("");
  const [proxy, setProxy] = React.useState("");
  const [apiKey, setApiKey] = React.useState("");
  const [keyHint, setKeyHint] = React.useState("");
  const [vertexProject, setVertexProject] = React.useState("");
  const [vertexLocation, setVertexLocation] = React.useState("global");
  const [vertexAuthMode, setVertexAuthMode] = React.useState<"adc" | "service_account">("adc");
  const [rps, setRps] = React.useState("0");
  const [rpm, setRpm] = React.useState("0");
  const [cw, setCw] = React.useState("0"); // 上下文窗口(K tokens);0=默认200K
  const [thinkingType, setThinkingType] = React.useState(NONE);
  const [effort, setEffort] = React.useState(NONE);
  const [priority, setPriority] = React.useState("0"); // 轮询顺位;越大越先
  const [poolExclude, setPoolExclude] = React.useState(false);
  const [streaming, setStreaming] = React.useState(true); // true=流式(默认);false=非流式
  const [maxTokens, setMaxTokens] = React.useState("0"); // 单次回复输出上限;0=不发送
  const [maxTokensField, setMaxTokensField] = React.useState(NONE); // 上限用哪个字段名;NONE=max_tokens
  const [sessionHeaderKey, setSessionHeaderKey] = React.useState(""); // 自定义会话头名;空=不发送
  const [retry, setRetry] = React.useState<LLMRetryOverride>(ZERO_OVERRIDE); // 本配置的重试覆盖;全 0=跟随全局
  const [testing, setTesting] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [models, setModels] = React.useState<string[]>([]);
  const [loadingModels, setLoadingModels] = React.useState(false);
  const [modelsOpen, setModelsOpen] = React.useState(false);

  // 每次打开时从传入的 profile 灌一遍表单（新建则重置为默认值）。抽屉关掉再打开
  // 就是一次干净的开始，不会留下上一个配置的残影。
  React.useEffect(() => {
    if (!open) return;
    setName(profile?.name ?? "");
    setFormat(
      profile?.format === "openai" ||
        profile?.format === "openai-responses" ||
        profile?.format === "gemini" ||
        profile?.format === "vertex" ||
        profile?.format === "jev"
        ? profile.format
        : "anthropic",
    );
    setModel(profile?.model ?? (profile?.format === "jev" ? "jev-latest" : ""));
    setBaseUrl(profile?.base_url ?? "");
    setProxy(profile?.proxy ?? "");
    setVertexProject(profile?.vertex_project ?? "");
    setVertexLocation(profile?.vertex_location || "global");
    setVertexAuthMode(profile?.vertex_auth_mode === "service_account" ? "service_account" : "adc");
    setRps(String(profile?.rate_per_second ?? 0));
    setRpm(String(profile?.rate_per_minute ?? 0));
    setCw(String(profile?.context_window_k ?? 0));
    setThinkingType(fromStore(profile?.thinking_type));
    setEffort(fromStore(profile?.reasoning_effort));
    setPriority(String(profile?.priority ?? 0));
    setPoolExclude(profile?.pool_exclude ?? false);
    setStreaming(profile?.streaming ?? true);
    setMaxTokens(String(profile?.max_tokens ?? 0));
    setMaxTokensField(fromStore(profile?.max_tokens_field));
    setSessionHeaderKey(profile?.session_header_key ?? "");
    setRetry(profile?.retry ?? ZERO_OVERRIDE);
    setApiKey("");
    setKeyHint(profile?.api_key_hint ?? "");
    setModels([]);
    setModelsOpen(false);
  }, [open, profile]);

  const profileId = profile ? Number(profile.id) : undefined;

  async function loadModels() {
    if (loadingModels) return;
    setLoadingModels(true);
    setModels([]);
    try {
      const r = await api.fetchLLMModels(
        format,
        baseUrl,
        apiKey,
        proxy,
        profileId,
        format === "vertex" ? vertexProject.trim() : "",
        format === "vertex" ? vertexLocation.trim() : "",
        format === "vertex" ? vertexAuthMode : "",
      );
      if (r.ok && r.models && r.models.length > 0) {
        setModels(r.models);
        setModelsOpen(true);
        toast.success(ui("screen.cba1025637836d", { v0: r.models.length }));
      } else {
        toast.error(ui("screen.72346c6155f559", { v0: r.error ?? ui("screen.093bf588b825d2") }));
      }
    } catch (e) {
      toast.error(ui("screen.bf7c248d779cd7", { v0: (e as Error).message }));
    } finally {
      setLoadingModels(false);
    }
  }

  async function testConnection() {
    if (testing) return;
    setTesting(true);
    try {
      // 用配置实际会跑的思考参数来测，这样不支持该字段的模型在这里就失败，
      // 而不是等到跑任务时才炸。传 profile id：Key 输入框留空时用已存的 Key。
      const r = await api.testLLM(
        format,
        model,
        baseUrl,
        apiKey,
        proxy,
        toStore(thinkingType),
        toStore(effort),
        profileId,
        streaming,
        sessionHeaderKey.trim(),
        format === "vertex" ? vertexProject.trim() : "",
        format === "vertex" ? vertexLocation.trim() : "",
        format === "vertex" ? vertexAuthMode : "",
      );
      // 回复内容一并展示：看得见模型确实说了话，才算和会话里跑通是一回事。
      if (r.ok)
        toast.success(ui("screen.93d5dd1011a40a", { v0: r.latency_ms ?? "?", v1: r.model ?? model }), {
          description: r.reply ? ui("screen.38982edd7ce6f4", { v0: r.reply }) : undefined,
        });
      else toast.error(ui("screen.a94694b2dddf55", { v0: r.error ?? ui("screen.4d8c1c5b428307") }));
    } catch (e) {
      toast.error(ui("screen.51787f607cb79a", { v0: (e as Error).message }));
    } finally {
      setTesting(false);
    }
  }

  async function save() {
    if (!name.trim() || !model.trim()) {
      toast.error(ui("screen.423920e9ada105"));
      return;
    }
    if (saving) return;
    setSaving(true);
    try {
      const { id } = await api.saveLLMProfile({
        ...(profile ? { id: Number(profile.id) } : {}),
        name: name.trim(),
        format,
        model: model.trim(),
        base_url: baseUrl.trim(),
        proxy: proxy.trim(),
        api_key: format === "vertex" && vertexAuthMode === "adc" ? "" : apiKey,
        rate_per_second: Number(rps) || 0,
        rate_per_minute: Number(rpm) || 0,
        context_window_k: Number(cw) || 0,
        thinking_type: toStore(thinkingType),
        reasoning_effort: toStore(effort),
        priority: Number(priority) || 0,
        pool_exclude: poolExclude,
        streaming,
        max_tokens: Math.max(0, Number(maxTokens) || 0),
        // 字段名开关只对 openai(Chat Completions) 有意义，其它格式一律回落到默认；
        // 后端也会再做一次同样的归一化，这里只是别让 UI 送出自相矛盾的值。
        max_tokens_field: format === "openai" ? toStore(maxTokensField) : "",
        session_header_key: sessionHeaderKey.trim(),
        retry,
        vertex_project: format === "vertex" ? vertexProject.trim() : "",
        vertex_location: format === "vertex" ? vertexLocation.trim() : "",
        vertex_auth_mode: format === "vertex" ? vertexAuthMode : "",
      });
      if (isNew) toast.success(ui("screen.f829d810ba52c6", { v0: name.trim() }));
      else toast.success(profile?.is_default ? ui("screen.99d4670a4b1381") : ui("screen.1bd91a7d0c53c9"));
      onSaved(String(id));
      onOpenChange(false);
    } catch (e) {
      toast.error(ui("screen.20e1b0f2590bc7", { v0: (e as Error).message }));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="flex flex-col gap-0 p-0 data-[side=right]:min-w-[420px] data-[side=right]:sm:max-w-xl"
      >
        <SheetHeader className="px-4">
          <SheetTitle className="flex items-center gap-2">
            {isNew ? ui("screen.98379af19aac76") : ui("screen.ba67c9a95861d5", { v0: profile?.name })}
            {profile?.is_default && (
              <Badge variant="outline" className="border-amber-400/50 text-amber-500">
                {ui("screen.4f056f1db6711a")}
              </Badge>
            )}
          </SheetTitle>
          <SheetDescription>{isNew ? ui("screen.2b515ad30ad7d6") : ui("screen.ed62b89f2cd7f3")}</SheetDescription>
        </SheetHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="grid gap-2">
              <Label htmlFor="p-name">{ui("screen.d44e9b3d3b31d3")}</Label>
              <Input
                id="p-name"
                placeholder={ui("screen.a6bf40aad8ffb3")}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div className="grid gap-2">
              <Label>{ui("screen.0e8b1c78c5f335")}</Label>
              <Select
                value={format}
                onValueChange={(v) => {
                  const next = v as "anthropic" | "openai" | "openai-responses" | "gemini" | "vertex" | "jev";
                  setFormat(next);
                  if (next === "jev" && !model.trim()) setModel("jev-latest");
                }}
              >
                <SelectTrigger>
                  <SelectValue placeholder={ui("screen.8a9eac0ac485ca")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="anthropic">Anthropic</SelectItem>
                  <SelectItem value="openai">OpenAI (Chat Completions)</SelectItem>
                  <SelectItem value="openai-responses">OpenAI (Responses API)</SelectItem>
                  <SelectItem value="gemini">Google Gemini</SelectItem>
                  <SelectItem value="vertex">Google Vertex AI</SelectItem>
                  <SelectItem value="jev">{ui("screen.1959e996efa50a")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="grid gap-2">
            <Label htmlFor="p-model">{ui("screen.c98e118e0a43f0")}</Label>
            <div className="flex gap-2">
              <Input
                id="p-model"
                className="font-mono"
                placeholder={format === "gemini" || format === "vertex" ? "gemini-2.5-pro" : "claude-opus-4-8"}
                value={model}
                onChange={(e) => setModel(e.target.value)}
              />
              {/* modal: 这个 Popover 的内容被 portal 到 <body>，在 Sheet 的滚动锁之外，
                  不加 modal 时列表能渲染却滚不动。modal 让它自己持有最上层滚动锁。 */}
              <Popover open={modelsOpen} onOpenChange={setModelsOpen} modal>
                <PopoverTrigger asChild>
                  <Button
                    type="button"
                    variant="outline"
                    size="icon"
                    className="shrink-0"
                    disabled={loadingModels}
                    onClick={loadModels}
                    title={ui("screen.8df45c6e6154da")}
                  >
                    {loadingModels ? <Loader2Icon className="animate-spin" /> : <RefreshCwIcon />}
                  </Button>
                </PopoverTrigger>
                {models.length > 0 && (
                  <PopoverContent className="max-h-72 w-72 gap-0 overflow-y-auto overscroll-contain p-1" align="end">
                    {models.map((m) => (
                      <button
                        key={m}
                        type="button"
                        className="w-full shrink-0 rounded-md px-2 py-1.5 text-left font-mono text-xs hover:bg-accent hover:text-accent-foreground"
                        onClick={() => {
                          setModel(m);
                          setModelsOpen(false);
                        }}
                      >
                        {m}
                      </button>
                    ))}
                  </PopoverContent>
                )}
              </Popover>
            </div>
            {format === "jev" && (
              <p className="text-muted-foreground text-xs">
                {ui("screen.2b226df50885ba")}
                <code className="font-mono">jev-latest</code>。
              </p>
            )}
          </div>

          <div className="grid gap-2">
            <Label htmlFor="p-base-url">{ui("screen.d1200d4f462127")}</Label>
            <Input
              id="p-base-url"
              className="font-mono"
              placeholder={
                format === "gemini"
                  ? "https://generativelanguage.googleapis.com/v1beta"
                  : format === "vertex"
                    ? "https://aiplatform.googleapis.com/v1 (optional)"
                    : "https://api.openai.com/v1"
              }
              value={baseUrl}
              onChange={(e) => setBaseUrl(e.target.value)}
            />
          </div>

          <div className="grid gap-2">
            <Label htmlFor="p-proxy">{ui("screen.a9b70f38a45cde")}</Label>
            <Input
              id="p-proxy"
              className="font-mono"
              placeholder="socks5://user:pass@127.0.0.1:1080 · http://127.0.0.1:8080"
              value={proxy}
              onChange={(e) => setProxy(e.target.value)}
            />
            <p className="text-muted-foreground text-xs">{ui("screen.e65751b638de61")}</p>
          </div>

          <div className="grid gap-2">
            <Label htmlFor="p-session-header">{ui("screen.8d524f0d5c5951")}</Label>
            <Input
              id="p-session-header"
              className="font-mono"
              placeholder={ui("screen.61e2ed5f4d43e5")}
              value={sessionHeaderKey}
              onChange={(e) => setSessionHeaderKey(e.target.value)}
            />
            <p className="text-muted-foreground text-xs">
              {ui("screen.b71d704f632bf3")}
              <b>{ui("screen.b6b1d20850b049")}</b>
              {ui("screen.ce053ce3d5ec1a")}
            </p>
          </div>

          {format === "vertex" && (
            <div className="grid gap-4 rounded-lg border p-3">
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="grid gap-2">
                  <Label htmlFor="p-vertex-project">GCP Project</Label>
                  <Input
                    id="p-vertex-project"
                    className="font-mono"
                    placeholder="my-gcp-project"
                    value={vertexProject}
                    onChange={(e) => setVertexProject(e.target.value)}
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="p-vertex-location">Location</Label>
                  <Input
                    id="p-vertex-location"
                    className="font-mono"
                    placeholder="global"
                    value={vertexLocation}
                    onChange={(e) => setVertexLocation(e.target.value)}
                  />
                </div>
              </div>
              <div className="grid gap-2">
                <Label>Authentication</Label>
                <Select
                  value={vertexAuthMode}
                  onValueChange={(v) => setVertexAuthMode(v === "service_account" ? "service_account" : "adc")}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="adc">gcloud auth application-default login (ADC)</SelectItem>
                    <SelectItem value="service_account">service-account.json</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              {vertexAuthMode === "service_account" && (
                <div className="grid gap-2">
                  <div className="flex items-center justify-between gap-2">
                    <Label htmlFor="p-api-key">Service Account JSON / File Path</Label>
                    <label className="cursor-pointer text-xs text-primary hover:underline">
                      Upload .json
                      <input
                        type="file"
                        accept=".json,application/json"
                        className="hidden"
                        onChange={(e) => {
                          const file = e.target.files?.[0];
                          if (!file) return;
                          file.text().then((txt) => setApiKey(txt));
                        }}
                      />
                    </label>
                  </div>
                  <Input
                    id="p-api-key"
                    type="password"
                    className="font-mono"
                    placeholder={
                      keyHint
                        ? ui("screen.d717c6180a8bd7", { v0: keyHint })
                        : "/path/to/service-account.json or paste JSON"
                    }
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                  />
                </div>
              )}
            </div>
          )}

          {format !== "vertex" && (
            <div className="grid gap-2">
              <Label htmlFor="p-api-key">API Key</Label>
              <Input
                id="p-api-key"
                type="password"
                placeholder={keyHint ? ui("screen.d717c6180a8bd7", { v0: keyHint }) : "sk-…"}
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
              />
            </div>
          )}

          <div className="grid gap-4 sm:grid-cols-3">
            <div className="grid gap-2">
              <Label htmlFor="p-rps">{ui("screen.5056d3f98eb0a0")}</Label>
              <Input id="p-rps" type="number" min={0} value={rps} onChange={(e) => setRps(e.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="p-rpm">{ui("screen.88748996a5c2b6")}</Label>
              <Input id="p-rpm" type="number" min={0} value={rpm} onChange={(e) => setRpm(e.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="p-cw">{ui("screen.cecf4a065e4c78")}</Label>
              <Input
                id="p-cw"
                type="number"
                min={0}
                max={1000}
                value={cw}
                onChange={(e) => setCw(e.target.value)}
                placeholder="200"
              />
            </div>
          </div>
          <p className="-mt-2 text-muted-foreground text-xs">{ui("screen.1307d9b7f2242d")}</p>

          <div className="grid gap-3 rounded-lg border p-3">
            <div className="flex items-center justify-between gap-4">
              <div className="grid gap-0.5">
                <Label htmlFor="p-priority" className="text-sm">
                  {ui("screen.06291dedde05ce")}
                </Label>
                <p className="text-muted-foreground text-xs">{ui("screen.0f940d8051631f")}</p>
              </div>
              <Input
                id="p-priority"
                type="number"
                className="w-24 shrink-0"
                value={priority}
                onChange={(e) => setPriority(e.target.value)}
              />
            </div>
            <div className="flex items-center justify-between gap-4 border-t pt-3">
              <div className="grid gap-0.5">
                <Label className="text-sm">{ui("screen.91dc49e5d5ca23")}</Label>
                <p className="text-muted-foreground text-xs">{ui("screen.ea107b0bebccd2")}</p>
              </div>
              <Switch checked={poolExclude} onCheckedChange={setPoolExclude} aria-label={ui("screen.91dc49e5d5ca23")} />
            </div>
            <div className="flex items-center justify-between gap-4 border-t pt-3">
              <div className="grid gap-0.5">
                <Label className="text-sm">{ui("screen.d018137e5c29ca")}</Label>
                <p className="text-muted-foreground text-xs">{ui("screen.f390431c7b9d51")}</p>
              </div>
              <Switch checked={streaming} onCheckedChange={setStreaming} aria-label={ui("screen.c65e6c6ea8ca51")} />
            </div>
          </div>

          <div className="grid gap-3 rounded-lg border p-3">
            <div className="flex items-center justify-between gap-4">
              <div className="grid gap-0.5">
                <Label htmlFor="p-max-tokens" className="text-sm">
                  {ui("screen.8f5eff776ea80b")}
                </Label>
                <p className="text-muted-foreground text-xs">{ui("screen.30681a7feec710")}</p>
              </div>
              <Input
                id="p-max-tokens"
                type="number"
                min={0}
                className="w-28 shrink-0"
                value={maxTokens}
                onChange={(e) => setMaxTokens(e.target.value)}
                placeholder="0"
              />
            </div>
            <div className="flex items-center justify-between gap-4 border-t pt-3">
              <div className="grid gap-0.5">
                <Label className="text-sm">{ui("screen.8928d6ea882585")}</Label>
                <p className="text-muted-foreground text-xs">{MAX_TOKENS_FIELD_HINTS(ui)[format]}</p>
              </div>
              <Select
                value={format === "openai" ? maxTokensField : NONE}
                onValueChange={setMaxTokensField}
                disabled={format !== "openai"}
              >
                <SelectTrigger className="w-56 shrink-0">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {MAX_TOKENS_FIELDS(ui).map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="grid gap-3 rounded-lg border p-3">
            <div className="flex items-center justify-between gap-4">
              <div className="grid gap-0.5">
                <Label className="text-sm">{ui("screen.2b3cb23e2fac87")}</Label>
                <p className="text-muted-foreground text-xs">{ui("screen.3937928bb46ddd")}</p>
              </div>
              <Select value={thinkingType} onValueChange={setThinkingType}>
                <SelectTrigger className="w-32 shrink-0">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {THINKING_TYPES(ui).map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex items-center justify-between gap-4 border-t pt-3">
              <div className="grid gap-0.5">
                <Label className="text-sm">{ui("screen.3357601c368024")}</Label>
                <p className="text-muted-foreground text-xs">{ui("screen.dcbb23dc9258c8")}</p>
              </div>
              <Select value={effort} onValueChange={setEffort}>
                <SelectTrigger className="w-32 shrink-0">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {EFFORT_LEVELS(ui).map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          <ProfileRetryFields value={retry} onChange={setRetry} />
        </div>

        <div className="flex gap-2 border-t px-4 py-3">
          <Button variant="outline" onClick={testConnection} disabled={testing}>
            {testing ? <Loader2Icon className="animate-spin" /> : <PlugZapIcon />}
            {testing ? ui("screen.105a9082c346f9") : ui("screen.0a98a48eaaac41")}
          </Button>
          <Button onClick={save} disabled={saving} className="flex-1">
            {saving && <Loader2Icon className="animate-spin" />}
            {!saving && (isNew ? <PlusIcon /> : <SaveIcon />)}
            {isNew ? ui("screen.50ef2f4cf6a469") : ui("screen.a3030bf8f16dc6")}
          </Button>
        </div>
      </SheetContent>
    </Sheet>
  );
}

// ─────────────────────────────────────────────────────────────────────────────

export default function LLMPage() {
  const { ui } = useUITranslation();

  const [profiles, setProfiles] = React.useState<LLMProfile[]>([]);
  const [pool, setPool] = React.useState<LLMPoolStatus | null>(null);
  const [poolOpen, setPoolOpen] = React.useState(false);
  // 抽屉的开关和内容分开存：关闭时 editing 保持不变，否则关闭动画期间标题会从
  // 「编辑 X」闪成「新建」。editing = null 表示新建。
  const [editOpen, setEditOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<LLMProfile | null>(null);
  const openEditor = React.useCallback((p: LLMProfile | null) => {
    setEditing(p);
    setEditOpen(true);
  }, []);

  const loadPool = React.useCallback(async () => {
    try {
      setPool(await api.llmPool());
    } catch {
      /* ignore */
    }
  }, []);

  const load = React.useCallback(async () => {
    try {
      setProfiles(await api.llmProfiles());
    } catch {
      /* ignore */
    }
    await loadPool();
  }, [loadPool]);

  React.useEffect(() => {
    void load();
  }, [load]);

  // 卡片上的健康徽章按 profile id 取轮询状态。
  const health = React.useMemo(() => {
    const m = new Map<string, LLMPoolMember>();
    for (const c of pool?.chain ?? []) m.set(c.profile_id, c);
    return m;
  }, [pool]);

  async function activate(id: string, name: string) {
    try {
      await api.activateLLMProfile(id);
      toast.success(ui("screen.9656bea09ffebb", { v0: name }));
      await load();
    } catch (e) {
      toast.error(ui("screen.183c05557317c6", { v0: (e as Error).message }));
    }
  }

  async function remove(p: LLMProfile) {
    if (p.is_default) {
      toast.error(ui("screen.0ff5af7ae5d53c"));
      return;
    }
    try {
      await api.deleteLLMProfile(p.id);
      toast.success(ui("screen.e196bc4beeeaad", { v0: p.name }));
      await load();
    } catch (e) {
      toast.error(ui("screen.77dcc9d08e857c", { v0: (e as Error).message }));
    }
  }

  const poolOn = pool?.enabled ?? false;

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="font-semibold text-xl tracking-tight">LLM</h1>
          <p className="text-muted-foreground text-sm">{ui("screen.2599dbd3765970")}</p>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="outline" onClick={() => setPoolOpen(true)}>
            <ZapIcon /> {ui("screen.a3ae904222e90f")}
            {poolOn && (
              <Badge variant="outline" className="ml-1 border-emerald-500/50 text-emerald-600 dark:text-emerald-400">
                {ui("screen.8a4ef3e48e4e8a")}
              </Badge>
            )}
          </Button>
          <Button size="sm" variant="outline" onClick={() => openEditor(null)}>
            <PlusIcon /> {ui("screen.50ef2f4cf6a469")}
          </Button>
        </div>
      </div>

      <Tabs defaultValue="profiles" className="flex-1">
        <TabsList>
          <TabsTrigger value="profiles">{ui("screen.8cbcf741e727db")}</TabsTrigger>
          <TabsTrigger value="retry">{ui("screen.939dba970cbff9")}</TabsTrigger>
        </TabsList>

        <TabsContent value="profiles" className="mt-4">
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
            {profiles.map((p) => {
              const h = healthOf(p, health.get(p.id), ui);
              return (
                // biome-ignore lint/a11y/useSemanticElements: 卡片内含自己的操作按钮，用原生 <button> 会造成按钮嵌套（非法 HTML）
                <Card
                  key={p.id}
                  role="button"
                  tabIndex={0}
                  onClick={() => openEditor(p)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      openEditor(p);
                    }
                  }}
                  className={cn(
                    "cursor-pointer gap-0 py-4 outline-none transition-colors hover:border-foreground/30",
                    p.is_default && "border-amber-400/50 bg-amber-400/5",
                  )}
                >
                  <CardContent className="grid gap-2 px-4">
                    <div className="flex items-start gap-2">
                      <StarIcon
                        className={cn(
                          "mt-0.5 size-4 shrink-0",
                          p.is_default ? "fill-amber-400 text-amber-400" : "text-muted-foreground",
                        )}
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate font-medium text-sm">{p.name}</span>
                          <Badge variant="outline" className="uppercase">
                            {p.format === "jev" ? "Jev / System One" : p.format}
                          </Badge>
                          <Badge variant="outline" className={cn("ml-auto", h.cls)} title={h.hint}>
                            {h.label}
                          </Badge>
                        </div>
                        <code className="mt-1 block truncate font-mono text-muted-foreground text-xs">{p.model}</code>
                      </div>
                    </div>

                    <div className="flex flex-wrap gap-x-3 gap-y-0.5 pl-6 text-muted-foreground text-xs">
                      {p.api_key_hint && <span>{p.api_key_hint}</span>}
                      <span>
                        {p.rate_per_second}/s · {p.rate_per_minute}/min
                      </span>
                      {p.proxy && (
                        <span className="truncate">
                          {ui("screen.5e84ea61e8386a")}
                          {p.proxy}
                        </span>
                      )}
                      {p.reasoning_effort && (
                        <span>
                          {ui("screen.8cf0105d35ee8d")}
                          {p.reasoning_effort === "off" ? ui("screen.5d0ae622f61f8e") : p.reasoning_effort}
                        </span>
                      )}
                      {/* 轮询相关的两个字段只在轮询开着时才有意义，关着时不占版面 */}
                      {poolOn &&
                        !p.is_default &&
                        (p.pool_exclude ? (
                          <span>{ui("screen.91dc49e5d5ca23")}</span>
                        ) : (
                          <span>
                            {ui("screen.565d64601d4d17")}
                            {p.priority ?? 0}
                          </span>
                        ))}
                    </div>

                    <div className="mt-1 flex gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        className="flex-1"
                        disabled={p.is_default || p.format === "jev"}
                        onClick={(e) => {
                          e.stopPropagation();
                          void activate(p.id, p.name);
                        }}
                      >
                        {p.is_default
                          ? ui("screen.8f3c822f08add5")
                          : p.format === "jev"
                            ? ui("screen.a50267496fb58e")
                            : ui("screen.4b670950419567")}
                      </Button>
                      <Button
                        size="icon"
                        variant="outline"
                        aria-label={ui("screen.49b82b04bd1a7d")}
                        onClick={(e) => {
                          e.stopPropagation();
                          void remove(p);
                        }}
                      >
                        <Trash2Icon className="text-destructive" />
                      </Button>
                    </div>
                  </CardContent>
                </Card>
              );
            })}
            {profiles.length === 0 && (
              <div className="col-span-full rounded-lg border border-dashed p-10 text-center text-muted-foreground text-sm">
                {ui("screen.39aa348a5b607d")}
              </div>
            )}
          </div>
        </TabsContent>

        <TabsContent value="retry" className="mt-4">
          <RetryPolicyPanel />
        </TabsContent>
      </Tabs>

      <ProfileSheet profile={editing} open={editOpen} onOpenChange={setEditOpen} onSaved={() => void load()} />
      <PoolSheet open={poolOpen} onOpenChange={setPoolOpen} pool={pool} onReload={loadPool} />
    </div>
  );
}
