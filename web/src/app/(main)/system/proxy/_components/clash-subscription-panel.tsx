"use client";

import * as React from "react";

import { AlertTriangleIcon, CheckCircle2Icon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";
import type { TFunction } from "i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { localizedError } from "@/i18n/errors";
import { api } from "@/lib/api";
import type { ClashNodeView, ClashSubscriptionState } from "@/lib/types";

interface ClashSubscriptionPanelProps {
  /** 由父组件持有，保存/同步后回传最新状态，让标签页上的计数同步更新。 */
  state: ClashSubscriptionState | null;
  onChange: (next: ClashSubscriptionState) => void;
  /** 节点在代理池里的开关/删除需要父组件刷新代理池列表。 */
  onPoolChanged: () => void;
  /** 与页面其余部分一致的中英二选一文案函数。 */
  L: (zh: string, en: string) => string;
  /** i18n 的翻译函数，localizedError 需要它来本地化后端错误码。 */
  t: TFunction;
}

export function ClashSubscriptionPanel({ state, onChange, onPoolChanged, L, t }: ClashSubscriptionPanelProps) {
  const [urlInput, setUrlInput] = React.useState("");
  const [intervalInput, setIntervalInput] = React.useState("3600");
  const [enabled, setEnabled] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [syncing, setSyncing] = React.useState(false);
  const [syncError, setSyncError] = React.useState("");

  // 首次拿到后端状态时回填表单。之后不再覆盖——用户可能正在编辑。
  const hydrated = React.useRef(false);
  React.useEffect(() => {
    if (!state || hydrated.current) return;
    hydrated.current = true;
    setUrlInput(state.url || "");
    setIntervalInput(String(state.interval_seconds || 3600));
    setEnabled(state.enabled);
    setSyncError(state.last_error || "");
  }, [state]);

  const save = async (nextEnabled = enabled) => {
    const interval = Number.parseInt(intervalInput, 10);
    if (!Number.isFinite(interval) || interval < 300) {
      toast.error(L("刷新间隔不能小于 300 秒", "Interval must be at least 300 seconds"));
      return;
    }
    if (nextEnabled && !urlInput.trim()) {
      toast.error(L("启用订阅前必须先填写订阅链接", "Subscription URL is required before enabling"));
      return;
    }
    setSaving(true);
    setSyncError("");
    try {
      const res = await api.saveClashSubscription({
        url: urlInput.trim(),
        enabled: nextEnabled,
        interval_seconds: interval,
      });
      onChange(res.state);
      setUrlInput(res.state.url || "");
      setEnabled(res.state.enabled);
      if (res.sync_error) {
        // 配置已保存，但同步失败：如实展示，不静默吞掉。
        setSyncError(res.sync_error);
        toast.error(L("订阅已保存，但同步失败", "Saved, but sync failed"));
      } else {
        toast.success(
          nextEnabled
            ? L("订阅已保存并同步", "Subscription saved and synced")
            : L("订阅已关闭，节点已从代理池移除", "Subscription disabled; nodes removed from pool"),
        );
      }
      onPoolChanged();
    } catch (e) {
      toast.error(localizedError(e, t));
    } finally {
      setSaving(false);
    }
  };

  const syncNow = async () => {
    setSyncing(true);
    setSyncError("");
    try {
      const res = await api.syncClashSubscription();
      onChange(res.state);
      toast.success(
        L(`同步完成：${res.state.supported}/${res.state.total} 个节点可用`, `Synced: ${res.state.supported}/${res.state.total} usable`),
      );
      onPoolChanged();
    } catch (e) {
      const msg = localizedError(e, t);
      setSyncError(msg);
      toast.error(msg);
    } finally {
      setSyncing(false);
    }
  };

  const toggleNode = async (node: ClashNodeView, next: boolean) => {
    if (!node.pool_id) return;
    try {
      await api.updateProxyPool(node.pool_id, { enabled: next });
      onPoolChanged();
      onChange({
        ...(state as ClashSubscriptionState),
        nodes: (state?.nodes ?? []).map((n) => (n.key === node.key ? { ...n, enabled: next } : n)),
      });
    } catch (e) {
      toast.error(localizedError(e, t));
    }
  };

  const nodes = state?.nodes ?? [];
  const supported = nodes.filter((n) => n.supported);
  const unsupported = nodes.filter((n) => !n.supported);

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{L("Clash 订阅（统一出口）", "Clash Subscription (Unified Egress)")}</CardTitle>
        <CardDescription>
          {L(
            "填入 Clash 订阅链接，订阅里的节点会自动注册进代理池，并作为 Agent 目标流量的统一出口。节点支持 ss / vmess / vless / trojan / socks5 / http，自动健康检查与失败轮换。",
            "Paste a Clash subscription URL. Its nodes are registered into the proxy pool and used as the unified egress for agent target traffic. Supports ss / vmess / vless / trojan / socks5 / http with health checks and failover.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        <section className="space-y-2">
          <Label htmlFor="clash-sub-url" className="font-normal text-muted-foreground text-sm">
            {L("订阅链接", "Subscription URL")}
          </Label>
          <Input
            id="clash-sub-url"
            className="min-w-0"
            autoComplete="off"
            placeholder="https://example.com/clash?token=..."
            value={urlInput}
            disabled={saving}
            onChange={(e) => setUrlInput(e.target.value)}
          />
          <p className="text-muted-foreground text-xs">
            {L(
              "链接里的 token 不会回显：保存后这里只显示脱敏后的地址。",
              "The token is never echoed back: after saving, only a masked URL is shown.",
            )}
          </p>
        </section>

        <section className="flex flex-wrap items-end gap-4">
          <div className="space-y-2">
            <Label htmlFor="clash-sub-interval" className="font-normal text-muted-foreground text-sm">
              {L("自动刷新间隔（秒）", "Auto-refresh interval (s)")}
            </Label>
            <Input
              id="clash-sub-interval"
              className="w-36"
              type="number"
              min={300}
              value={intervalInput}
              disabled={saving}
              onChange={(e) => setIntervalInput(e.target.value)}
            />
          </div>
          <div className="flex items-center gap-2 pb-2">
            <Switch id="clash-sub-enabled" checked={enabled} disabled={saving} onCheckedChange={setEnabled} />
            <Label htmlFor="clash-sub-enabled" className="font-normal text-sm">
              {L("启用订阅", "Enable subscription")}
            </Label>
          </div>
          <div className="flex flex-wrap items-center gap-2 pb-1">
            <Button type="button" onClick={() => void save()} disabled={saving}>
              {saving ? L("保存中…", "Saving…") : L("保存", "Save")}
            </Button>
            <Button
              type="button"
              variant="outline"
              onClick={() => void syncNow()}
              disabled={syncing || !state?.enabled}
              title={!state?.enabled ? L("请先启用订阅", "Enable the subscription first") : undefined}
            >
              <RefreshCwIcon className={`mr-1.5 size-3.5 ${syncing ? "animate-spin" : ""}`} />
              {syncing ? L("同步中…", "Syncing…") : L("立即同步", "Sync now")}
            </Button>
          </div>
        </section>

        {syncError ? (
          <div className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/5 p-3 text-destructive text-sm">
            <AlertTriangleIcon className="mt-0.5 size-4 shrink-0" />
            <span className="min-w-0 break-words">{syncError}</span>
          </div>
        ) : null}

        {state?.enabled ? (
          <section className="flex flex-wrap items-center gap-x-4 gap-y-1 text-muted-foreground text-xs">
            <span>
              {L("节点", "Nodes")}: {state.total}
            </span>
            <span>
              {L("可用", "Usable")}: {state.supported}
            </span>
            {state.last_sync ? (
              <span>
                {L("上次同步", "Last sync")}: {new Date(state.last_sync).toLocaleString()}
              </span>
            ) : null}
          </section>
        ) : null}

        {supported.length > 0 ? (
          <section className="min-w-0 space-y-2">
            <h4 className="font-medium text-sm">{L("可用节点", "Usable nodes")}</h4>
            <div className="min-w-0 overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{L("名称", "Name")}</TableHead>
                    <TableHead>{L("协议", "Protocol")}</TableHead>
                    <TableHead>{L("服务器", "Server")}</TableHead>
                    <TableHead>{L("状态", "Health")}</TableHead>
                    <TableHead>{L("出口 IP", "Egress IP")}</TableHead>
                    <TableHead className="text-right">{L("延迟", "Latency")}</TableHead>
                    <TableHead className="text-right">{L("启用", "Enabled")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {supported.map((n) => (
                    <TableRow key={n.key}>
                      <TableCell className="max-w-48 truncate font-medium" title={n.name}>
                        {n.name || "-"}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline" className="text-xs">
                          {n.type}
                          {n.network && n.network !== "tcp" ? ` · ${n.network}` : ""}
                          {n.tls ? " · tls" : ""}
                        </Badge>
                      </TableCell>
                      <TableCell className="max-w-48 truncate text-muted-foreground text-xs" title={`${n.server}:${n.port}`}>
                        {n.server}:{n.port}
                      </TableCell>
                      <TableCell>
                        <NodeHealthBadge node={n} L={L} />
                      </TableCell>
                      <TableCell className="font-mono text-xs">{n.egress_ip || "-"}</TableCell>
                      <TableCell className="text-right text-xs">
                        {n.latency_ms ? `${n.latency_ms} ms` : "-"}
                      </TableCell>
                      <TableCell className="text-right">
                        <Switch
                          checked={n.enabled}
                          onCheckedChange={(next) => void toggleNode(n, next)}
                          aria-label={L("启用该节点", "Enable this node")}
                        />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </section>
        ) : null}

        {unsupported.length > 0 ? (
          <section className="min-w-0 space-y-2">
            <h4 className="font-medium text-sm">
              {L("不可用节点", "Unsupported nodes")} ({unsupported.length})
            </h4>
            <ul className="space-y-1 text-muted-foreground text-xs">
              {unsupported.map((n) => (
                <li key={n.key} className="flex min-w-0 items-start gap-2">
                  <AlertTriangleIcon className="mt-0.5 size-3.5 shrink-0 text-amber-500" />
                  <span className="min-w-0 break-words">
                    <span className="font-medium text-foreground">{n.name || `${n.server}:${n.port}`}</span>
                    {" — "}
                    {n.unsupported || L("未知原因", "unknown reason")}
                  </span>
                </li>
              ))}
            </ul>
          </section>
        ) : null}

        {state?.enabled && nodes.length === 0 ? (
          <p className="text-muted-foreground text-sm">
            {L("订阅已启用，但还没有节点。点击「立即同步」拉取。", "Enabled, but no nodes yet. Click “Sync now”.")}
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}

function NodeHealthBadge({ node, L }: { node: ClashNodeView; L: (zh: string, en: string) => string }) {
  if (!node.enabled) {
    return <Badge variant="secondary">{L("已停用", "Disabled")}</Badge>;
  }
  switch (node.health) {
    case "healthy":
      return (
        <Badge className="gap-1" variant="outline">
          <CheckCircle2Icon className="size-3 text-emerald-500" />
          {L("健康", "Healthy")}
        </Badge>
      );
    case "unhealthy-cooling":
      return (
        <Badge className="gap-1" variant="destructive" title={node.last_error}>
          {L("冷却中", "Cooling")}
        </Badge>
      );
    default:
      return <Badge variant="outline">{L("待探测", "Unchecked")}</Badge>;
  }
}
