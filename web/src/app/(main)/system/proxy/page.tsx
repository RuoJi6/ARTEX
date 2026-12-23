"use client";

import * as React from "react";

import Link from "next/link";

import {
  CheckCircle2Icon,
  ExternalLinkIcon,
  PlusIcon,
  RadioTowerIcon,
  RefreshCwIcon,
  RouteIcon,
  ShieldAlertIcon,
  ShieldBanIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type {
  ClashSubscriptionState,
  EgressBlacklistRule,
  EgressBlacklistState,
  EgressReport,
  ProxyPoolEntry,
  ProxyRoutesState,
  Settings,
} from "@/lib/types";

import { useEgressIp } from "../../_components/egress-ip-banner";
import { ClashSubscriptionPanel } from "./_components/clash-subscription-panel";
import { ContainerRoutesTab } from "./_components/container-routes-tab";
export default function ProxyEgressPage() {
  const { t, isEn, locale } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);

  const [loaded, setLoaded] = React.useState(false);
  const [refreshing, setRefreshing] = React.useState(false);

  // Global proxy + pool state
  const [globalProxyInput, setGlobalProxyInput] = React.useState("");
  const [savingGlobalProxy, setSavingGlobalProxy] = React.useState(false);
  const [proxyPool, setProxyPool] = React.useState<ProxyPoolEntry[]>([]);
  const [proxyPoolActiveId, setProxyPoolActiveId] = React.useState("");
  const [proxyPoolText, setProxyPoolText] = React.useState("");
  const [proxyPoolTimed, setProxyPoolTimed] = React.useState(false);
  const [proxyPoolInterval, setProxyPoolInterval] = React.useState("30");
  const [proxyPoolFailure, setProxyPoolFailure] = React.useState(false);
  const [proxyPoolStrategy, setProxyPoolStrategy] = React.useState<"sequential" | "random">("sequential");
  const [proxyPoolThreshold, setProxyPoolThreshold] = React.useState("3");
  const [proxyPoolCooldown, setProxyPoolCooldown] = React.useState("60");
  const [proxyPoolHealthInterval, setProxyPoolHealthInterval] = React.useState("30");
  const [proxyPoolLogs, setProxyPoolLogs] = React.useState<
    Array<{ at: string; from: string; to: string; reason: string }>
  >([]);
  const [proxyReconnectMax, setProxyReconnectMax] = React.useState("3");
  const [proxyReconnectInterval, setProxyReconnectInterval] = React.useState("10");
  const [egressProbeUrl, setEgressProbeUrl] = React.useState("");
  const [savingEgressProbeUrl, setSavingEgressProbeUrl] = React.useState(false);
  const [savingEgressVisibility, setSavingEgressVisibility] = React.useState(false);
  const [egressTesting, setEgressTesting] = React.useState(false);
  const [egressReport, setEgressReport] = React.useState<EgressReport | null>(null);
  const egressSeq = React.useRef(0);
  const clearEgressReport = () => {
    egressSeq.current += 1;
    setEgressTesting(false);
    setEgressReport(null);
  };

  const {
    enabled: showEgressIp,
    isLoading: egressProbeLoading,
    setEnabled: setShowEgressIp,
    probeEgress,
  } = useEgressIp();

  // Egress blacklist state
  const [blacklist, setBlacklist] = React.useState<EgressBlacklistState>({
    rules: [],
    synced_rules: [],
    sync_asset_intercept: false,
    events: [],
  });
  const [savingSync, setSavingSync] = React.useState(false);
  const [newKind, setNewKind] = React.useState<"domain" | "suffix" | "ip" | "cidr">("domain");
  const [newPattern, setNewPattern] = React.useState("");
  const [newPort, setNewPort] = React.useState("");
  const [newNote, setNewNote] = React.useState("");
  const [addingRule, setAddingRule] = React.useState(false);
  const [routesState, setRoutesState] = React.useState<ProxyRoutesState | null>(null);
  const [savingStoreErrorTraffic, setSavingStoreErrorTraffic] = React.useState(false);
  const [webFetchDirectFallback, setWebFetchDirectFallback] = React.useState(false);
  const [savingWebFetchFallback, setSavingWebFetchFallback] = React.useState(false);
  const [clashState, setClashState] = React.useState<ClashSubscriptionState | null>(null);

  const applySettings = React.useCallback((s: Settings) => {
    setGlobalProxyInput(s.global_proxy ?? "");
    setProxyPool(s.proxy_pool ?? []);
    setProxyPoolActiveId(s.proxy_pool_active_id ?? "");
    setProxyPoolTimed(Boolean(s.proxy_rotate_timed_enabled));
    setProxyPoolInterval(String(s.proxy_rotate_interval_seconds ?? 30));
    setProxyPoolFailure(Boolean(s.proxy_rotate_on_failure));
    setProxyPoolStrategy(s.proxy_rotate_strategy === "random" ? "random" : "sequential");
    setProxyPoolThreshold(String(s.proxy_health_fail_threshold ?? 3));
    setProxyPoolCooldown(String(s.proxy_health_cooldown_seconds ?? 60));
    setProxyPoolHealthInterval(String(s.proxy_health_check_interval_seconds ?? 30));
    setProxyPoolLogs(s.proxy_pool_switch_log ?? []);
    setProxyReconnectMax(String(s.proxy_reconnect_max_attempts ?? 3));
    setProxyReconnectInterval(String(s.proxy_reconnect_interval_seconds ?? 10));
    setEgressProbeUrl(s.egress_probe_url ?? "");
    setWebFetchDirectFallback(Boolean(s.webfetch_direct_fallback));
    setLoaded(true);
  }, []);

  const loadAll = React.useCallback(async () => {
    setRefreshing(true);
    try {
      const [s, bl, rt, cs] = await Promise.all([
        api.settings(),
        api.egressBlacklist(),
        api.proxyRoutes().catch(() => null),
        // 订阅状态加载失败不应阻塞整页——代理池等其余功能仍要可用。
        api.clashSubscription().catch(() => null),
      ]);
      applySettings(s);
      setBlacklist(bl);
      if (rt) setRoutesState(rt);
      if (cs) setClashState(cs);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setRefreshing(false);
    }
  }, [applySettings]);

  const refreshRoutes = React.useCallback(async () => {
    const rt = await api.proxyRoutes();
    setRoutesState(rt);
  }, []);

  const toggleWebFetchDirectFallback = async (checked: boolean) => {
    setSavingWebFetchFallback(true);
    try {
      const settings = await api.setSettings({ webfetch_direct_fallback: checked });
      setWebFetchDirectFallback(Boolean(settings.webfetch_direct_fallback));
      toast.success(
        checked
          ? L("已开启 WebFetch 代理失败直连回退", "WebFetch direct fallback enabled")
          : L("已关闭 WebFetch 代理失败直连回退（严格走代理）", "WebFetch direct fallback disabled (strict proxy)"),
      );
    } catch (e) {
      toast.error(localizedError(e, t));
    } finally {
      setSavingWebFetchFallback(false);
    }
  };

  const toggleStoreErrorTraffic = async (checked: boolean) => {
    const prev = Boolean(routesState?.gateway.store_error_traffic);
    setSavingStoreErrorTraffic(true);
    setRoutesState((current) =>
      current ? { ...current, gateway: { ...current.gateway, store_error_traffic: checked } } : current,
    );
    try {
      await api.updateGatewaySettings({ store_error_traffic: checked });
      await refreshRoutes().catch(() => undefined);
      toast.success(
        checked
          ? L("已开启错误流量存储（连接失败/DNS 错误将落库）", "Error traffic storage enabled")
          : L("已关闭错误流量存储（仅存储正常、透传与拦截流量）", "Error traffic storage disabled (default)"),
      );
    } catch (e) {
      setRoutesState((current) =>
        current ? { ...current, gateway: { ...current.gateway, store_error_traffic: prev } } : current,
      );
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingStoreErrorTraffic(false);
    }
  };

  React.useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const refreshProxyPool = () =>
    api.proxyPool().then((r) => {
      setProxyPool(r.entries);
      setProxyPoolActiveId(r.active_id);
      setProxyPoolLogs(r.switch_log);
    });

  const refreshBlacklist = async () => {
    try {
      const bl = await api.egressBlacklist();
      setBlacklist(bl);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    }
  };

  // --- Proxy & Pool Actions ---
  const saveGlobalProxy = () => {
    if (proxyPool.length > 0) {
      toast.info(t("settings.poolOverridesProxy"));
      return;
    }
    setSavingGlobalProxy(true);
    api
      .setSettings({ global_proxy: globalProxyInput.trim() })
      .then((s) => {
        applySettings(s);
        clearEgressReport();
        if (showEgressIp) void probeEgress().catch(() => undefined);
        toast.success(globalProxyInput.trim() ? t("settings.globalProxySaved") : t("settings.globalProxyCleared"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)))
      .finally(() => setSavingGlobalProxy(false));
  };

  const testEgress = () => {
    const seq = ++egressSeq.current;
    setEgressTesting(true);
    setEgressReport(null);
    api
      .testEgressProxy({
        global_proxy: globalProxyInput.trim(),
        resume: true,
        probe_url: egressProbeUrl.trim(),
      })
      .then((rep) => {
        if (seq !== egressSeq.current) return;
        setEgressReport(rep);
        if (rep.ok) {
          const hit =
            rep.checks.find((c) => c.key === "global" && !c.skipped && c.result.ok) ??
            rep.checks.find((c) => !c.skipped && c.result.ok);
          toast.success(
            hit?.result.exit_ip ? t("settings.egressResult", { ip: hit.result.exit_ip }) : t("settings.probeSucceeded"),
          );
        } else {
          toast.error(t("settings.egressFailed"));
        }
      })
      .catch((e) => {
        if (seq === egressSeq.current) toast.error(t("settings.probeFailedPrefix") + localizedError(e, t));
      })
      .finally(() => {
        if (seq === egressSeq.current) setEgressTesting(false);
      });
  };

  const saveProxyReconnect = () => {
    api
      .setSettings({
        proxy_reconnect_max_attempts: Number(proxyReconnectMax),
        proxy_reconnect_interval_seconds: Number(proxyReconnectInterval),
      })
      .then((s) => {
        applySettings(s);
        toast.success(t("settings.reconnectSaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)));
  };

  const toggleEgressVisibility = async (checked: boolean) => {
    setSavingEgressVisibility(true);
    try {
      await setShowEgressIp(checked);
      toast.success(checked ? t("settings.egressShown") : t("settings.egressHidden"));
    } catch (e) {
      toast.error(t("settings.egressVisibilityFailed") + localizedError(e, t));
    } finally {
      setSavingEgressVisibility(false);
    }
  };

  const saveEgressProbeUrl = async () => {
    setSavingEgressProbeUrl(true);
    try {
      const settings = await api.setSettings({ egress_probe_url: egressProbeUrl.trim() });
      setEgressProbeUrl(settings.egress_probe_url ?? "");
      clearEgressReport();
      toast.success(settings.egress_probe_url ? t("settings.probeServiceSaved") : t("settings.probeServiceReset"));
      if (showEgressIp) void probeEgress().catch(() => undefined);
    } catch (e) {
      toast.error(t("settings.probeServiceSaveFailed", { message: localizedError(e, t) }));
    } finally {
      setSavingEgressProbeUrl(false);
    }
  };

  const importProxyPool = () => {
    api
      .importProxyPool({ text: proxyPoolText })
      .then((r) => {
        setProxyPool(r.entries);
        setProxyPoolActiveId(r.active_id);
        setProxyPoolLogs(r.switch_log);
        setProxyPoolText("");
        if (r.errors.length) {
          toast.error(
            r.errors.map((e) => t("settings.importLineError", { line: e.line, message: e.error })).join("；"),
          );
        } else {
          toast.success(t("settings.proxyPoolImported"));
        }
      })
      .catch((e) => toast.error(t("settings.importFailedPrefix") + localizedError(e, t)));
  };

  const saveProxyPoolStrategy = () => {
    const interval = Number(proxyPoolInterval);
    if (!Number.isFinite(interval) || !Number.isInteger(interval) || interval < 3) {
      toast.error(t("settings.invalidRotationInterval"));
      return;
    }
    api
      .setSettings({
        proxy_rotate_timed_enabled: proxyPoolTimed,
        proxy_rotate_interval_seconds: Number(proxyPoolInterval),
        proxy_rotate_on_failure: proxyPoolFailure,
        proxy_rotate_strategy: proxyPoolStrategy,
        proxy_health_fail_threshold: Number(proxyPoolThreshold),
        proxy_health_cooldown_seconds: Number(proxyPoolCooldown),
        proxy_health_check_interval_seconds: Number(proxyPoolHealthInterval),
      })
      .then((s) => {
        applySettings(s);
        toast.success(t("settings.rotationSaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailedPrefix") + localizedError(e, t)));
  };

  const testAllProxyPool = () =>
    api
      .testAllProxyPool()
      .then((r) => {
        setProxyPool(r.entries);
        setProxyPoolActiveId(r.active_id);
        setProxyPoolLogs(r.switch_log);
        toast.success(t("settings.allProxiesTested"));
      })
      .catch((e) => toast.error(t("settings.probeFailedPrefix") + localizedError(e, t)));

  const testOneProxyPool = (id: string) =>
    api
      .testProxyPoolEntry(id)
      .then(() => refreshProxyPool())
      .catch((e) => toast.error(t("settings.probeFailedPrefix") + localizedError(e, t)));

  const activateProxyEntry = (id: string) =>
    api
      .activateProxyPool(id)
      .then(() => refreshProxyPool())
      .then(() => {
        toast.success(L("已切换当前出口代理", "Switched active egress proxy"));
      })
      .catch((e) => toast.error(t("settings.updateFailedPrefix") + localizedError(e, t)));
  const toggleProxyPoolEntry = (entry: ProxyPoolEntry) =>
    api
      .updateProxyPool(entry.id, { enabled: !entry.enabled })
      .then(() => refreshProxyPool())
      .catch((e) => toast.error(t("settings.updateFailedPrefix") + localizedError(e, t)));

  const deleteProxyPoolEntry = (id: string) =>
    api
      .deleteProxyPool(id)
      .then(() => refreshProxyPool())
      .catch((e) => toast.error(t("settings.deleteFailedPrefix") + localizedError(e, t)));

  // --- Egress Blacklist Actions ---
  const toggleSyncAssetIntercept = async (checked: boolean) => {
    setSavingSync(true);
    try {
      const next = await api.updateEgressBlacklistSettings(checked);
      setBlacklist(next);
      toast.success(
        checked
          ? L("已开启资产拦截规则同步到网络出口层", "Synced asset intercept rules to network egress")
          : L("已关闭资产拦截联动", "Disabled asset intercept sync"),
      );
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingSync(false);
    }
  };

  const handleAddRule = async (e: React.FormEvent) => {
    e.preventDefault();
    const pat = newPattern.trim();
    if (!pat) return;
    const portNum = newPort.trim() ? Number(newPort.trim()) : 0;
    if (!Number.isInteger(portNum) || portNum < 0 || portNum > 65535) {
      toast.error(L("端口必须是 0–65535 之间的整数", "Port must be an integer between 0 and 65535"));
      return;
    }
    setAddingRule(true);
    try {
      await api.createEgressBlacklistRule({
        enabled: true,
        kind: newKind,
        pattern: pat,
        port: portNum,
        note: newNote.trim(),
      });
      setNewPattern("");
      setNewPort("");
      setNewNote("");
      await refreshBlacklist();
      toast.success(L("出口黑名单规则已添加并即时生效", "Egress blacklist rule added and active"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setAddingRule(false);
    }
  };

  const toggleRule = async (rule: EgressBlacklistRule) => {
    try {
      await api.updateEgressBlacklistRule(rule.id, { enabled: !rule.enabled });
      await refreshBlacklist();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  };

  const deleteRule = async (id: string) => {
    try {
      await api.deleteEgressBlacklistRule(id);
      await refreshBlacklist();
      toast.success(L("规则已删除", "Rule deleted"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  };

  const clearEvents = async () => {
    try {
      await api.clearEgressBlockEvents();
      await refreshBlacklist();
      toast.success(L("已清空拦截记录", "Block events cleared"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  };

  const activeProxyEntry = proxyPool.find((p) => p.id === proxyPoolActiveId);
  const activeProxyLabel = activeProxyEntry
    ? activeProxyEntry.name || activeProxyEntry.url
    : globalProxyInput.trim() || L("直连", "Direct");

  const enabledCustomCount = blacklist.rules.filter((r) => r.enabled).length;
  const activeSyncedCount = blacklist.sync_asset_intercept ? blacklist.synced_rules.length : 0;

  const kindLabel = (kind: string) => {
    if (kind === "domain") return L("精确域名", "Domain");
    if (kind === "suffix") return L("泛域名/后缀", "Suffix");
    if (kind === "ip") return L("精确 IP", "IP");
    if (kind === "cidr") return L("CIDR 网段", "CIDR");
    return kind;
  };

  const sourceBadge = (source?: string) => {
    if (source === "ssrf_guard") return <Badge variant="destructive">{L("SSRF 防护", "SSRF Guard")}</Badge>;
    if (source === "asset_intercept") return <Badge variant="secondary">{L("资产拦截联动", "Asset Sync")}</Badge>;
    return <Badge variant="outline">{L("自定义黑名单", "Custom")}</Badge>;
  };

  return (
    <div className="flex w-full min-w-0 flex-1 flex-col gap-4 md:gap-6">
      {/* Header */}
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="flex items-center gap-2 font-semibold text-xl tracking-tight">
              <RadioTowerIcon className="size-5" />
              {L("代理与出口", "Proxy & Egress")}
            </h1>
            <Badge variant={activeProxyEntry || globalProxyInput.trim() ? "default" : "secondary"}>
              {L("当前出口：", "Egress: ")}
              {activeProxyLabel}
            </Badge>
            <Badge variant="outline">
              {L(
                `生效黑名单 ${enabledCustomCount + activeSyncedCount} 条`,
                `${enabledCustomCount + activeSyncedCount} active block rule(s)`,
              )}
            </Badge>
          </div>
          <p className="text-muted-foreground text-sm">
            {L(
              "集中管理全局出口代理、代理池轮换与健康检查、网络出口层黑名单硬拦截以及拦截审计记录。",
              "Manage global egress proxy, proxy pool rotation and health checks, network-layer egress blacklist rules, and block audit events.",
            )}
          </p>
        </div>

        <Button size="sm" variant="outline" disabled={refreshing} onClick={() => void loadAll()}>
          <RefreshCwIcon className={`mr-1.5 size-3.5 ${refreshing ? "animate-spin" : ""}`} />
          {L("刷新", "Refresh")}
        </Button>
      </div>

      <Tabs
        defaultValue="pool"
        onValueChange={(value) => {
          if (value === "routes") {
            void refreshRoutes().catch(() => undefined);
          }
        }}
        className="w-full min-w-0 space-y-4"
      >
        <TabsList>
          <TabsTrigger value="pool" className="gap-1.5">
            <RadioTowerIcon className="size-3.5" />
            {L(`代理池与出口 (${proxyPool.length})`, `Proxy Pool (${proxyPool.length})`)}
          </TabsTrigger>
          <TabsTrigger value="blacklist" className="gap-1.5">
            <ShieldBanIcon className="size-3.5" />
            {L(
              `出口黑名单 (${enabledCustomCount + activeSyncedCount})`,
              `Egress Blacklist (${enabledCustomCount + activeSyncedCount})`,
            )}
          </TabsTrigger>
          <TabsTrigger value="events" className="gap-1.5">
            <ShieldAlertIcon className="size-3.5" />
            {L(`拦截记录 (${blacklist.events.length})`, `Block Events (${blacklist.events.length})`)}
          </TabsTrigger>
          <TabsTrigger value="routes" className="gap-1.5">
            <RouteIcon className="size-3.5" />
            {L(
              `容器路由与网关 (${routesState?.routes.length ?? 0})`,
              `Container Routes (${routesState?.routes.length ?? 0})`,
            )}
          </TabsTrigger>
        </TabsList>

        {/* Tab 1: Proxy Pool & Global Egress */}
        <TabsContent value="pool" className="min-w-0 space-y-4">
          <ClashSubscriptionPanel
            state={clashState}
            onChange={setClashState}
            onPoolChanged={() => void refreshProxyPool()}
            L={L}
            t={t}
          />
          <Card>
            <CardHeader>
              <CardTitle className="text-base">{t("settings.globalProxy")}</CardTitle>
              <CardDescription>{t("settings.globalProxyHelp")}</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-5">
              <section className="space-y-2">
                <Label htmlFor="global-proxy" className="font-normal text-muted-foreground text-sm">
                  {t("settings.proxyAddress")}
                </Label>
                <div className="flex flex-wrap items-center gap-2">
                  <Input
                    id="global-proxy"
                    className="min-w-0 flex-1"
                    autoComplete="off"
                    placeholder={t("settings.globalProxyPlaceholder")}
                    value={globalProxyInput}
                    disabled={!loaded || savingGlobalProxy}
                    onChange={(e) => {
                      setGlobalProxyInput(e.target.value);
                      clearEgressReport();
                    }}
                  />
                  <Button type="button" onClick={saveGlobalProxy} disabled={!loaded || savingGlobalProxy}>
                    {t("settings.save")}
                  </Button>
                  <Button type="button" variant="outline" onClick={testEgress} disabled={!loaded || egressTesting}>
                    {egressTesting ? t("settings.testing") : t("settings.testProxy")}
                  </Button>
                </div>
                <p className="text-muted-foreground text-xs">
                  {globalProxyInput.trim() ? t("settings.proxyConfigured") : t("settings.proxyUnconfigured")}
                </p>
                <details className="text-xs">
                  <summary className="cursor-pointer select-none text-muted-foreground">
                    {t("settings.howProxyWorks")}
                  </summary>
                  <p className="mt-2 max-w-4xl leading-relaxed text-muted-foreground">
                    {t("settings.howProxyWorksHelp")}
                  </p>
                </details>
              </section>

              <details className="text-xs">
                <summary className="cursor-pointer select-none text-muted-foreground">
                  {t("settings.reconnection")}
                </summary>
                <div className="mt-3 space-y-3 rounded-md border p-3 sm:p-4">
                  <p className="text-muted-foreground">{t("settings.reconnectionHelp")}</p>
                  <div className="grid grid-cols-1 items-end gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-reconnect-max">{t("settings.reconnectAttempts")}</Label>
                      <Input
                        id="proxy-reconnect-max"
                        type="number"
                        min={1}
                        value={proxyReconnectMax}
                        onChange={(e) => setProxyReconnectMax(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-reconnect-interval">{t("settings.reconnectInterval")}</Label>
                      <Input
                        id="proxy-reconnect-interval"
                        type="number"
                        min={1}
                        value={proxyReconnectInterval}
                        onChange={(e) => setProxyReconnectInterval(e.target.value)}
                      />
                    </div>
                    <Button type="button" variant="outline" className="w-full sm:w-auto" onClick={saveProxyReconnect}>
                      {t("settings.savePolicy")}
                    </Button>
                  </div>
                </div>
              </details>

              <div className="flex items-center justify-between gap-4 rounded-md border px-3 py-2">
                <div className="min-w-0">
                  <Label htmlFor="show-egress-ip" className="font-normal text-sm">
                    {t("settings.showEgress")}
                  </Label>
                  <p className="text-muted-foreground text-xs">{t("settings.showEgressHelp")}</p>
                </div>
                <Switch
                  id="show-egress-ip"
                  checked={showEgressIp}
                  disabled={!loaded || savingEgressVisibility || egressProbeLoading}
                  onCheckedChange={(checked) => void toggleEgressVisibility(checked)}
                />
              </div>

              <div className="flex items-center justify-between gap-4 rounded-md border px-3 py-2">
                <div className="min-w-0">
                  <Label htmlFor="proxy-store-error-traffic" className="font-normal text-sm">
                    {L("存储错误流量", "Store error traffic")}
                  </Label>
                  <p className="text-muted-foreground text-xs">
                    {L(
                      "默认关闭：仅存储放行、透传与拦截流量，不存储连接失败/超时及 DNS 解析错误；也可在「流量」页随时切换。",
                      "Off by default: stores allowed, passthrough, and blocked traffic while dropping connection/DNS errors. Also configurable on the Traffic page.",
                    )}
                  </p>
                </div>
                <Switch
                  id="proxy-store-error-traffic"
                  checked={Boolean(routesState?.gateway.store_error_traffic)}
                  disabled={!loaded || savingStoreErrorTraffic}
                  onCheckedChange={(checked) => void toggleStoreErrorTraffic(checked)}
                />
              </div>

              <div className="flex items-center justify-between gap-4 rounded-md border px-3 py-2">
                <div className="min-w-0">
                  <Label htmlFor="webfetch-direct-fallback" className="font-normal text-sm">
                    {t("settings.webFetchDirectFallback")}
                  </Label>
                  <p className="text-muted-foreground text-xs">{t("settings.webFetchDirectFallbackHelp")}</p>
                </div>
                <Switch
                  id="webfetch-direct-fallback"
                  checked={webFetchDirectFallback}
                  disabled={!loaded || savingWebFetchFallback}
                  onCheckedChange={(checked) => void toggleWebFetchDirectFallback(checked)}
                />
              </div>

              <details className="text-xs">
                <summary className="cursor-pointer select-none text-muted-foreground">
                  {t("settings.customProbe")}
                </summary>
                <div className="mt-2 flex flex-col gap-2">
                  <Label htmlFor="egress-probe-url">{t("settings.probeUrl")}</Label>
                  <div className="flex flex-col gap-2 sm:flex-row">
                    <Input
                      id="egress-probe-url"
                      autoComplete="off"
                      placeholder={t("settings.probePlaceholder")}
                      value={egressProbeUrl}
                      disabled={!loaded || savingEgressProbeUrl}
                      onChange={(e) => {
                        setEgressProbeUrl(e.target.value);
                        clearEgressReport();
                      }}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      disabled={!loaded || savingEgressProbeUrl}
                      onClick={() => void saveEgressProbeUrl()}
                    >
                      {savingEgressProbeUrl ? t("settings.saving") : t("settings.saveProbe")}
                    </Button>
                  </div>
                  <span className="leading-relaxed text-muted-foreground">{t("settings.probePersistenceHelp")}</span>
                  <span className="leading-relaxed text-muted-foreground">
                    {t("settings.probeResponseStart")}
                    <code>{'{"ip":"1.2.3.4"}'}</code>
                    {t("settings.probeResponseEnd")}
                  </span>
                </div>
              </details>

              {egressReport && (
                <div className="flex flex-col gap-1 rounded-md border bg-muted/30 p-3 text-xs">
                  {egressReport.checks.map((c) => {
                    const viaCapture = !!c.path && c.path !== egressReport.configured;
                    return (
                      <div key={c.key} className="flex flex-wrap items-center gap-x-2">
                        <span
                          className={
                            c.skipped ? "text-muted-foreground" : c.result.ok ? "text-emerald-600" : "text-destructive"
                          }
                        >
                          {c.skipped ? "—" : c.result.ok ? "✓" : "✗"}
                        </span>
                        <span className="w-56 shrink-0">
                          {t(`settings.egressCheck.${c.key}`, { defaultValue: c.label })}
                        </span>
                        {c.skipped ? (
                          <span className="text-muted-foreground">
                            {c.skip_code
                              ? t(`settings.egressSkip.${c.skip_code}`, { defaultValue: c.skip_reason })
                              : c.skip_reason}
                          </span>
                        ) : c.result.ok ? (
                          <span className="font-mono">
                            <span>{c.result.exit_ip}</span> · <span>{c.result.latency_ms}ms</span>
                            {c.result.via && c.result.via !== "direct" && !viaCapture && (
                              <span className="text-muted-foreground">
                                {" "}
                                {t("settings.viaPrefix")}
                                {c.result.via.toUpperCase()}
                              </span>
                            )}
                          </span>
                        ) : (
                          <span className="text-destructive">
                            {c.result.probes?.find((p) => p.error)?.error ?? c.result.error}
                          </span>
                        )}
                      </div>
                    );
                  })}
                  {(
                    egressReport.warning_details ??
                    egressReport.warnings?.map((message) => ({ code: "", message, params: {} }))
                  )?.map((notice) => (
                    <p key={notice.code || notice.message} className="text-amber-700">
                      ⚠{" "}
                      {notice.code
                        ? t(`settings.egressWarning.${notice.code}`, {
                            ...notice.params,
                            defaultValue: notice.message,
                          })
                        : notice.message}
                    </p>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <CardTitle className="text-base">
                    {t("settings.proxyPool")}{" "}
                    <span className="font-normal text-muted-foreground text-sm">({proxyPool.length})</span>
                  </CardTitle>
                  <CardDescription>
                    {t("settings.currentProxyPrefix")}
                    {proxyPool.find((entry) => entry.id === proxyPoolActiveId)?.name ??
                      (proxyPoolActiveId ? t("settings.selectedProxy") : t("settings.direct"))}
                  </CardDescription>
                </div>
                <Button type="button" variant="outline" size="sm" onClick={testAllProxyPool}>
                  {t("settings.testAll")}
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <details className="rounded-md border px-3 py-2 text-xs">
                <summary className="cursor-pointer select-none text-muted-foreground">
                  {t("settings.importProxies")}
                </summary>
                <Textarea
                  className="mt-3 font-mono"
                  rows={3}
                  placeholder={t("settings.importPlaceholder")}
                  value={proxyPoolText}
                  onChange={(e) => setProxyPoolText(e.target.value)}
                />
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <Button type="button" size="sm" onClick={importProxyPool} disabled={!proxyPoolText.trim()}>
                    {t("settings.import")}
                  </Button>
                  <span className="text-muted-foreground">{t("settings.proxyCredentialsHidden")}</span>
                </div>
              </details>

              <div className="space-y-2">
                {proxyPool.length === 0 ? (
                  <p className="rounded-md border border-dashed py-6 text-center text-muted-foreground text-xs">
                    {t("settings.emptyProxyPool")}
                  </p>
                ) : (
                  proxyPool.map((entry) => (
                    <div
                      key={entry.id}
                      className="grid gap-3 rounded-md border p-3 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center"
                    >
                      <div className="flex min-w-0 items-start gap-3">
                        <Switch
                          checked={entry.enabled}
                          onCheckedChange={() => toggleProxyPoolEntry(entry)}
                          aria-label={t("settings.enableProxy")}
                        />
                        <div className="grid min-w-0 flex-1 gap-x-5 gap-y-2 text-xs sm:grid-cols-2">
                          <div className="min-w-0">
                            <p className="text-muted-foreground">{t("settings.proxyAddress")}</p>
                            <p className="truncate font-mono" title={entry.url}>
                              {entry.name ? `${entry.name} · ` : ""}
                              {entry.url}
                            </p>
                          </div>
                          <div>
                            <p className="text-muted-foreground">{t("settings.testOutboundIp")}</p>
                            <p className="break-all font-mono">
                              {entry.egress_ip ||
                                (entry.last_error ? t("settings.probeFailed") : t("settings.notTested"))}
                            </p>
                          </div>
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                            <span
                              className={
                                entry.health === "healthy"
                                  ? "text-emerald-600"
                                  : entry.health === "disabled"
                                    ? "text-muted-foreground"
                                    : "text-amber-600"
                              }
                            >
                              {!entry.enabled
                                ? t("settings.disabled")
                                : entry.health === "healthy"
                                  ? t("settings.healthy")
                                  : entry.health === "unhealthy-cooling"
                                    ? t("settings.coolingDown")
                                    : t("settings.pendingCheck")}
                            </span>
                            {entry.id === proxyPoolActiveId && (
                              <Badge variant="default" className="h-4 px-1.5 text-[10px]">
                                {t("settings.activeProxy")}
                              </Badge>
                            )}
                            <span className="text-muted-foreground">
                              {t("settings.failureCount", { count: entry.consecutive_failures })}
                            </span>
                          </div>
                          <div className="text-muted-foreground">
                            {entry.latency_ms != null ? `${entry.latency_ms} ms` : t("settings.noLatency")}
                            {entry.last_checked_at &&
                              !entry.last_checked_at.startsWith("0001-") &&
                              ` · ${new Date(entry.last_checked_at).toLocaleTimeString(locale)}`}
                            {entry.last_error && <span className="text-destructive"> · {entry.last_error}</span>}
                          </div>
                        </div>
                      </div>
                      <div className="flex flex-wrap justify-end gap-1">
                        {entry.enabled && entry.id !== proxyPoolActiveId && (
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => void activateProxyEntry(entry.id)}
                          >
                            <CheckCircle2Icon className="mr-1 size-3.5" />
                            {L("切换", "Use")}
                          </Button>
                        )}
                        <Button type="button" variant="ghost" size="sm" onClick={() => testOneProxyPool(entry.id)}>
                          {t("settings.test")}
                        </Button>
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          className="text-destructive hover:text-destructive"
                          onClick={() => deleteProxyPoolEntry(entry.id)}
                        >
                          {t("settings.delete")}
                        </Button>
                      </div>
                    </div>
                  ))
                )}
              </div>

              <details className="rounded-md border px-3 py-2 text-xs">
                <summary className="cursor-pointer select-none text-muted-foreground">
                  {t("settings.rotationHealth")}
                </summary>
                <div className="mt-3 space-y-3">
                  <p className="text-muted-foreground">{t("settings.rotationHealthHelp")}</p>
                  <div className="flex flex-wrap items-center gap-x-8 gap-y-3 border-b pb-3">
                    <div className="flex items-center gap-3">
                      <Label htmlFor="proxy-pool-timed">{t("settings.timedRotation")}</Label>
                      <Switch id="proxy-pool-timed" checked={proxyPoolTimed} onCheckedChange={setProxyPoolTimed} />
                    </div>
                    <div className="flex items-center gap-3">
                      <Label htmlFor="proxy-pool-failure">{t("settings.failureRotation")}</Label>
                      <Switch
                        id="proxy-pool-failure"
                        checked={proxyPoolFailure}
                        onCheckedChange={setProxyPoolFailure}
                      />
                    </div>
                  </div>
                  <div className="grid max-w-2xl grid-cols-1 gap-x-5 gap-y-4 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-pool-strategy">{t("settings.rotationOrder")}</Label>
                      <Select
                        value={proxyPoolStrategy}
                        onValueChange={(v) => setProxyPoolStrategy(v as "sequential" | "random")}
                      >
                        <SelectTrigger id="proxy-pool-strategy" className="w-full">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="sequential">{t("settings.sequential")}</SelectItem>
                          <SelectItem value="random">{t("settings.random")}</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-pool-interval">{t("settings.rotationInterval")}</Label>
                      <Input
                        id="proxy-pool-interval"
                        type="number"
                        min={3}
                        value={proxyPoolInterval}
                        onChange={(e) => setProxyPoolInterval(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-pool-threshold">{t("settings.failureThreshold")}</Label>
                      <Input
                        id="proxy-pool-threshold"
                        type="number"
                        min={1}
                        value={proxyPoolThreshold}
                        onChange={(e) => setProxyPoolThreshold(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-pool-cooldown">{t("settings.cooldown")}</Label>
                      <Input
                        id="proxy-pool-cooldown"
                        type="number"
                        min={1}
                        value={proxyPoolCooldown}
                        onChange={(e) => setProxyPoolCooldown(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="proxy-pool-health-interval">{t("settings.healthInterval")}</Label>
                      <Input
                        id="proxy-pool-health-interval"
                        type="number"
                        min={1}
                        value={proxyPoolHealthInterval}
                        onChange={(e) => setProxyPoolHealthInterval(e.target.value)}
                      />
                    </div>
                  </div>
                  <div className="flex justify-end border-t pt-3">
                    <Button
                      type="button"
                      variant="outline"
                      className="w-full sm:w-auto"
                      onClick={saveProxyPoolStrategy}
                    >
                      {t("settings.saveRotation")}
                    </Button>
                  </div>
                </div>
              </details>

              {proxyPoolLogs.length > 0 && (
                <details className="text-xs">
                  <summary className="cursor-pointer select-none text-muted-foreground">
                    {t("settings.switchHistory", { count: proxyPoolLogs.length })}
                  </summary>
                  <div className="mt-2 space-y-1">
                    {proxyPoolLogs
                      .slice(-10)
                      .reverse()
                      .map((log) => (
                        <p key={`${log.at}-${log.to}`} className="text-muted-foreground">
                          {new Date(log.at).toLocaleTimeString(locale)} · {log.from || t("settings.direct")} →{" "}
                          {log.to || t("settings.direct")} · {log.reason}
                        </p>
                      ))}
                  </div>
                </details>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* Tab 2: Egress Blacklist */}
        <TabsContent value="blacklist" className="min-w-0 space-y-4">
          <Card>
            <CardContent className="flex flex-wrap items-center justify-between gap-4 pt-6">
              <div className="min-w-0 flex-1 space-y-1">
                <div className="flex items-center gap-2 font-medium text-sm">
                  <ShieldBanIcon className="size-4 text-primary" />
                  {L("联动全局「资产拦截」规则到网络出口层", "Sync Global Asset Intercept Rules to Network Egress")}
                </div>
                <p className="text-muted-foreground text-xs">
                  {L(
                    "开启后，全局「资产拦截」中启用的域名 / IP / CIDR 规则会自动下发到代理拨号层硬拦截，防止脚本拼接 URL、HTTP 302 跳转或浏览器点击外链绕过工具参数检查。",
                    "When enabled, active global Asset Intercept domain/IP/CIDR rules are enforced at the proxy dial boundary, stopping scripts, redirects, and browser navigations.",
                  )}
                </p>
              </div>
              <div className="flex items-center gap-3">
                <Button size="sm" variant="outline" asChild>
                  <Link href="/system/intercept/assets" className="gap-1">
                    {L(
                      `管理资产拦截 (${blacklist.synced_rules.length})`,
                      `Asset Rules (${blacklist.synced_rules.length})`,
                    )}
                    <ExternalLinkIcon className="size-3.5" />
                  </Link>
                </Button>
                <Switch
                  checked={blacklist.sync_asset_intercept}
                  disabled={savingSync}
                  onCheckedChange={(v) => void toggleSyncAssetIntercept(v)}
                />
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle className="text-base">{L("新增出口黑名单规则", "Add Egress Blacklist Rule")}</CardTitle>
              <CardDescription>
                {L(
                  "命中规则的 HTTP/HTTPS 流量在代理层直接返回 403 并中断建连（同时校验域名与 DNS 解析后的真实 IP，保存即热生效，本地和沙箱模式均适用）。",
                  "Matching destinations are rejected at the proxy with HTTP 403 before dialing (checked against hostname and resolved IPs; takes effect immediately).",
                )}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form onSubmit={(e) => void handleAddRule(e)} className="grid grid-cols-1 gap-3 md:grid-cols-12">
                <div className="space-y-1 md:col-span-2">
                  <Label className="text-xs">{L("匹配类型", "Type")}</Label>
                  <Select value={newKind} onValueChange={(v) => setNewKind(v as "domain" | "suffix" | "ip" | "cidr")}>
                    <SelectTrigger className="h-9 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="domain">{L("精确域名", "Exact Domain")}</SelectItem>
                      <SelectItem value="suffix">{L("泛域名/后缀", "Wildcard / Suffix")}</SelectItem>
                      <SelectItem value="ip">{L("精确 IP", "Exact IP")}</SelectItem>
                      <SelectItem value="cidr">{L("CIDR 网段", "CIDR Subnet")}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1 md:col-span-4">
                  <Label className="text-xs">{L("目标规则", "Pattern")}</Label>
                  <Input
                    value={newPattern}
                    onChange={(e) => setNewPattern(e.target.value)}
                    placeholder={
                      newKind === "suffix"
                        ? "*.gov.cn"
                        : newKind === "cidr"
                          ? "10.0.0.0/8"
                          : newKind === "ip"
                            ? "203.0.113.5"
                            : "admin.example.com"
                    }
                    className="h-9 font-mono text-xs"
                  />
                </div>
                <div className="space-y-1 md:col-span-2">
                  <Label className="text-xs">{L("端口（留空全部）", "Port (blank=all)")}</Label>
                  <Input
                    type="number"
                    min={0}
                    max={65535}
                    value={newPort}
                    onChange={(e) => setNewPort(e.target.value)}
                    placeholder="443"
                    className="h-9 font-mono text-xs"
                  />
                </div>
                <div className="space-y-1 md:col-span-2">
                  <Label className="text-xs">{L("备注", "Note")}</Label>
                  <Input
                    value={newNote}
                    onChange={(e) => setNewNote(e.target.value)}
                    placeholder={L("如：禁止访问生产库", "e.g. Prod boundary")}
                    className="h-9 text-xs"
                  />
                </div>
                <div className="flex items-end md:col-span-2">
                  <Button type="submit" size="sm" className="h-9 w-full" disabled={addingRule || !newPattern.trim()}>
                    <PlusIcon className="mr-1 size-3.5" />
                    {L("添加规则", "Add Rule")}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          <div className="w-full min-w-0 overflow-x-auto rounded-lg border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-16">{L("启用", "On")}</TableHead>
                  <TableHead>{L("类型", "Type")}</TableHead>
                  <TableHead>{L("匹配规则", "Pattern")}</TableHead>
                  <TableHead>{L("端口", "Port")}</TableHead>
                  <TableHead>{L("备注", "Note")}</TableHead>
                  <TableHead className="text-right">{L("操作", "Action")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {blacklist.rules.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="py-8 text-center text-muted-foreground text-sm">
                      {L("暂无自定义出口黑名单规则", "No custom egress blacklist rules yet")}
                    </TableCell>
                  </TableRow>
                ) : (
                  blacklist.rules.map((r) => (
                    <TableRow key={r.id}>
                      <TableCell>
                        <Switch checked={r.enabled} onCheckedChange={() => void toggleRule(r)} />
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">{kindLabel(r.kind)}</Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs">{r.pattern}</TableCell>
                      <TableCell className="font-mono text-muted-foreground text-xs">
                        {r.port ? r.port : L("全部", "All")}
                      </TableCell>
                      <TableCell className="max-w-[240px] truncate text-muted-foreground text-xs" title={r.note}>
                        {r.note || "-"}
                      </TableCell>
                      <TableCell className="text-right">
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          className="h-7 w-7 text-destructive hover:text-destructive"
                          onClick={() => void deleteRule(r.id)}
                          title={L("删除", "Delete")}
                        >
                          <Trash2Icon className="size-3.5" />
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>

          {blacklist.sync_asset_intercept && blacklist.synced_rules.length > 0 && (
            <details className="rounded-lg border bg-card px-4 py-3 text-xs">
              <summary className="cursor-pointer select-none font-medium text-muted-foreground">
                {L(
                  `已联动的全局资产拦截规则 (${blacklist.synced_rules.length} 条，只读预览)`,
                  `Synced Global Asset Intercept Rules (${blacklist.synced_rules.length}, read-only)`,
                )}
              </summary>
              <div className="mt-3 divide-y rounded-md border">
                {blacklist.synced_rules.map((r) => (
                  <div key={r.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                    <div className="flex items-center gap-2">
                      <Badge variant="secondary">{kindLabel(r.kind)}</Badge>
                      <span className="font-mono">{r.pattern}</span>
                    </div>
                    <span className="text-muted-foreground">{r.note || "-"}</span>
                  </div>
                ))}
              </div>
            </details>
          )}
        </TabsContent>

        {/* Tab 3: Block Audit Events */}
        <TabsContent value="events" className="min-w-0 space-y-3">
          <div className="flex items-center justify-between gap-2">
            <p className="text-muted-foreground text-xs">
              {L(
                "展示代理层近期拦截记录（包含内置 SSRF 防护、自定义出口黑名单与资产拦截联动，最多保留最近 200 条）。",
                "Recent proxy-layer block events (SSRF guard, custom egress blacklist, and synced asset intercept rules; up to 200 latest entries).",
              )}
            </p>
            <div className="flex items-center gap-2">
              <Button size="sm" variant="outline" onClick={() => void refreshBlacklist()}>
                <RefreshCwIcon className="mr-1.5 size-3.5" />
                {L("刷新", "Refresh")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={blacklist.events.length === 0}
                onClick={() => void clearEvents()}
              >
                <Trash2Icon className="mr-1.5 size-3.5" />
                {L("清空", "Clear")}
              </Button>
            </div>
          </div>

          <div className="w-full min-w-0 overflow-x-auto rounded-lg border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{L("时间", "Time")}</TableHead>
                  <TableHead>{L("拦截来源", "Source")}</TableHead>
                  <TableHead>{L("目标", "Destination")}</TableHead>
                  <TableHead>{L("来源 IP", "Client IP")}</TableHead>
                  <TableHead>{L("原因 / 命中规则", "Reason")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {blacklist.events.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={5} className="py-10 text-center text-muted-foreground text-sm">
                      {L("暂无出口拦截记录", "No blocked egress events recorded yet")}
                    </TableCell>
                  </TableRow>
                ) : (
                  blacklist.events.map((ev, idx) => (
                    <TableRow key={`${ev.at}-${ev.host}-${idx}`}>
                      <TableCell className="whitespace-nowrap font-mono text-muted-foreground text-xs">
                        {new Date(ev.at).toLocaleString(locale)}
                      </TableCell>
                      <TableCell>{sourceBadge(ev.source)}</TableCell>
                      <TableCell className="max-w-[260px] truncate font-mono text-xs" title={ev.url || ev.host}>
                        {ev.method ? `${ev.method} ` : ""}
                        {ev.host}
                        {ev.port ? `:${ev.port}` : ""}
                      </TableCell>
                      <TableCell className="font-mono text-muted-foreground text-xs">{ev.src_ip || "-"}</TableCell>
                      <TableCell className="max-w-[340px] truncate text-xs" title={ev.reason}>
                        {ev.reason}
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        </TabsContent>

        {/* Tab 4: Per-Container Proxy Routes & Transparent Gateway (#218 Phase 3/4) */}
        <TabsContent value="routes" className="min-w-0">
          <ContainerRoutesTab proxyPool={proxyPool} routesState={routesState} onRefresh={refreshRoutes} />
        </TabsContent>
      </Tabs>
    </div>
  );
}
