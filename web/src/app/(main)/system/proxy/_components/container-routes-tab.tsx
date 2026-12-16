"use client";

import * as React from "react";

import { PlusIcon, RefreshCwIcon, RouteIcon, SaveIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { ContainerRouteStatusItem, ProxyPoolEntry, ProxyRoutesState } from "@/lib/types";

export function ContainerRoutesTab({
  proxyPool,
  routesState,
  onRefresh,
}: {
  proxyPool: ProxyPoolEntry[];
  routesState: ProxyRoutesState | null;
  onRefresh: () => Promise<void>;
}) {
  const { isEn, locale, liveT } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);
  const formatProxyValue = (raw?: string) => {
    let clean = (raw ?? "").trim();
    const lower = clean.toLowerCase();
    if (lower.endsWith("(global)")) {
      clean = clean.slice(0, -"(global)".length).trimEnd();
    } else if (clean.endsWith("(全局)")) {
      clean = clean.slice(0, -"(全局)".length).trimEnd();
    }
    if (!clean || clean === "direct") return L("直连", "Direct");
    return clean;
  };
  const formatEffectiveProxy = (c: ContainerRouteStatusItem) => {
    const base = formatProxyValue(c.effective_proxy);
    if (!c.mode || c.mode === "inherit") {
      return `${base} (${L("全局", "Global")})`;
    }
    return base;
  };
  const formatScope = (scope: string) => {
    if (scope === "task") return L("任务", "Task");
    if (scope === "session") return L("对话", "Session");
    return scope;
  };
  const formatState = (state?: string) => {
    const normalized = (state ?? "").trim().toLowerCase();
    const labels: Record<string, string> = {
      running: L("运行中", "Running"),
      exited: L("已停止", "Stopped"),
      stopped: L("已停止", "Stopped"),
      created: L("已创建", "Created"),
      paused: L("已暂停", "Paused"),
      inactive: L("未运行", "Inactive"),
    };
    return labels[normalized] ?? (normalized ? (state ?? "") : L("未运行", "Inactive"));
  };

  const [udpPolicy, setUdpPolicy] = React.useState(routesState?.gateway.udp_policy ?? "block_on_proxy");
  const [dnsUpstream, setDnsUpstream] = React.useState(routesState?.gateway.dns_upstream ?? "");
  const [savingGW, setSavingGW] = React.useState(false);
  const [storeErrorTraffic, setStoreErrorTraffic] = React.useState(Boolean(routesState?.gateway.store_error_traffic));
  const [savingErrorToggle, setSavingErrorToggle] = React.useState(false);

  const [newScope, setNewScope] = React.useState<"task" | "session">("task");
  const [newOwnerID, setNewOwnerID] = React.useState("");
  const [newMode, setNewMode] = React.useState<"direct" | "pool" | "proxy">("proxy");
  const [newPoolID, setNewPoolID] = React.useState("__custom__");
  const [newProxyURL, setNewProxyURL] = React.useState("");
  const [newNote, setNewNote] = React.useState("");
  const [savingRoute, setSavingRoute] = React.useState(false);
  const [busyKey, setBusyKey] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (routesState) {
      setUdpPolicy(routesState.gateway.udp_policy || "block_on_proxy");
      setDnsUpstream(routesState.gateway.dns_upstream || "");
      setStoreErrorTraffic(Boolean(routesState.gateway.store_error_traffic));
    }
  }, [routesState]);

  const saveGatewaySettings = async () => {
    setSavingGW(true);
    try {
      await api.updateGatewaySettings({
        udp_policy: udpPolicy,
        dns_upstream: dnsUpstream.trim(),
        store_error_traffic: storeErrorTraffic,
      });
      await onRefresh();
      toast.success(L("透明网关策略已更新并热下发", "Transparent gateway policy updated"));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingGW(false);
    }
  };

  const toggleStoreErrorTraffic = async (checked: boolean) => {
    const prev = storeErrorTraffic;
    setStoreErrorTraffic(checked);
    setSavingErrorToggle(true);
    try {
      await api.updateGatewaySettings({ store_error_traffic: checked });
      await onRefresh();
      toast.success(
        checked
          ? L("已开启错误流量存储（连接失败/DNS 错误将落库）", "Error traffic storage enabled")
          : L("已关闭错误流量存储（仅存储正常、透传与拦截流量）", "Error traffic storage disabled (default)"),
      );
    } catch (e) {
      setStoreErrorTraffic(prev);
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingErrorToggle(false);
    }
  };

  const handleAddRoute = async (e: React.FormEvent) => {
    e.preventDefault();
    const owner = newOwnerID.trim();
    if (!owner) {
      toast.error(L("请填写任务 ID 或会话 ID", "Enter a task ID or session ID"));
      return;
    }
    setSavingRoute(true);
    try {
      await api.putProxyRoute(newScope, owner, {
        mode: newMode,
        proxy_pool_id: newMode === "proxy" && newPoolID !== "__custom__" ? newPoolID : undefined,
        proxy_url: newMode === "proxy" && newPoolID === "__custom__" ? newProxyURL.trim() : undefined,
        note: newNote.trim(),
      });
      setNewOwnerID("");
      setNewProxyURL("");
      setNewNote("");
      await onRefresh();
      toast.success(L("容器出口路由已生效", "Container egress route saved"));
    } catch (err) {
      toast.error(localizedError(err, liveT));
    } finally {
      setSavingRoute(false);
    }
  };

  const quickUpdateRow = async (item: ContainerRouteStatusItem, selection: string) => {
    const key = `${item.scope}:${item.owner_id}`;
    setBusyKey(key);
    try {
      if (selection === "__inherit__") {
        await api.deleteProxyRoute(item.scope, item.owner_id);
      } else if (selection === "__direct__") {
        await api.putProxyRoute(item.scope, item.owner_id, { mode: "direct", note: item.note });
      } else if (selection === "__pool__") {
        await api.putProxyRoute(item.scope, item.owner_id, { mode: "pool", note: item.note });
      } else if (selection.startsWith("pool:")) {
        await api.putProxyRoute(item.scope, item.owner_id, {
          mode: "proxy",
          proxy_pool_id: selection.slice(5),
          note: item.note,
        });
      }
      await onRefresh();
      toast.success(L("已更新容器出口路由", "Container egress route updated"));
    } catch (e) {
      toast.error(localizedError(e, liveT));
    } finally {
      setBusyKey(null);
    }
  };

  const deleteRowRoute = async (item: ContainerRouteStatusItem) => {
    const key = `${item.scope}:${item.owner_id}`;
    setBusyKey(key);
    try {
      await api.deleteProxyRoute(item.scope, item.owner_id);
      await onRefresh();
      toast.success(L("已恢复继承全局代理", "Reverted to global proxy"));
    } catch (e) {
      toast.error(localizedError(e, liveT));
    } finally {
      setBusyKey(null);
    }
  };

  const gw = routesState?.gateway;
  const containers = routesState?.containers ?? [];

  return (
    <div className="min-w-0 space-y-4">
      {/* Transparent Gateway Status & Policy Card */}
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <RouteIcon className="size-4" />
              {L("全流量透明网关状态与策略", "Transparent Gateway Status & Policy")}
              <Badge
                variant={gw?.connected ? "default" : "secondary"}
                className={gw?.connected ? "bg-emerald-600 text-white hover:bg-emerald-600" : "text-muted-foreground"}
              >
                {(() => {
                  if (!gw?.connected) return L("未连接网关", "Gateway Offline");
                  return gw.embedded ? L("内置运行中", "Embedded Online") : L("网关在线", "Gateway Online");
                })()}
              </Badge>
            </CardTitle>
            <CardDescription className="mt-1">
              {L(
                "artex-gateway 通过网桥透明接管沙箱容器全部 TCP / DNS / UDP 出站流量，杜绝环境变量绕过，并统一应用出口黑名单与上游代理。",
                "artex-gateway transparently intercepts all sandbox TCP, DNS, and UDP egress at the bridge layer to prevent proxy-env bypass.",
              )}
            </CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => void onRefresh()}>
            <RefreshCwIcon className="mr-1.5 size-3.5" />
            {L("刷新", "Refresh")}
          </Button>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-4 md:grid-cols-2">
            <div className="space-y-1.5">
              <Label className="text-xs">{L("非 DNS UDP 出口策略", "Non-DNS UDP Policy")}</Label>
              <Select value={udpPolicy} onValueChange={setUdpPolicy}>
                <SelectTrigger className="h-9 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="block_on_proxy">
                    {L(
                      "启用代理时阻断 UDP（OPSEC 推荐，防真实 IP 泄露）",
                      "Block UDP when proxy active (OPSEC default)",
                    )}
                  </SelectItem>
                  <SelectItem value="block">{L("始终阻断非 DNS UDP", "Always block non-DNS UDP")}</SelectItem>
                  <SelectItem value="direct">
                    {L("允许 UDP 直连（仍受黑名单/SSRF 限制）", "Allow direct UDP (still filtered)")}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label className="text-xs">
                {L("上游 DNS 服务器（留空使用宿主机/8.8.8.8:53）", "Upstream DNS (empty = system / 8.8.8.8:53)")}
              </Label>
              <div className="flex gap-2">
                <Input
                  value={dnsUpstream}
                  onChange={(e) => setDnsUpstream(e.target.value)}
                  placeholder="8.8.8.8:53 / 1.1.1.1:53"
                  className="h-9 font-mono text-xs"
                />
                <Button
                  size="sm"
                  className="h-9 shrink-0"
                  disabled={savingGW}
                  onClick={() => void saveGatewaySettings()}
                >
                  <SaveIcon className="mr-1.5 size-3.5" />
                  {L("保存策略", "Save")}
                </Button>
              </div>
            </div>
          </div>
          <div className="flex items-center justify-between gap-4 rounded-md border bg-muted/20 px-3 py-2.5">
            <div className="min-w-0">
              <Label htmlFor="gateway-store-error-traffic" className="font-medium text-xs">
                {L(
                  "存储错误流量（TCP/UDP 连接失败、DNS 解析错误）",
                  "Store Error Traffic (failed TCP/UDP & DNS errors)",
                )}
              </Label>
              <p className="mt-0.5 text-muted-foreground text-xs">
                {L(
                  "默认关闭：放行、透传与黑名单拦截流量默认存储，端口扫描/超时等错误记录不落库。开启后可在「流量」页排查失败连接。",
                  "Off by default: allowed, passthrough, and blocked flows are stored, while connection/DNS errors are dropped. Enable to inspect failed connections on the Traffic page.",
                )}
              </p>
            </div>
            <Switch
              id="gateway-store-error-traffic"
              checked={storeErrorTraffic}
              disabled={savingErrorToggle || savingGW}
              onCheckedChange={(checked) => void toggleStoreErrorTraffic(checked)}
            />
          </div>
          {gw?.last_seen ? (
            <p className="font-mono text-muted-foreground text-xs">
              {L("网关标识：", "Gateway ID: ")}
              {gw.gateway_id || "artex-gateway"} · {L("最近心跳：", "Last heartbeat: ")}
              {new Date(gw.last_seen).toLocaleString(locale)}
            </p>
          ) : null}
        </CardContent>
      </Card>

      {/* Add Per-Container / Task Proxy Route Override */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">
            {L("按任务 / 容器覆盖出口代理", "Per-Task / Container Egress Override")}
          </CardTitle>
          <CardDescription>
            {L("默认继承全局出口代理（当前：", "Containers inherit the global egress proxy by default (current: ")}
            <span className="font-mono">{formatProxyValue(routesState?.global_proxy)}</span>
            {L(
              "）。可为特定任务或会话容器单独指定代理池节点、自定义代理或强制直连，HTTP / TCP / DNS 均实时生效。",
              "). Override any task or session container with a pool node, custom proxy, or direct egress.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <form onSubmit={handleAddRoute} className="grid gap-2 md:grid-cols-12">
            <div className="md:col-span-2">
              <Select value={newScope} onValueChange={(v) => setNewScope(v as "task" | "session")}>
                <SelectTrigger className="h-8 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="task">{L("任务 (task)", "Task")}</SelectItem>
                  <SelectItem value="session">{L("对话 (session)", "Session")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="md:col-span-2">
              <Input
                value={newOwnerID}
                onChange={(e) => setNewOwnerID(e.target.value)}
                placeholder={newScope === "task" ? L("任务 ID，如 42", "Task ID, e.g. 42") : L("会话 ID", "Session ID")}
                className="h-8 font-mono text-xs"
              />
            </div>
            <div className="md:col-span-2">
              <Select value={newMode} onValueChange={(v) => setNewMode(v as "direct" | "pool" | "proxy")}>
                <SelectTrigger className="h-8 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="proxy">{L("指定代理", "Use proxy")}</SelectItem>
                  <SelectItem value="pool">{L("代理池（自动轮换）", "Proxy pool (auto-rotate)")}</SelectItem>
                  <SelectItem value="direct">{L("强制直连", "Force direct")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            {newMode === "proxy" ? (
              <div className="md:col-span-3">
                <Select value={newPoolID} onValueChange={setNewPoolID}>
                  <SelectTrigger className="h-8 text-xs">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__custom__">{L("手动输入代理 URL", "Custom proxy URL")}</SelectItem>
                    {proxyPool.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.name || p.url}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
            {newMode === "proxy" && newPoolID === "__custom__" ? (
              <div className="md:col-span-3">
                <Input
                  value={newProxyURL}
                  onChange={(e) => setNewProxyURL(e.target.value)}
                  placeholder="socks5://127.0.0.1:1080"
                  className="h-8 font-mono text-xs"
                />
              </div>
            ) : (
              <div className={newMode === "proxy" ? "md:col-span-3" : "md:col-span-6"}>
                <Input
                  value={newNote}
                  onChange={(e) => setNewNote(e.target.value)}
                  placeholder={L("备注（可选）", "Note (optional)")}
                  className="h-8 text-xs"
                />
              </div>
            )}
            <div className="flex justify-end md:col-span-12">
              <Button type="submit" size="sm" className="h-8" disabled={savingRoute}>
                <PlusIcon className="mr-1.5 size-3.5" />
                {L("应用覆盖规则", "Save Override")}
              </Button>
            </div>
          </form>

          {/* Active Containers & Persisted Route Rules Table */}
          <div className="w-full min-w-0 overflow-x-auto rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{L("归属", "Owner")}</TableHead>
                  <TableHead>{L("容器 / IP", "Container / IP")}</TableHead>
                  <TableHead>{L("状态", "State")}</TableHead>
                  <TableHead>{L("当前生效出口", "Effective Egress")}</TableHead>
                  <TableHead className="w-[220px]">{L("快捷切换", "Quick Override")}</TableHead>
                  <TableHead className="w-[70px] text-right">{L("操作", "Action")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {containers.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="py-10 text-center text-muted-foreground text-sm">
                      {L(
                        "暂无运行中的沙箱容器或自定义路由规则",
                        "No active sandbox containers or custom egress route overrides",
                      )}
                    </TableCell>
                  </TableRow>
                ) : (
                  containers.map((c) => {
                    const key = `${c.scope}:${c.owner_id}`;
                    let currentVal = "__custom__";
                    if (c.mode === "inherit") {
                      currentVal = "__inherit__";
                    } else if (c.mode === "direct") {
                      currentVal = "__direct__";
                    } else if (c.mode === "pool") {
                      currentVal = "__pool__";
                    } else if (c.proxy_pool_id) {
                      currentVal = `pool:${c.proxy_pool_id}`;
                    }
                    return (
                      <TableRow key={key}>
                        <TableCell className="font-mono text-xs">
                          <Badge variant={c.scope === "task" ? "secondary" : "outline"} className="mr-1.5">
                            {formatScope(c.scope)}
                          </Badge>
                          {c.owner_id}
                        </TableCell>
                        <TableCell className="font-mono text-muted-foreground text-xs">
                          <div>{c.container_name || "—"}</div>
                          {c.ip ? <div className="text-[11px]">{c.ip}</div> : null}
                        </TableCell>
                        <TableCell>
                          <Badge variant="outline" className="font-mono text-[11px]">
                            {formatState(c.state)}
                          </Badge>
                        </TableCell>
                        <TableCell className="max-w-[260px] truncate font-mono text-xs" title={formatEffectiveProxy(c)}>
                          {formatEffectiveProxy(c)}
                        </TableCell>
                        <TableCell>
                          <Select
                            value={currentVal}
                            disabled={busyKey === key}
                            onValueChange={(val) => {
                              if (val !== "__custom__") {
                                void quickUpdateRow(c, val);
                              }
                            }}
                          >
                            <SelectTrigger className="h-8 text-xs">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="__inherit__">{L("继承全局代理", "Inherit global")}</SelectItem>
                              <SelectItem value="__direct__">{L("强制直连", "Force direct")}</SelectItem>
                              <SelectItem value="__pool__">{L("代理池（自动轮换）", "Proxy pool (auto-rotate)")}</SelectItem>
                              {currentVal === "__custom__" ? (
                                <SelectItem value="__custom__">{L("自定义代理 URL", "Custom proxy URL")}</SelectItem>
                              ) : null}
                              {proxyPool.map((p) => (
                                <SelectItem key={p.id} value={`pool:${p.id}`}>
                                  {L("节点：", "Node: ")}
                                  {p.name || p.url}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </TableCell>
                        <TableCell className="text-right">
                          {c.mode !== "inherit" ? (
                            <Button
                              size="icon"
                              variant="ghost"
                              className="size-7 text-muted-foreground hover:text-destructive"
                              disabled={busyKey === key}
                              title={L("恢复继承全局", "Revert to global")}
                              onClick={() => void deleteRowRoute(c)}
                            >
                              <Trash2Icon className="size-3.5" />
                            </Button>
                          ) : null}
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
