"use client";

import * as React from "react";

import {
  BoxIcon,
  CpuIcon,
  RadioTowerIcon,
  SearchIcon,
  SettingsIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { matchesSettingsQuery } from "@/i18n/settings-search";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { LLMProfile, Settings, WorkerPool } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  AutomationExperimentalCard,
  ConstraintsCard,
  IntelligenceCard,
  ProhibitedTargetsCard,
} from "./_components/agent-behavior-cards";
import { BackupCard } from "./_components/backup-card";
import { BasicAuthCard } from "./_components/basic-auth-card";
import { ChatPreferencesCard } from "./_components/chat-preferences-card";
import { McpServerCard } from "./_components/mcp-server-card";
import { PythonInterpreterCard, WebSearchCard, WorkersCard } from "./_components/runtime-tools-cards";
import { SandboxCard } from "./_components/sandbox-card";
import { BrowserSecurityCard, ProxyShortcutCard, TrafficRecordingCard } from "./_components/traffic-security-cards";
import { UpdateCard } from "./_components/update-card";
import { XunjianCard } from "./_components/xunjian-card";

type CategoryId = "maintenance" | "security" | "runtime" | "traffic" | "agent" | "preferences";

const VALID_CATEGORIES: readonly CategoryId[] = [
  "maintenance",
  "security",
  "runtime",
  "traffic",
  "agent",
  "preferences",
];

function isCategoryId(value: string): value is CategoryId {
  return (VALID_CATEGORIES as readonly string[]).includes(value);
}

interface SettingsFormState {
  credentialAgent: boolean;
  credentialBinding: boolean;
  intelligenceEnabled: boolean;
  taskAutoTitleEnabled: boolean;
  chatAutoTitleEnabled: boolean;
  trafficCapture: boolean;
  browserScreenshot: boolean;
  browserScreenshotTimestamp: boolean;
  opsecEnabled: boolean;
  prohibitedTargetsEnabled: boolean;
  xunjianScoutLimit: number;
  xunjianAttackerLimit: number;
  xunjianCriticalLimit: number;
  xunjianPromptTemplate: string;
  agentTrafficBinding: boolean;
  webSearch: boolean;
  backend: string;
  braveKeySet: boolean;
  tavilyKeySet: boolean;
  deepSeekKeySet: boolean;
  webSearchProxy: string;
  globalProxySummary: string;
  proxyPoolCount: number;
  pyInterp: string;
  workers: string;
  workerPools: WorkerPool[];
  injectPlanner: boolean;
  injectWorker: boolean;
  noaCompaction: boolean;
}

const DEFAULT_SETTINGS_STATE: SettingsFormState = {
  credentialAgent: false,
  credentialBinding: false,
  intelligenceEnabled: true,
  taskAutoTitleEnabled: false,
  chatAutoTitleEnabled: false,
  trafficCapture: false,
  browserScreenshot: true,
  browserScreenshotTimestamp: true,
  opsecEnabled: false,
  prohibitedTargetsEnabled: true,
  xunjianScoutLimit: 10,
  xunjianAttackerLimit: 30,
  xunjianCriticalLimit: 30,
  xunjianPromptTemplate: "",
  agentTrafficBinding: true,
  webSearch: false,
  backend: "ddgs",
  braveKeySet: false,
  tavilyKeySet: false,
  deepSeekKeySet: false,
  webSearchProxy: "",
  globalProxySummary: "",
  proxyPoolCount: 0,
  pyInterp: "",
  workers: "3",
  workerPools: [],
  injectPlanner: true,
  injectWorker: true,
  noaCompaction: false,
};

function mapSettingsToState(s: Settings): SettingsFormState {
  return {
    credentialAgent: !!s.credential_agent_enabled,
    credentialBinding: !!s.credential_traffic_binding,
    intelligenceEnabled: s.task_intelligence_enabled !== false,
    taskAutoTitleEnabled: !!s.task_auto_title_enabled,
    chatAutoTitleEnabled: !!s.chat_auto_title_enabled,
    trafficCapture: !!s.traffic_capture,
    browserScreenshot: s.browser_screenshot_enabled !== false,
    browserScreenshotTimestamp: s.browser_screenshot_timestamp_enabled !== false,
    opsecEnabled: !!s.opsec_enabled,
    prohibitedTargetsEnabled: s.prohibited_targets_enabled !== false,
    xunjianScoutLimit: typeof s.xunjian_scout_limit === "number" ? s.xunjian_scout_limit : 10,
    xunjianAttackerLimit: typeof s.xunjian_attacker_limit === "number" ? s.xunjian_attacker_limit : 30,
    xunjianCriticalLimit: typeof s.xunjian_critical_attacker_limit === "number" ? s.xunjian_critical_attacker_limit : 30,
    xunjianPromptTemplate: s.xunjian_prompt_template ?? "",
    agentTrafficBinding: s.agent_traffic_binding !== false,
    webSearch: !!s.web_search_enabled,
    backend: s.web_search_backend || "ddgs",
    braveKeySet: !!s.brave_key_set,
    tavilyKeySet: !!s.tavily_key_set,
    deepSeekKeySet: !!s.deepseek_search_key_set,
    webSearchProxy: s.web_search_proxy ?? "",
    globalProxySummary: s.global_proxy ?? "",
    proxyPoolCount: (s.proxy_pool ?? []).length,
    pyInterp: s.python_interpreter ?? "",
    workers: String(s.workers ?? 3),
    workerPools: Array.isArray(s.worker_pools) ? s.worker_pools : [],
    injectPlanner: s.constraints_inject_planner !== false,
    injectWorker: s.constraints_inject_worker !== false,
    noaCompaction: !!s.noa_compaction,
  };
}

export default function SystemSettingsPage() {
  const { t, liveT, i18n } = useLiveTranslation();
  const [state, setState] = React.useState<SettingsFormState>(DEFAULT_SETTINGS_STATE);
  const [llmProfiles, setLlmProfiles] = React.useState<LLMProfile[]>([]);
  const [loaded, setLoaded] = React.useState(false);
  const [settingsLoaded, setSettingsLoaded] = React.useState(false);
  const [settingQuery, setSettingQuery] = React.useState("");
  const [activeCategory, setActiveCategory] = React.useState<CategoryId>("maintenance");

  const apply = React.useCallback((s: Settings) => {
    setState(mapSettingsToState(s));
  }, []);

  // Restore active tab from URL hash on mount (client-only to keep SSR deterministic).
  React.useEffect(() => {
    const hash = window.location.hash.replace(/^#/, "");
    if (isCategoryId(hash)) {
      setActiveCategory(hash);
    }
  }, []);

  const selectCategory = React.useCallback((id: CategoryId) => {
    setActiveCategory(id);
    setSettingQuery("");
    if (typeof window !== "undefined") {
      window.history.replaceState(null, "", `#${id}`);
    }
  }, []);

  React.useEffect(() => {
    api
      .settings()
      .then((s) => {
        apply(s);
        setSettingsLoaded(true);
      })
      .catch(() => {
        setSettingsLoaded(false);
        toast.error(liveT("settings.workerConfigLocked"));
      })
      .finally(() => setLoaded(true));
  }, [apply, liveT]);

  React.useEffect(() => {
    api
      .llmProfiles()
      .then(setLlmProfiles)
      .catch(() => setLlmProfiles([]));
  }, []);

  const categories = [
    {
      id: "maintenance" as const,
      label: t("settings.category.maintenance"),
      hint: t("settings.category.maintenanceHint"),
      icon: SettingsIcon,
    },
    {
      id: "security" as const,
      label: t("settings.category.security"),
      hint: t("settings.category.securityHint"),
      icon: ShieldCheckIcon,
    },
    {
      id: "runtime" as const,
      label: t("settings.category.runtime"),
      hint: t("settings.category.runtimeHint"),
      icon: BoxIcon,
    },
    {
      id: "traffic" as const,
      label: t("settings.category.traffic"),
      hint: t("settings.category.trafficHint"),
      icon: RadioTowerIcon,
    },
    {
      id: "agent" as const,
      label: t("settings.category.agent"),
      hint: t("settings.category.agentHint"),
      icon: CpuIcon,
    },
    {
      id: "preferences" as const,
      label: t("settings.category.preferences"),
      hint: t("settings.category.preferencesHint"),
      icon: SlidersHorizontalIcon,
    },
  ];

  const items: Array<{
    id: string;
    category: CategoryId;
    keywordKeys: string[];
    render: () => React.ReactNode;
  }> = [
    {
      id: "update",
      category: "maintenance",
      keywordKeys: ["settings.keywords.update"],
      render: () => <UpdateCard />,
    },
    {
      id: "backup",
      category: "maintenance",
      keywordKeys: ["settings.keywords.backup"],
      render: () => <BackupCard />,
    },
    {
      id: "basicAuth",
      category: "security",
      keywordKeys: ["settings.keywords.basicAuth"],
      render: () => <BasicAuthCard />,
    },
    {
      id: "mcpServer",
      category: "security",
      keywordKeys: ["settings.keywords.mcpServer"],
      render: () => <McpServerCard />,
    },
    {
      id: "sandbox",
      category: "runtime",
      keywordKeys: ["settings.keywords.sandbox"],
      render: () => <SandboxCard />,
    },
    {
      id: "workers",
      category: "runtime",
      keywordKeys: ["settings.keywords.workers"],
      render: () => (
        <WorkersCard
          loaded={loaded}
          settingsLoaded={settingsLoaded}
          initialWorkers={state.workers}
          initialWorkerPools={state.workerPools}
          llmProfiles={llmProfiles}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "python",
      category: "runtime",
      keywordKeys: ["settings.keywords.python"],
      render: () => (
        <PythonInterpreterCard loaded={loaded} initialInterpreter={state.pyInterp} onSettingsUpdated={apply} />
      ),
    },
    {
      id: "trafficRecording",
      category: "traffic",
      keywordKeys: ["settings.keywords.trafficCapture", "settings.keywords.trafficBinding"],
      render: () => (
        <TrafficRecordingCard
          loaded={loaded}
          trafficCapture={state.trafficCapture}
          agentTrafficBinding={state.agentTrafficBinding}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "browserSecurity",
      category: "traffic",
      keywordKeys: ["settings.keywords.browserSecurity"],
      render: () => (
        <BrowserSecurityCard
          loaded={loaded}
          browserScreenshot={state.browserScreenshot}
          browserScreenshotTimestamp={state.browserScreenshotTimestamp}
          opsecEnabled={state.opsecEnabled}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "globalProxy",
      category: "traffic",
      keywordKeys: ["settings.keywords.globalProxy"],
      render: () => (
        <ProxyShortcutCard proxyPoolCount={state.proxyPoolCount} globalProxySummary={state.globalProxySummary} />
      ),
    },
    {
      id: "prohibitedTargets",
      category: "agent",
      keywordKeys: ["settings.keywords.prohibitedTargets"],
      render: () => (
        <ProhibitedTargetsCard
          loaded={loaded}
          prohibitedTargetsEnabled={state.prohibitedTargetsEnabled}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "xunjian",
      category: "agent",
      keywordKeys: ["settings.keywords.xunjian"],
      render: () => (
        <XunjianCard
          loaded={loaded}
          scoutLimit={state.xunjianScoutLimit}
          attackerLimit={state.xunjianAttackerLimit}
          criticalLimit={state.xunjianCriticalLimit}
          promptTemplate={state.xunjianPromptTemplate}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "constraints",
      category: "agent",
      keywordKeys: ["settings.keywords.constraints"],
      render: () => (
        <ConstraintsCard
          loaded={loaded}
          injectPlanner={state.injectPlanner}
          injectWorker={state.injectWorker}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "intelligence",
      category: "agent",
      keywordKeys: ["settings.keywords.intelligence"],
      render: () => (
        <IntelligenceCard
          loaded={loaded}
          intelligenceEnabled={state.intelligenceEnabled}
          credentialAgent={state.credentialAgent}
          credentialBinding={state.credentialBinding}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "automation",
      category: "agent",
      keywordKeys: ["settings.keywords.autoTitles", "settings.keywords.noa"],
      render: () => (
        <AutomationExperimentalCard
          loaded={loaded}
          taskAutoTitleEnabled={state.taskAutoTitleEnabled}
          chatAutoTitleEnabled={state.chatAutoTitleEnabled}
          noaCompaction={state.noaCompaction}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "webSearch",
      category: "preferences",
      keywordKeys: ["settings.keywords.webSearch"],
      render: () => (
        <WebSearchCard
          loaded={loaded}
          settings={{
            enabled: state.webSearch,
            backend: state.backend,
            braveKeySet: state.braveKeySet,
            tavilyKeySet: state.tavilyKeySet,
            deepSeekKeySet: state.deepSeekKeySet,
            proxy: state.webSearchProxy,
          }}
          onSettingsUpdated={apply}
        />
      ),
    },
    {
      id: "chatSend",
      category: "preferences",
      keywordKeys: ["settings.keywords.chatSend"],
      render: () => <ChatPreferencesCard />,
    },
  ];

  const trimmedQuery = settingQuery.trim();
  const visibleItems = items.filter((item) =>
    trimmedQuery
      ? item.keywordKeys.some((key) => matchesSettingsQuery(i18n, key, trimmedQuery))
      : item.category === activeCategory,
  );

  const workerCount =
    state.workerPools.length > 0
      ? state.workerPools.reduce((sum, pool) => sum + (Number(pool.workers) || 0), 0)
      : Number(state.workers) || 0;

  const currentCategory = categories.find((c) => c.id === activeCategory);

  return (
    <div className="flex flex-1 flex-col gap-5">
      {/* Header + Search + Quick Status Pills */}
      <div className="flex flex-col gap-4 border-b pb-4">
        <div className="flex flex-col gap-3 md:flex-row md:items-end md:justify-between">
          <div>
            <h1 className="font-semibold text-xl tracking-tight">{t("settings.title")}</h1>
            <p className="mt-0.5 text-muted-foreground text-sm">{t("settings.subtitle")}</p>
          </div>
          <div className="relative w-full md:w-80">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={settingQuery}
              onChange={(event) => setSettingQuery(event.target.value)}
              placeholder={t("settings.searchPlaceholder")}
              className="pr-8 pl-9"
              aria-label={t("settings.searchLabel")}
            />
            {trimmedQuery ? (
              <button
                type="button"
                onClick={() => setSettingQuery("")}
                aria-label={t("settings.clearSearch")}
                className="absolute top-1/2 right-2.5 -translate-y-1/2 rounded-sm p-0.5 text-muted-foreground transition-colors hover:text-foreground"
              >
                <XIcon className="size-3.5" />
              </button>
            ) : null}
          </div>
        </div>

        {/* Live status overview strip */}
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => selectCategory("traffic")}
            className="inline-flex items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-xs transition-colors hover:bg-muted"
          >
            <span
              className={cn(
                "size-1.5 rounded-full",
                state.trafficCapture ? "bg-emerald-500" : "bg-muted-foreground/40",
              )}
            />
            <span className="text-muted-foreground">{t("settings.overview.capture")}</span>
            <span className="font-medium">
              {state.trafficCapture ? t("settings.status.on") : t("settings.status.off")}
            </span>
          </button>

          <button
            type="button"
            onClick={() => selectCategory("agent")}
            className="inline-flex items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-xs transition-colors hover:bg-muted"
          >
            <span
              className={cn(
                "size-1.5 rounded-full",
                state.prohibitedTargetsEnabled ? "bg-emerald-500" : "bg-destructive",
              )}
            />
            <span className="text-muted-foreground">{t("settings.overview.prohibitedTargets")}</span>
            <span className="font-medium">
              {state.prohibitedTargetsEnabled ? t("settings.status.on") : t("settings.status.off")}
            </span>
          </button>

          <button
            type="button"
            onClick={() => selectCategory("traffic")}
            className="inline-flex items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-xs transition-colors hover:bg-muted"
          >
            <span
              className={cn("size-1.5 rounded-full", state.opsecEnabled ? "bg-emerald-500" : "bg-muted-foreground/40")}
            />
            <span className="text-muted-foreground">{t("settings.overview.opsec")}</span>
            <span className="font-medium">
              {state.opsecEnabled ? t("settings.status.on") : t("settings.status.off")}
            </span>
          </button>

          <button
            type="button"
            onClick={() => selectCategory("preferences")}
            className="inline-flex items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-xs transition-colors hover:bg-muted"
          >
            <span
              className={cn("size-1.5 rounded-full", state.webSearch ? "bg-emerald-500" : "bg-muted-foreground/40")}
            />
            <span className="text-muted-foreground">{t("settings.overview.search")}</span>
            <span className="font-medium">{state.webSearch ? t("settings.status.on") : t("settings.status.off")}</span>
          </button>

          <button
            type="button"
            onClick={() => selectCategory("runtime")}
            className="inline-flex items-center gap-1.5 rounded-full border bg-card px-2.5 py-1 text-xs transition-colors hover:bg-muted"
          >
            <span className="text-muted-foreground">{t("settings.overview.workers")}</span>
            <span className="font-medium font-mono tabular-nums">{workerCount}</span>
          </button>
        </div>
      </div>

      {/* Sidebar + Content */}
      <div className="flex min-h-0 flex-1 flex-col gap-5 lg:flex-row lg:items-start">
        <aside className="shrink-0 lg:sticky lg:top-4 lg:w-60">
          <div className="rounded-xl border bg-card/70 p-2">
            <div className="px-2.5 pt-1.5 pb-2 font-medium text-[11px] text-muted-foreground uppercase tracking-wider">
              {t("settings.directory")}
            </div>
            <nav className="flex gap-1 overflow-x-auto lg:flex-col" aria-label={t("settings.categoriesLabel")}>
              {categories.map((category) => {
                const Icon = category.icon;
                const active = !trimmedQuery && activeCategory === category.id;
                const count = items.filter((item) => item.category === category.id).length;
                return (
                  <button
                    key={category.id}
                    type="button"
                    onClick={() => selectCategory(category.id)}
                    className={cn(
                      "group flex min-w-max items-center gap-2.5 rounded-lg px-2.5 py-2.5 text-left transition-colors lg:min-w-0",
                      active ? "bg-primary text-primary-foreground shadow-xs" : "hover:bg-muted/80",
                    )}
                  >
                    <Icon className="size-4 shrink-0" />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium text-sm">{category.label}</span>
                      <span
                        className={cn(
                          "hidden truncate text-xs lg:block",
                          active ? "text-primary-foreground/75" : "text-muted-foreground",
                        )}
                      >
                        {category.hint}
                      </span>
                    </span>
                    <span
                      className={cn(
                        "hidden rounded-md px-1.5 py-0.5 font-mono text-[11px] tabular-nums lg:inline-block",
                        active ? "bg-primary-foreground/15 text-primary-foreground" : "bg-muted text-muted-foreground",
                      )}
                    >
                      {count}
                    </span>
                  </button>
                );
              })}
            </nav>
          </div>
        </aside>

        <main className="min-w-0 max-w-4xl flex-1 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2 px-0.5">
            <div>
              <div className="flex items-center gap-2">
                <h2 className="font-semibold text-base">
                  {trimmedQuery ? t("settings.searchResults") : currentCategory?.label}
                </h2>
                {trimmedQuery ? (
                  <Badge variant="secondary" className="font-normal text-xs tabular-nums">
                    {t("settings.searchCount", { count: visibleItems.length })}
                  </Badge>
                ) : null}
              </div>
              <p className="text-muted-foreground text-xs">
                {trimmedQuery ? t("settings.matchingSettings", { query: trimmedQuery }) : currentCategory?.hint}
              </p>
            </div>
            {trimmedQuery ? (
              <Button type="button" variant="outline" size="sm" onClick={() => setSettingQuery("")}>
                {t("settings.clearSearch")}
              </Button>
            ) : null}
          </div>

          {visibleItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed bg-card/40 px-6 py-12 text-center">
              <SearchIcon className="size-6 text-muted-foreground/50" />
              <p className="font-medium text-sm">{t("settings.searchNoResults")}</p>
              <p className="max-w-sm text-muted-foreground text-xs">{t("settings.searchNoResultsHint")}</p>
              <Button type="button" variant="outline" size="sm" className="mt-2" onClick={() => setSettingQuery("")}>
                {t("settings.clearSearch")}
              </Button>
            </div>
          ) : (
            <div className="space-y-4">
              {visibleItems.map((item) => {
                const cat = categories.find((c) => c.id === item.category);
                return (
                  <div key={item.id} className="space-y-1.5">
                    {trimmedQuery && cat ? (
                      <div className="flex items-center gap-1.5 px-1">
                        <Badge variant="outline" className="font-normal text-[11px] text-muted-foreground">
                          {cat.label}
                        </Badge>
                      </div>
                    ) : null}
                    {item.render()}
                  </div>
                );
              })}
            </div>
          )}
        </main>
      </div>
    </div>
  );
}
