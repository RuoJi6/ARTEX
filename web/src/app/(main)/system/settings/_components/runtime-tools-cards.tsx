"use client";

import * as React from "react";

import { CpuIcon, PlusIcon, SearchIcon, TerminalIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { LLMProfile, Settings, WorkerPool } from "@/lib/types";

import { SettingRow, SettingsSectionCard } from "./settings-primitives";

export function WorkersCard({
  loaded,
  settingsLoaded,
  initialWorkers,
  initialWorkerPools,
  llmProfiles,
  onSettingsUpdated,
}: {
  loaded: boolean;
  settingsLoaded: boolean;
  initialWorkers: string;
  initialWorkerPools: WorkerPool[];
  llmProfiles: LLMProfile[];
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [workers, setWorkers] = React.useState(initialWorkers);
  const [workerPools, setWorkerPools] = React.useState<WorkerPool[]>(initialWorkerPools);
  const [savingWorkers, setSavingWorkers] = React.useState(false);

  React.useEffect(() => {
    setWorkers(initialWorkers);
  }, [initialWorkers]);

  React.useEffect(() => {
    setWorkerPools(initialWorkerPools);
  }, [initialWorkerPools]);

  const poolTotal = workerPools.reduce((sum, pool) => sum + (Number(pool.workers) || 0), 0);
  const displayTotal = workerPools.length > 0 ? poolTotal : Number(workers) || 0;

  const addWorkerPool = () => setWorkerPools((pools) => [...pools, { profile_id: "", workers: 1 }]);

  const saveWorkers = () => {
    if (!settingsLoaded) {
      toast.error(t("settings.workerConfigLoadFailed"));
      return;
    }
    const n = Number(workers);
    if (workerPools.length > 0) {
      const total = workerPools.reduce((sum, pool) => sum + Number(pool.workers), 0);
      if (workerPools.some((pool) => !pool.profile_id)) {
        toast.error(t("settings.choosePoolProfile"));
        return;
      }
      if (workerPools.some((pool) => !Number.isInteger(Number(pool.workers)) || Number(pool.workers) <= 0)) {
        toast.error(t("settings.positivePoolWorkers"));
        return;
      }
      if (total > 50) {
        toast.error(t("settings.workerLimit"));
        return;
      }
      const ids = workerPools.map((pool) => pool.profile_id);
      if (new Set(ids).size !== ids.length) {
        toast.error(t("settings.duplicatePoolProfile"));
        return;
      }
      setSavingWorkers(true);
      api
        .setSettings({
          workers: total,
          worker_pools: workerPools.map((pool) => ({ ...pool, workers: Number(pool.workers) })),
        })
        .then((s) => {
          onSettingsUpdated(s);
          toast.success(t("settings.workerPoolsSaved"));
        })
        .catch((e) => toast.error(t("settings.saveFailed", { message: localizedError(e, t) })))
        .finally(() => setSavingWorkers(false));
      return;
    }
    if (!Number.isInteger(n) || n <= 0) {
      toast.error(t("settings.positiveConcurrency"));
      return;
    }
    setSavingWorkers(true);
    api
      .setSettings({ workers: n, worker_pools: [] })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(t("settings.workersSaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)))
      .finally(() => setSavingWorkers(false));
  };

  return (
    <SettingsSectionCard
      icon={CpuIcon}
      title={t("settings.workers")}
      badge={
        <Badge variant="secondary" className="font-mono text-xs tabular-nums">
          {displayTotal}
        </Badge>
      }
      description={
        <>
          {t("settings.workersHelpStart")}
          <b>{t("settings.workersLiveUpdate")}</b>
          {t("settings.workersDrainHelp")}
        </>
      }
      contentClassName="flex flex-col gap-3.5"
    >
      <div className="flex flex-col gap-2.5 rounded-lg border bg-muted/20 p-3">
        <div className="flex items-center justify-between gap-2">
          <Label className="font-medium text-sm">{t("settings.workerPools")}</Label>
          <Button
            variant="outline"
            size="sm"
            onClick={addWorkerPool}
            disabled={!loaded || !settingsLoaded || savingWorkers}
          >
            <PlusIcon className="mr-1 size-3.5" />
            {t("settings.addPool")}
          </Button>
        </div>

        {workerPools.map((pool, index) => {
          const selected = llmProfiles.find((profile) => profile.id === pool.profile_id);
          const placeholder =
            selected?.name ||
            (pool.profile_id ? t("settings.unavailableProfile", { id: pool.profile_id }) : t("settings.chooseProfile"));
          return (
            // biome-ignore lint/suspicious/noArrayIndexKey: pool rows are edited in place and only deleted.
            <div className="flex items-center gap-2" key={`${pool.profile_id}-${index}`}>
              <Select
                value={pool.profile_id || undefined}
                disabled={!settingsLoaded || savingWorkers}
                onValueChange={(value) =>
                  setWorkerPools((current) =>
                    current.map((item, itemIndex) => (itemIndex === index ? { ...item, profile_id: value } : item)),
                  )
                }
              >
                <SelectTrigger className="min-w-0 flex-1 bg-background">
                  <SelectValue placeholder={placeholder} />
                </SelectTrigger>
                <SelectContent>
                  {!selected && pool.profile_id ? (
                    <SelectItem value={pool.profile_id}>
                      {t("settings.profilePrefix")}
                      {pool.profile_id}
                      {t("settings.profileUnavailableSuffix")}
                    </SelectItem>
                  ) : null}
                  {llmProfiles
                    .filter((profile) => profile.format !== "jev")
                    .map((profile) => (
                      <SelectItem key={profile.id} value={profile.id}>
                        {profile.name} · {profile.model}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
              <Input
                type="number"
                min={1}
                className="w-24 bg-background font-mono text-sm"
                value={pool.workers}
                disabled={!settingsLoaded || savingWorkers}
                onChange={(event) =>
                  setWorkerPools((current) =>
                    current.map((item, itemIndex) =>
                      itemIndex === index ? { ...item, workers: Number(event.target.value) } : item,
                    ),
                  )
                }
              />
              <Button
                variant="ghost"
                size="icon-sm"
                className="text-muted-foreground hover:text-destructive"
                disabled={!settingsLoaded || savingWorkers}
                onClick={() => setWorkerPools((current) => current.filter((_, itemIndex) => itemIndex !== index))}
                aria-label={t("settings.delete")}
                title={t("settings.delete")}
              >
                <Trash2Icon className="size-4" />
              </Button>
            </div>
          );
        })}

        {workerPools.length > 0 ? (
          <div className="text-muted-foreground text-xs">{t("settings.workerTotal", { count: poolTotal })}</div>
        ) : null}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Input
          type="number"
          min={1}
          className="w-32 font-mono text-sm"
          placeholder="3"
          value={workers}
          disabled={!loaded || !settingsLoaded || savingWorkers || workerPools.length > 0}
          onChange={(e) => setWorkers(e.target.value)}
        />
        {workerPools.length > 0 ? (
          <span className="text-muted-foreground text-xs">{t("settings.poolConcurrencyHelp")}</span>
        ) : null}
        <Button onClick={saveWorkers} disabled={!loaded || !settingsLoaded || savingWorkers} className="ml-auto">
          {t("settings.save")}
        </Button>
      </div>

      {!settingsLoaded && loaded ? (
        <p className="text-destructive text-xs">{t("settings.workerConfigLockedHelp")}</p>
      ) : null}
    </SettingsSectionCard>
  );
}

export function PythonInterpreterCard({
  loaded,
  initialInterpreter,
  onSettingsUpdated,
}: {
  loaded: boolean;
  initialInterpreter: string;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [pyInterp, setPyInterp] = React.useState(initialInterpreter);
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    setPyInterp(initialInterpreter);
  }, [initialInterpreter]);

  const savePython = () => {
    setSaving(true);
    api
      .setSettings({ python_interpreter: pyInterp.trim() })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(t("settings.pythonSaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)))
      .finally(() => setSaving(false));
  };

  const detectPython = () => {
    setSaving(true);
    api
      .detectPython()
      .then((r) => setPyInterp(r.python_interpreter))
      .catch(() => undefined)
      .finally(() => setSaving(false));
  };

  return (
    <SettingsSectionCard
      icon={TerminalIcon}
      title={t("settings.python")}
      description={
        <>
          {t("settings.custom")}
          <b>script</b>
          {t("settings.pythonHelp")}
        </>
      }
    >
      <div className="flex flex-wrap items-center gap-2">
        <Input
          className="min-w-[200px] flex-1 font-mono text-sm"
          placeholder={t("settings.pythonPlaceholder")}
          value={pyInterp}
          disabled={!loaded || saving}
          onChange={(e) => setPyInterp(e.target.value)}
        />
        <Button variant="outline" onClick={detectPython} disabled={!loaded || saving}>
          {t("settings.detectAgain")}
        </Button>
        <Button onClick={savePython} disabled={!loaded || saving}>
          {t("settings.save")}
        </Button>
      </div>
    </SettingsSectionCard>
  );
}

export function WebSearchCard({
  loaded,
  settings,
  onSettingsUpdated,
}: {
  loaded: boolean;
  settings: {
    enabled: boolean;
    backend: string;
    braveKeySet: boolean;
    tavilyKeySet: boolean;
    deepSeekKeySet: boolean;
    proxy: string;
  };
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [webSearch, setWebSearch] = React.useState(settings.enabled);
  const [backend, setBackend] = React.useState(settings.backend);
  const [braveKeyInput, setBraveKeyInput] = React.useState("");
  const [tavilyKeyInput, setTavilyKeyInput] = React.useState("");
  const [deepSeekKeyInput, setDeepSeekKeyInput] = React.useState("");
  const [proxyInput, setProxyInput] = React.useState(settings.proxy);
  const [saving, setSaving] = React.useState(false);
  const [savingKey, setSavingKey] = React.useState(false);
  const [savingTavilyKey, setSavingTavilyKey] = React.useState(false);
  const [savingDeepSeekKey, setSavingDeepSeekKey] = React.useState(false);
  const [savingProxy, setSavingProxy] = React.useState(false);
  const [testing, setTesting] = React.useState(false);

  React.useEffect(() => {
    setWebSearch(settings.enabled);
    setBackend(settings.backend);
    setProxyInput(settings.proxy);
  }, [settings.enabled, settings.backend, settings.proxy]);

  const saveWebSearch = (patch: Partial<Settings>) => {
    setSaving(true);
    api
      .setSettings(patch)
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(t("settings.webSearchSaved"));
      })
      .catch((e) => {
        toast.error(t("settings.saveFailedPrefix") + localizedError(e, t));
        api
          .settings()
          .then(onSettingsUpdated)
          .catch(() => undefined);
      })
      .finally(() => setSaving(false));
  };

  const saveBraveKey = () => {
    setSavingKey(true);
    api
      .setSettings({ brave_search_api_key: braveKeyInput })
      .then((s) => {
        onSettingsUpdated(s);
        setBraveKeyInput("");
        toast.success(t("settings.braveKeySaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)))
      .finally(() => setSavingKey(false));
  };

  const saveTavilyKey = () => {
    setSavingTavilyKey(true);
    api
      .setSettings({ tavily_search_api_key: tavilyKeyInput })
      .then((s) => {
        onSettingsUpdated(s);
        setTavilyKeyInput("");
        toast.success(t("settings.tavilyKeySaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)))
      .finally(() => setSavingTavilyKey(false));
  };

  const saveDeepSeekKey = () => {
    setSavingDeepSeekKey(true);
    api
      .setSettings({ deepseek_search_api_key: deepSeekKeyInput })
      .then((s) => {
        onSettingsUpdated(s);
        setDeepSeekKeyInput("");
        toast.success(t("settings.deepSeekKeySaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailed", { message: localizedError(e, t) })))
      .finally(() => setSavingDeepSeekKey(false));
  };

  const saveProxy = () => {
    setSavingProxy(true);
    api
      .setSettings({ web_search_proxy: proxyInput.trim() })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(proxyInput.trim() ? t("settings.searchProxySaved") : t("settings.searchProxyCleared"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)))
      .finally(() => setSavingProxy(false));
  };

  const runTest = () => {
    setTesting(true);
    api
      .testWebSearch({
        web_search_backend: backend,
        web_search_proxy: proxyInput.trim(),
        brave_search_api_key: braveKeyInput,
        tavily_search_api_key: tavilyKeyInput,
        deepseek_search_api_key: deepSeekKeyInput,
      })
      .then((r) => {
        if (r.ok) toast.success(t("settings.searchTestSucceeded", { backend: r.backend, count: r.count }));
        else toast.error(t("settings.searchTestFailedPrefix") + (r.error || t("settings.unknownError")));
      })
      .catch((e) => toast.error(t("settings.searchTestFailedPrefix") + localizedError(e, t)))
      .finally(() => setTesting(false));
  };

  const braveNeedsKey = webSearch && backend === "brave-free" && !settings.braveKeySet;

  return (
    <SettingsSectionCard
      icon={SearchIcon}
      title={t("settings.webSearch")}
      badge={
        <Badge variant={webSearch ? "default" : "secondary"}>
          {webSearch ? t("settings.status.on") : t("settings.status.off")}
        </Badge>
      }
      description={
        <>
          {t("settings.webSearchOverview")}
          <br />
          {t("settings.searchProviderHelp")}
        </>
      }
      contentClassName="flex flex-col gap-4"
    >
      <SettingRow
        htmlFor="web-search"
        title={webSearch ? t("settings.searchOn") : t("settings.searchOff")}
        control={
          <Switch
            id="web-search"
            checked={webSearch}
            disabled={!loaded || saving}
            onCheckedChange={(v) => {
              setWebSearch(v);
              saveWebSearch({ web_search_enabled: v });
            }}
          />
        }
      />

      {webSearch ? (
        <div className="space-y-4 border-t pt-4">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <Label className="font-medium text-sm">{t("settings.searchProvider")}</Label>
            <Select
              value={backend}
              disabled={!loaded || saving}
              onValueChange={(v) => {
                setBackend(v);
                saveWebSearch({ web_search_backend: v });
              }}
            >
              <SelectTrigger className="w-56 shrink-0">
                <SelectValue placeholder={t("settings.chooseProvider")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="ddgs">{t("settings.duckDuckGo")}</SelectItem>
                <SelectItem value="brave-free">{t("settings.braveOption")}</SelectItem>
                <SelectItem value="tavily">{t("settings.tavilyOption")}</SelectItem>
                <SelectItem value="deepseek">{t("settings.deepSeekOption")}</SelectItem>
              </SelectContent>
            </Select>
          </div>

          {backend === "deepseek" ? (
            <div className="flex flex-col gap-2 rounded-lg border border-border/60 bg-muted/30 p-3">
              <div className="flex items-center justify-between gap-2">
                <p className="font-medium text-sm">{t("settings.deepSeekSearch")}</p>
                {settings.deepSeekKeySet ? (
                  <Badge variant="outline" className="border-emerald-500/40 text-[11px] text-emerald-600">
                    {t("settings.keyConfigured")}
                  </Badge>
                ) : null}
              </div>
              <p className="text-muted-foreground text-xs leading-relaxed">{t("settings.deepSeekHelp")}</p>
              <p className="text-muted-foreground text-xs leading-relaxed">{t("settings.deepSeekNetworkHelp")}</p>
              <div className="flex items-center gap-2">
                <Input
                  type="password"
                  autoComplete="off"
                  placeholder={
                    settings.deepSeekKeySet ? t("settings.keyConfiguredPlaceholder") : "DeepSeek Search API Key"
                  }
                  value={deepSeekKeyInput}
                  disabled={!loaded || savingDeepSeekKey}
                  onChange={(e) => setDeepSeekKeyInput(e.target.value)}
                />
                <Button
                  type="button"
                  onClick={saveDeepSeekKey}
                  disabled={!loaded || savingDeepSeekKey || deepSeekKeyInput.trim() === ""}
                >
                  {t("settings.save")}
                </Button>
              </div>
            </div>
          ) : null}

          {backend === "brave-free" ? (
            <div className="flex flex-col gap-2 rounded-lg border border-border/60 bg-muted/30 p-3">
              <Label htmlFor="brave-key" className="font-medium text-sm">
                Brave Search API Key
                {settings.braveKeySet ? (
                  <span className="ml-2 font-normal text-emerald-500 text-xs">{t("settings.configured")}</span>
                ) : null}
              </Label>
              <div className="flex items-center gap-2">
                <Input
                  id="brave-key"
                  type="password"
                  autoComplete="off"
                  placeholder={
                    settings.braveKeySet ? t("settings.keyConfiguredPlaceholder") : t("settings.braveKeyPlaceholder")
                  }
                  value={braveKeyInput}
                  disabled={!loaded || savingKey}
                  onChange={(e) => setBraveKeyInput(e.target.value)}
                />
                <Button
                  type="button"
                  onClick={saveBraveKey}
                  disabled={!loaded || savingKey || braveKeyInput.trim() === ""}
                >
                  {t("settings.save")}
                </Button>
              </div>
              {braveNeedsKey ? <p className="text-amber-500 text-xs">{t("settings.braveMissingKey")}</p> : null}
              <p className="text-muted-foreground text-xs">{t("settings.braveQuota")}</p>
            </div>
          ) : null}

          {backend === "tavily" ? (
            <div className="flex flex-col gap-2 rounded-lg border border-border/60 bg-muted/30 p-3">
              <Label htmlFor="tavily-key" className="font-medium text-sm">
                Tavily Search API Key
                {settings.tavilyKeySet ? (
                  <span className="ml-2 font-normal text-emerald-500 text-xs">{t("settings.configured")}</span>
                ) : null}
              </Label>
              <div className="flex items-center gap-2">
                <Input
                  id="tavily-key"
                  type="password"
                  autoComplete="off"
                  placeholder={
                    settings.tavilyKeySet ? t("settings.keyConfiguredPlaceholder") : t("settings.tavilyKeyPlaceholder")
                  }
                  value={tavilyKeyInput}
                  disabled={!loaded || savingTavilyKey}
                  onChange={(e) => setTavilyKeyInput(e.target.value)}
                />
                <Button
                  type="button"
                  onClick={saveTavilyKey}
                  disabled={!loaded || savingTavilyKey || tavilyKeyInput.trim() === ""}
                >
                  {t("settings.save")}
                </Button>
              </div>
              {!settings.tavilyKeySet ? (
                <p className="text-amber-500 text-xs">{t("settings.tavilyMissingKey")}</p>
              ) : null}
              <p className="text-muted-foreground text-xs">{t("settings.tavilySignup")}</p>
            </div>
          ) : null}

          <div className="flex flex-col gap-2">
            <Label htmlFor="ws-proxy" className="font-medium text-sm">
              {t("settings.outboundProxy")}
            </Label>
            <div className="flex items-center gap-2">
              <Input
                id="ws-proxy"
                autoComplete="off"
                placeholder={t("settings.proxyPlaceholder")}
                value={proxyInput}
                disabled={!loaded || savingProxy}
                onChange={(e) => setProxyInput(e.target.value)}
              />
              <Button type="button" onClick={saveProxy} disabled={!loaded || savingProxy}>
                {t("settings.save")}
              </Button>
            </div>
            <p className="text-muted-foreground text-xs">{t("settings.searchProxyHelp")}</p>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-4 border-t pt-4">
            <p className="text-muted-foreground text-xs">{t("settings.searchTestHelp")}</p>
            <Button
              type="button"
              variant="outline"
              onClick={runTest}
              disabled={!loaded || testing}
              className="shrink-0"
            >
              {testing ? t("settings.testing") : t("settings.testSearch")}
            </Button>
          </div>
        </div>
      ) : null}
    </SettingsSectionCard>
  );
}
