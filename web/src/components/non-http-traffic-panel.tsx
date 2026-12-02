"use client";

import * as React from "react";

import {
  ChevronLeftIcon,
  ChevronRightIcon,
  GlobeIcon,
  Loader2Icon,
  NetworkIcon,
  RefreshCwIcon,
  SearchIcon,
  ShieldBanIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { TrafficDNSQuery, TrafficNetFlow } from "@/lib/types";

function fmtUnix(ts: number, locale?: string) {
  if (!ts) return "—";
  return new Date(ts * 1000).toLocaleString(locale, {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

function fmtBytes(n: number) {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), units.length - 1);
  const v = n / 1024 ** i;
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

function FlowSourceBadge({
  scope,
  ownerId,
  containerId,
  srcIp,
  isEn,
}: {
  scope?: string;
  ownerId?: string;
  containerId?: string;
  srcIp?: string;
  isEn: boolean;
}) {
  if (!scope && !ownerId && !containerId && !srcIp) {
    return <span className="text-muted-foreground text-xs">—</span>;
  }
  let label = isEn ? "Host" : "主进程";
  if (srcIp) label = srcIp;
  let variant: "default" | "secondary" | "outline" = "outline";
  if (scope === "task" && ownerId) {
    label = isEn ? `Task #${ownerId}` : `任务 #${ownerId}`;
    variant = "secondary";
  } else if (scope === "session" && ownerId) {
    label = isEn ? `Chat ${ownerId.slice(0, 8)}` : `对话 ${ownerId.slice(0, 8)}`;
    variant = "outline";
  }
  const details: string[] = [];
  if (srcIp) details.push(`IP: ${srcIp}`);
  if (containerId) details.push(`${isEn ? "Container" : "容器"}: ${containerId.slice(0, 12)}`);
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge variant={variant} className="max-w-[8.5rem] truncate font-mono text-[11px]">
          {label}
        </Badge>
      </TooltipTrigger>
      {details.length > 0 ? (
        <TooltipContent side="top" className="font-mono text-xs">
          {details.map((line) => (
            <div key={line}>{line}</div>
          ))}
        </TooltipContent>
      ) : null}
    </Tooltip>
  );
}

export function NonHTTPTrafficPanel({
  mode,
  taskId,
  storeErrorTraffic,
  onStoreErrorTrafficSync,
  onEnableStoreErrorTraffic,
}: {
  mode: "flows" | "dns";
  taskId?: string;
  storeErrorTraffic?: boolean;
  onStoreErrorTrafficSync?: (enabled: boolean) => void;
  onEnableStoreErrorTraffic?: () => void;
}) {
  const { isEn, locale } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);
  const formatUpstream = (raw?: string) => (!raw || raw === "direct" ? L("直连", "Direct") : raw);

  const [page, setPage] = React.useState(0);
  const [size] = React.useState(50);
  const [query, setQuery] = React.useState("");
  const [queryDebounced, setQueryDebounced] = React.useState("");
  const [protoFilter, setProtoFilter] = React.useState("all");
  const [actionFilter, setActionFilter] = React.useState("all");
  const [qtypeFilter, setQtypeFilter] = React.useState("ALL");
  const [loading, setLoading] = React.useState(false);

  const [flows, setFlows] = React.useState<TrafficNetFlow[]>([]);
  const [dnsRows, setDnsRows] = React.useState<TrafficDNSQuery[]>([]);
  const [total, setTotal] = React.useState(0);

  const [selectedFlow, setSelectedFlow] = React.useState<TrafficNetFlow | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);

  React.useEffect(() => {
    const timer = setTimeout(() => {
      setQueryDebounced(query.trim());
      setPage(0);
    }, 250);
    return () => clearTimeout(timer);
  }, [query]);

  React.useEffect(() => {
    void mode;
    void protoFilter;
    void actionFilter;
    void qtypeFilter;
    void taskId;
    setPage(0);
  }, [mode, protoFilter, actionFilter, qtypeFilter, taskId]);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      if (mode === "flows") {
        const res = await api.trafficFlows({
          protocol: protoFilter,
          action: actionFilter,
          task_id: taskId,
          q: queryDebounced || undefined,
          page,
          size,
        });
        setFlows(res.flows ?? []);
        setTotal(res.total ?? 0);
        if (typeof res.store_error_traffic === "boolean") {
          onStoreErrorTrafficSync?.(res.store_error_traffic);
        }
      } else {
        const res = await api.trafficDNS({
          qtype: qtypeFilter,
          action: actionFilter,
          task_id: taskId,
          q: queryDebounced || undefined,
          page,
          size,
        });
        setDnsRows(res.queries ?? []);
        setTotal(res.total ?? 0);
        if (typeof res.store_error_traffic === "boolean") {
          onStoreErrorTrafficSync?.(res.store_error_traffic);
        }
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [mode, protoFilter, actionFilter, qtypeFilter, taskId, queryDebounced, page, size, onStoreErrorTrafficSync]);

  React.useEffect(() => {
    void load();
    const interval = setInterval(() => {
      void load();
    }, 5000);
    return () => clearInterval(interval);
  }, [load]);

  const openFlowDetail = async (row: TrafficNetFlow) => {
    setSelectedFlow(row);
    setDetailLoading(true);
    try {
      const full = await api.trafficFlowDetail(row.id);
      setSelectedFlow(full);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setDetailLoading(false);
    }
  };

  const handleClear = async () => {
    try {
      if (mode === "flows") {
        const res = await api.deleteTrafficFlows(taskId);
        toast.success(L(`已清空 ${res.deleted} 条 TCP/UDP 流记录`, `Cleared ${res.deleted} TCP/UDP flow records`));
      } else {
        const res = await api.deleteTrafficDNS(taskId);
        toast.success(L(`已清空 ${res.deleted} 条 DNS 查询记录`, `Cleared ${res.deleted} DNS query records`));
      }
      setPage(0);
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    }
  };

  const pageCount = Math.max(1, Math.ceil(total / size));

  const actionBadge = (action: string) => {
    switch (action) {
      case "block":
        return (
          <Badge variant="destructive" className="gap-1 font-mono text-[11px]">
            <ShieldBanIcon className="size-3" />
            {L("拦截", "BLOCK")}
          </Badge>
        );
      case "error":
        return (
          <Badge variant="outline" className="border-amber-500/40 font-mono text-[11px] text-amber-600">
            {L("错误", "ERROR")}
          </Badge>
        );
      case "passthrough":
        return (
          <Badge variant="secondary" className="font-mono text-[11px]">
            {L("透传", "PASS")}
          </Badge>
        );
      default:
        return (
          <Badge
            variant="outline"
            className="border-emerald-500/30 bg-emerald-500/10 font-mono text-[11px] text-emerald-600 dark:text-emerald-400"
          >
            {L("放行", "ALLOW")}
          </Badge>
        );
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      {/* Filter toolbar */}
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[200px] max-w-sm flex-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={
              mode === "flows"
                ? L("搜索目标主机 / IP / 端口 / SNI / 来源 IP…", "Filter by host, IP, port, SNI, src IP…")
                : L("搜索查询域名 / 解析结果 IP / 来源 IP…", "Filter by domain, answer IP, src IP…")
            }
            className="h-8 pl-8 text-xs"
          />
        </div>

        {mode === "flows" ? (
          <Select value={protoFilter} onValueChange={setProtoFilter}>
            <SelectTrigger className="h-8 w-[120px] text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{L("全部协议", "All protos")}</SelectItem>
              <SelectItem value="tcp">TCP</SelectItem>
              <SelectItem value="tls">TLS</SelectItem>
              <SelectItem value="udp">UDP</SelectItem>
              <SelectItem value="icmp">ICMP</SelectItem>
            </SelectContent>
          </Select>
        ) : (
          <Select value={qtypeFilter} onValueChange={setQtypeFilter}>
            <SelectTrigger className="h-8 w-[120px] text-xs">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="ALL">{L("全部类型", "All types")}</SelectItem>
              <SelectItem value="A">A</SelectItem>
              <SelectItem value="AAAA">AAAA</SelectItem>
              <SelectItem value="CNAME">CNAME</SelectItem>
              <SelectItem value="TXT">TXT</SelectItem>
              <SelectItem value="MX">MX</SelectItem>
              <SelectItem value="NS">NS</SelectItem>
              <SelectItem value="PTR">PTR</SelectItem>
              <SelectItem value="SRV">SRV</SelectItem>
            </SelectContent>
          </Select>
        )}

        <Select value={actionFilter} onValueChange={setActionFilter}>
          <SelectTrigger className="h-8 w-[120px] text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{L("全部动作", "All actions")}</SelectItem>
            <SelectItem value="allow">{L("放行", "Allow")}</SelectItem>
            <SelectItem value="block">{L("拦截", "Blocked")}</SelectItem>
            {mode === "flows" ? <SelectItem value="passthrough">{L("透传", "Passthrough")}</SelectItem> : null}
            <SelectItem value="error">{L("错误", "Error")}</SelectItem>
          </SelectContent>
        </Select>

        <div className="ml-auto flex items-center gap-2">
          <span className="text-muted-foreground text-xs tabular-nums">{L(`共 ${total} 条`, `${total} records`)}</span>
          <Button size="sm" variant="outline" className="h-8" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon className={`mr-1.5 size-3.5 ${loading ? "animate-spin" : ""}`} />
            {L("刷新", "Refresh")}
          </Button>
          <Button
            size="sm"
            variant="outline"
            className="h-8 text-destructive hover:text-destructive"
            disabled={total === 0}
            onClick={() => void handleClear()}
          >
            <Trash2Icon className="mr-1.5 size-3.5" />
            {L("清空", "Clear")}
          </Button>
        </div>
      </div>

      {actionFilter === "error" && storeErrorTraffic === false ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-amber-700 text-xs dark:text-amber-300">
          <span>
            {L(
              "当前未开启错误流量存储，新的连接失败 / DNS 错误不会被落库。",
              "Error traffic storage is currently off; new failed connections and DNS errors are not recorded.",
            )}
          </span>
          {onEnableStoreErrorTraffic ? (
            <Button size="sm" variant="outline" className="h-7 text-xs" onClick={onEnableStoreErrorTraffic}>
              {L("立即开启", "Enable now")}
            </Button>
          ) : null}
        </div>
      ) : null}

      {/* Table */}
      <Card className="min-h-0 flex-1 overflow-auto p-0">
        {mode === "flows" ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-[130px]">{L("时间", "Time")}</TableHead>
                <TableHead className="w-[70px]">{L("协议", "Proto")}</TableHead>
                <TableHead className="w-[84px]">{L("动作", "Action")}</TableHead>
                <TableHead className="w-[120px]">{L("来源", "Source")}</TableHead>
                <TableHead>{L("目标地址", "Destination")}</TableHead>
                <TableHead className="w-[130px]">{L("上下行流量", "TX / RX")}</TableHead>
                <TableHead className="w-[90px]">{L("耗时", "Duration")}</TableHead>
                <TableHead className="w-[160px]">{L("出口路径 / 原因", "Egress / Reason")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {flows.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={8} className="py-12 text-center text-muted-foreground text-sm">
                    <div className="flex flex-col items-center gap-1.5">
                      <NetworkIcon className="size-6 opacity-40" />
                      <span>
                        {L(
                          "暂无 TCP/UDP 非 HTTP 流量（透明网关启用后将自动捕获 nmap / nc / 数据库 / SSH / 自定义 Socket）",
                          "No TCP/UDP flows recorded yet (captured automatically when the transparent gateway is active)",
                        )}
                      </span>
                    </div>
                  </TableCell>
                </TableRow>
              ) : (
                flows.map((f) => (
                  <TableRow
                    key={f.id}
                    className="cursor-pointer hover:bg-muted/50"
                    onClick={() => void openFlowDetail(f)}
                  >
                    <TableCell className="whitespace-nowrap font-mono text-muted-foreground text-xs">
                      {fmtUnix(f.ts, locale)}
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline" className="font-mono text-[11px] uppercase">
                        {f.protocol}
                      </Badge>
                    </TableCell>
                    <TableCell>{actionBadge(f.action)}</TableCell>
                    <TableCell>
                      <FlowSourceBadge
                        scope={f.sandbox_scope}
                        ownerId={f.sandbox_owner_id}
                        containerId={f.container_id}
                        srcIp={f.src_ip}
                        isEn={isEn}
                      />
                    </TableCell>
                    <TableCell className="max-w-[300px] truncate font-mono text-xs">
                      <div className="truncate font-medium">
                        {f.dst_host && f.dst_host !== f.dst_ip
                          ? `${f.dst_host}:${f.dst_port}`
                          : `${f.dst_ip}:${f.dst_port}`}
                      </div>
                      {f.dst_host && f.dst_host !== f.dst_ip ? (
                        <div className="truncate text-[11px] text-muted-foreground">{f.dst_ip}</div>
                      ) : null}
                    </TableCell>
                    <TableCell className="whitespace-nowrap font-mono text-xs tabular-nums">
                      ↑ {fmtBytes(f.bytes_tx)} / ↓ {fmtBytes(f.bytes_rx)}
                    </TableCell>
                    <TableCell className="whitespace-nowrap font-mono text-muted-foreground text-xs tabular-nums">
                      {f.duration_ms} ms
                    </TableCell>
                    <TableCell
                      className="max-w-[200px] truncate font-mono text-muted-foreground text-xs"
                      title={f.block_reason || f.error || formatUpstream(f.upstream_proxy)}
                    >
                      {f.block_reason || f.error || formatUpstream(f.upstream_proxy)}
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-[130px]">{L("时间", "Time")}</TableHead>
                <TableHead className="w-[70px]">{L("类型", "Type")}</TableHead>
                <TableHead className="w-[84px]">{L("动作", "Action")}</TableHead>
                <TableHead className="w-[120px]">{L("来源", "Source")}</TableHead>
                <TableHead>{L("查询域名", "Domain")}</TableHead>
                <TableHead className="w-[96px]">RCODE</TableHead>
                <TableHead>{L("解析结果 / 拦截原因", "Answers / Reason")}</TableHead>
                <TableHead className="w-[80px]">{L("耗时", "Time")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {dnsRows.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={8} className="py-12 text-center text-muted-foreground text-sm">
                    <div className="flex flex-col items-center gap-1.5">
                      <GlobeIcon className="size-6 opacity-40" />
                      <span>
                        {L(
                          "暂无 DNS 查询记录（透明网关接管 UDP/TCP 53 后自动记录容器全部域名解析）",
                          "No DNS queries recorded yet (captured automatically when the transparent gateway intercepts port 53)",
                        )}
                      </span>
                    </div>
                  </TableCell>
                </TableRow>
              ) : (
                dnsRows.map((q) => (
                  <TableRow key={q.id}>
                    <TableCell className="whitespace-nowrap font-mono text-muted-foreground text-xs">
                      {fmtUnix(q.ts, locale)}
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline" className="font-mono text-[11px]">
                        {q.qtype}
                      </Badge>
                    </TableCell>
                    <TableCell>{actionBadge(q.action)}</TableCell>
                    <TableCell>
                      <FlowSourceBadge
                        scope={q.sandbox_scope}
                        ownerId={q.sandbox_owner_id}
                        containerId={q.container_id}
                        srcIp={q.src_ip}
                        isEn={isEn}
                      />
                    </TableCell>
                    <TableCell className="max-w-[260px] truncate font-medium font-mono text-xs" title={q.qname}>
                      {q.qname}
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={q.rcode === "NOERROR" ? "secondary" : "outline"}
                        className="font-mono text-[11px]"
                      >
                        {q.rcode || "—"}
                      </Badge>
                    </TableCell>
                    <TableCell
                      className="max-w-[320px] truncate font-mono text-muted-foreground text-xs"
                      title={q.block_reason || q.error || q.answers.join(", ")}
                    >
                      {q.block_reason || q.error || (q.answers.length > 0 ? q.answers.join(", ") : "—")}
                    </TableCell>
                    <TableCell className="whitespace-nowrap font-mono text-muted-foreground text-xs tabular-nums">
                      {q.duration_ms} ms
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        )}
      </Card>

      {/* Pagination */}
      <div className="flex items-center justify-between text-muted-foreground text-xs">
        <span>{L(`第 ${page + 1} / ${pageCount} 页`, `Page ${page + 1} / ${pageCount}`)}</span>
        <div className="flex items-center gap-1">
          <Button
            variant="outline"
            size="sm"
            className="h-7 px-2"
            disabled={page <= 0}
            onClick={() => setPage((p) => Math.max(0, p - 1))}
          >
            <ChevronLeftIcon className="size-3.5" />
          </Button>
          <Button
            variant="outline"
            size="sm"
            className="h-7 px-2"
            disabled={page + 1 >= pageCount}
            onClick={() => setPage((p) => p + 1)}
          >
            <ChevronRightIcon className="size-3.5" />
          </Button>
        </div>
      </div>

      {/* Flow Detail Sheet */}
      <Sheet open={Boolean(selectedFlow)} onOpenChange={(o) => !o && setSelectedFlow(null)}>
        <SheetContent className="w-full overflow-y-auto sm:max-w-2xl">
          {selectedFlow ? (
            <>
              <SheetHeader>
                <SheetTitle className="flex items-center gap-2 font-mono text-sm">
                  <Badge variant="outline" className="uppercase">
                    {selectedFlow.protocol}
                  </Badge>
                  <span>
                    {selectedFlow.dst_host || selectedFlow.dst_ip}:{selectedFlow.dst_port}
                  </span>
                  {actionBadge(selectedFlow.action)}
                </SheetTitle>
                <SheetDescription className="font-mono text-xs">
                  {selectedFlow.src_ip || "?"}:{selectedFlow.src_port || 0} → {selectedFlow.dst_ip}:
                  {selectedFlow.dst_port}
                  {selectedFlow.sni ? ` (SNI: ${selectedFlow.sni})` : ""}
                </SheetDescription>
              </SheetHeader>

              <div className="mt-4 space-y-4 px-4 pb-6 text-xs">
                <div className="grid grid-cols-2 gap-2 rounded-lg border bg-muted/30 p-3 font-mono">
                  <div>
                    <span className="text-muted-foreground">{L("ID：", "ID: ")}</span>
                    {selectedFlow.id}
                  </div>
                  <div>
                    <span className="text-muted-foreground">{L("耗时：", "Duration: ")}</span>
                    {selectedFlow.duration_ms} ms
                  </div>
                  <div>
                    <span className="text-muted-foreground">{L("发送：", "TX: ")}</span>
                    {fmtBytes(selectedFlow.bytes_tx)}
                  </div>
                  <div>
                    <span className="text-muted-foreground">{L("接收：", "RX: ")}</span>
                    {fmtBytes(selectedFlow.bytes_rx)}
                  </div>
                  <div className="col-span-2">
                    <span className="text-muted-foreground">{L("出口代理：", "Upstream: ")}</span>
                    {formatUpstream(selectedFlow.upstream_proxy)}
                  </div>
                  {selectedFlow.block_reason ? (
                    <div className="col-span-2 text-destructive">
                      <span>{L("拦截原因：", "Block reason: ")}</span>
                      {selectedFlow.block_reason}
                    </div>
                  ) : null}
                  {selectedFlow.error ? (
                    <div className="col-span-2 text-amber-600">
                      <span>{L("错误：", "Error: ")}</span>
                      {selectedFlow.error}
                    </div>
                  ) : null}
                </div>

                {detailLoading ? (
                  <div className="flex items-center justify-center py-8 text-muted-foreground">
                    <Loader2Icon className="mr-2 size-4 animate-spin" />
                    {L("加载载荷预览…", "Loading payload preview…")}
                  </div>
                ) : (
                  <>
                    <div className="space-y-1.5">
                      <div className="font-medium">
                        {L("上行载荷预览 (TX, 最多 4KB)", "Outbound Payload Preview (TX, up to 4KB)")}
                      </div>
                      <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-md border bg-muted/40 p-3 font-mono text-[11px]">
                        {selectedFlow.tx_preview_text || L("(空)", "(empty)")}
                      </pre>
                      {selectedFlow.tx_binary && selectedFlow.tx_preview_hex ? (
                        <details className="rounded-md border p-2">
                          <summary className="cursor-pointer text-muted-foreground">
                            {L("Hex 转储 (TX)", "Hex Dump (TX)")}
                          </summary>
                          <pre className="mt-2 max-h-40 overflow-auto break-all font-mono text-[11px]">
                            {selectedFlow.tx_preview_hex}
                          </pre>
                        </details>
                      ) : null}
                    </div>

                    <div className="space-y-1.5">
                      <div className="font-medium">
                        {L("下行载荷预览 (RX, 最多 4KB)", "Inbound Payload Preview (RX, up to 4KB)")}
                      </div>
                      <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-md border bg-muted/40 p-3 font-mono text-[11px]">
                        {selectedFlow.rx_preview_text || L("(空)", "(empty)")}
                      </pre>
                      {selectedFlow.rx_binary && selectedFlow.rx_preview_hex ? (
                        <details className="rounded-md border p-2">
                          <summary className="cursor-pointer text-muted-foreground">
                            {L("Hex 转储 (RX)", "Hex Dump (RX)")}
                          </summary>
                          <pre className="mt-2 max-h-40 overflow-auto break-all font-mono text-[11px]">
                            {selectedFlow.rx_preview_hex}
                          </pre>
                        </details>
                      ) : null}
                    </div>
                  </>
                )}
              </div>
            </>
          ) : null}
        </SheetContent>
      </Sheet>
    </div>
  );
}
