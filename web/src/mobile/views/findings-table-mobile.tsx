"use client";

import * as React from "react";

import Link from "next/link";

import {
  ArrowUpRightIcon,
  ChevronRightIcon,
  FileTextIcon,
  FlaskConicalIcon,
  FolderIcon,
  FolderOpenIcon,
  RotateCcwIcon,
  ShieldAlertIcon,
  StickyNoteIcon,
  Trash2Icon,
} from "lucide-react";
import { useTranslation } from "react-i18next";

import { CopyButton } from "@/components/copy-button";
import { FindingCaseMembers, FindingSeverityCounts } from "@/components/finding-case-list";
import { Markdown } from "@/components/markdown";
import { StatusBadge } from "@/components/status-badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { type UITranslate, useUITranslation } from "@/i18n/use-ui-translation";
import { statusMeta } from "@/lib/status";
import type {
  ActiveFindingRetest,
  Finding,
  FindingAsset,
  FindingCaseListRow,
  FindingStatus,
  Severity,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];

const FINDING_STATUSES: FindingStatus[] = [
  "pending",
  "in_progress",
  "confirmed",
  "resolved",
  "fixed",
  "false_positive",
  "ignored",
  "duplicate",
  "risk_accepted",
];

export interface FindingsTableMobileEdit {
  name: string;
  vulnclass: string;
  severity: Severity;
  remark: string;
}

export type FindingsTableMobileReport = { status: "loading" | "done" | "error"; text: string };

export interface FindingsTableMobileProps {
  items: Finding[];
  caseRows?: FindingCaseListRow[];
  hideHeader?: boolean;
  matchedIds?: number[];
  selectedIds: Set<string>;
  onToggleSelected: (id: string, checked: boolean) => void;
  onToggleSelectedPage: (ids: string[], checked: boolean) => void;
  expandedKey: string | null;
  onToggleRow: (finding: Finding) => void;
  reports: Record<string, FindingsTableMobileReport>;
  edit: FindingsTableMobileEdit | null;
  onEditChange: React.Dispatch<React.SetStateAction<FindingsTableMobileEdit | null>>;
  saving: boolean;
  onSave: (finding: Finding) => void;
  onStatusChange: (finding: Finding, next: FindingStatus) => void;
  onRetest: (finding: Finding) => void;
  activeRetests: Record<string, ActiveFindingRetest>;
  onDeepen: (finding: Finding) => void;
  onDelete: (finding: Finding) => void;
  selectAllLabel: string;
  getRowKey: (finding: Finding) => string;
  formatTime: (ts: string, ui: UITranslate) => string;
  isStructuredReport: (report: string) => boolean;
}

function MobileAssetChips({
  assets = [],
  totalCount = assets.length,
}: {
  assets?: FindingAsset[];
  totalCount?: number;
}) {
  if (assets.length === 0) return null;
  const visible = assets.slice(0, 3);
  const remaining = Math.max(totalCount, assets.length) - visible.length;
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1">
      {visible.map((asset) => (
        <code
          key={asset.id}
          className="max-w-full break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]"
          title={`${asset.type} · ${asset.label}`}
        >
          {asset.label}
        </code>
      ))}
      {remaining > 0 ? <span className="text-[11px] text-muted-foreground">+{remaining}</span> : null}
    </div>
  );
}

function MobileFolderRow({
  row,
  shared,
}: {
  row: FindingCaseListRow;
  shared: Omit<FindingsTableMobileProps, "items" | "caseRows">;
}) {
  const { ui } = useUITranslation();
  const [open, setOpen] = React.useState(false);
  const group = row.case;
  if (!group) return null;

  const assets = row.assets ?? [];
  const assetCount = row.asset_count ?? assets.length;

  return (
    <div className={cn("bg-card", open && "bg-muted/20")}>
      <div className="flex flex-col gap-2 px-3 py-3">
        {/* 首行：文件夹图标 + 严重度计数 + 展开箭头 */}
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            {open ? (
              <FolderOpenIcon className="size-4 shrink-0 text-primary" />
            ) : (
              <FolderIcon className="size-4 shrink-0 text-muted-foreground" />
            )}
            <FindingSeverityCounts counts={group} />
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={() => setOpen((v) => !v)}
            aria-expanded={open}
            aria-label={`${open ? ui("screen.afd4b783536b82") : ui("screen.00bd3960fea8ea")}${group.title}`}
          >
            <ChevronRightIcon className={cn("size-4 transition-transform", open && "rotate-90")} />
          </Button>
        </div>

        {/* 完整标题（2 行） */}
        <Link
          href={`/function/findings/case?id=${group.id}`}
          className="line-clamp-2 break-words font-medium text-sm leading-snug hover:text-primary hover:underline"
        >
          {group.title}
        </Link>

        {/* 元信息 + 查看报告 */}
        <div className="flex flex-wrap items-center justify-between gap-2 text-muted-foreground text-xs">
          <span>
            {group.count} {ui("screen.0ebb9fd0cad94e")}
            {group.report_version !== group.version ? ui("screen.99c01379e8e143") : ui("screen.632e3cdf7f317c")}
          </span>
          {row.last_found_at && <span className="tabular-nums">{shared.formatTime(row.last_found_at, ui)}</span>}
        </div>

        <MobileAssetChips assets={assets} totalCount={assetCount} />

        <div className="flex items-center justify-between gap-2 pt-0.5">
          {group.task_id ? (
            <Link
              href={`/function/tasks/detail?id=${group.task_id}`}
              className="inline-flex min-w-0 items-center gap-1 truncate text-primary text-xs hover:underline"
            >
              <span className="truncate">{row.task_description ? row.task_description : `#${group.task_id}`}</span>
              <ArrowUpRightIcon className="size-3 shrink-0" />
            </Link>
          ) : (
            <span />
          )}
          <Button asChild size="sm" variant="outline" className="h-7 shrink-0 px-2.5 text-xs">
            <Link href={`/function/findings/case?id=${group.id}`}>{ui("screen.37707567ad4c9b")}</Link>
          </Button>
        </div>
      </div>

      {open ? (
        <div className="border-t bg-muted/15 px-2.5 py-2">
          <div className="overflow-hidden rounded-lg border bg-card">
            <FindingCaseMembers
              caseId={group.id}
              version={group.version}
              nested
              renderRecords={(members) => (
                <FindingsTableMobile {...shared} items={members} matchedIds={row.matched_ids} hideHeader />
              )}
            />
          </div>
        </div>
      ) : null}
    </div>
  );
}

export function FindingsTableMobile(props: FindingsTableMobileProps) {
  const {
    items,
    caseRows,
    hideHeader = false,
    matchedIds,
    selectedIds,
    onToggleSelected,
    onToggleSelectedPage,
    expandedKey,
    onToggleRow,
    reports,
    edit,
    onEditChange,
    saving,
    onSave,
    onStatusChange,
    onRetest,
    activeRetests,
    onDeepen,
    onDelete,
    selectAllLabel,
    getRowKey,
    formatTime,
    isStructuredReport,
  } = props;

  const { ui } = useUITranslation();
  const { t } = useTranslation();

  const selectableIds = items.map((finding) => finding.finding_id).filter((id): id is string => Boolean(id));
  const selectedCount = selectableIds.filter((id) => selectedIds.has(id)).length;
  let headerChecked: boolean | "indeterminate" = false;
  if (selectableIds.length > 0 && selectedCount === selectableIds.length) {
    headerChecked = true;
  } else if (selectedCount > 0) {
    headerChecked = "indeterminate";
  }

  const rows: FindingCaseListRow[] = caseRows ?? items.map((finding) => ({ finding, matched_ids: [] }));

  const shared: Omit<FindingsTableMobileProps, "items" | "caseRows"> = {
    hideHeader,
    matchedIds,
    selectedIds,
    onToggleSelected,
    onToggleSelectedPage,
    expandedKey,
    onToggleRow,
    reports,
    edit,
    onEditChange,
    saving,
    onSave,
    onStatusChange,
    onRetest,
    activeRetests,
    onDeepen,
    onDelete,
    selectAllLabel,
    getRowKey,
    formatTime,
    isStructuredReport,
  };

  if (rows.length === 0) {
    return <div className="py-10 text-center text-muted-foreground text-sm">{ui("screen.839ae9d1758f4a")}</div>;
  }

  return (
    <div className="min-w-0 divide-y">
      {!hideHeader && selectableIds.length > 0 && (
        <div className="flex items-center justify-between bg-muted/30 px-3 py-2 text-muted-foreground text-xs">
          <div className="flex items-center gap-2">
            <Checkbox
              checked={headerChecked}
              onCheckedChange={(checked) => onToggleSelectedPage(selectableIds, checked === true)}
              aria-label={selectAllLabel}
            />
            <span>{selectAllLabel}</span>
          </div>
          <span className="tabular-nums">{rows.length}</span>
        </div>
      )}

      {rows.map((row) => {
        if (row.case) return <MobileFolderRow key={`case:${row.case.id}`} row={row} shared={shared} />;
        const f = row.finding;
        if (!f) return null;
        const rowKey = getRowKey(f);
        const open = expandedKey === rowKey;
        const retest = f.finding_id ? activeRetests[f.finding_id] : undefined;
        const title = f.name || f.vulnclass || ui("screen.54b89f90127458");

        return (
          <div
            key={rowKey}
            className={cn("min-w-0", matchedIds && !matchedIds.includes(Number(f.finding_id)) && "bg-muted/25")}
          >
            {/* 摘要卡片头部 */}
            <div className="flex flex-col gap-2 px-3 py-3">
              {/* 首行：勾选 + 严重度 + 状态切换 + 展开按钮 */}
              <div className="flex items-center gap-2">
                {f.finding_id ? (
                  <Checkbox
                    checked={selectedIds.has(f.finding_id)}
                    onCheckedChange={(c) => onToggleSelected(f.finding_id as string, c === true)}
                    aria-label={ui("screen.f535063ffeb25d")}
                  />
                ) : null}
                <StatusBadge domain="severity" value={f.severity} dot />
                <div className="min-w-0">
                  {f.finding_id ? (
                    <Select value={f.status} onValueChange={(v) => onStatusChange(f, v as FindingStatus)}>
                      <SelectTrigger
                        size="sm"
                        className="h-7 w-auto gap-1 border-none bg-transparent px-1 shadow-none focus-visible:ring-0"
                      >
                        <StatusBadge domain="finding" value={f.status} dot />
                      </SelectTrigger>
                      <SelectContent position="popper" align="start">
                        {FINDING_STATUSES.map((st) => (
                          <SelectItem key={st} value={st}>
                            {statusMeta("finding", st, t).label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  ) : (
                    <StatusBadge domain="finding" value={f.status} dot />
                  )}
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  className="ml-auto size-7 shrink-0 text-muted-foreground"
                  aria-expanded={open}
                  onClick={() => onToggleRow(f)}
                >
                  <ChevronRightIcon className={cn("size-4 transition-transform", open && "rotate-90")} />
                </Button>
              </div>

              {/* 第 2 行：全宽漏洞名称（可点击展开或跳转详情） */}
              <div className="min-w-0 space-y-1">
                {f.finding_id ? (
                  <Link
                    href={`/function/findings/detail?id=${f.finding_id}`}
                    className="line-clamp-2 break-words font-medium text-sm leading-snug hover:text-primary hover:underline"
                  >
                    {title}
                  </Link>
                ) : (
                  <button
                    type="button"
                    onClick={() => onToggleRow(f)}
                    className="line-clamp-2 break-words text-left font-medium text-sm leading-snug"
                  >
                    {title}
                  </button>
                )}

                {f.summary ? (
                  <p
                    className="line-clamp-2 cursor-pointer break-words text-muted-foreground text-xs leading-relaxed"
                    onClick={() => onToggleRow(f)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        onToggleRow(f);
                      }
                    }}
                  >
                    {f.summary}
                  </p>
                ) : null}

                {f.remark ? (
                  <div className="flex items-start gap-1 break-words text-amber-700 text-xs dark:text-amber-400">
                    <StickyNoteIcon className="mt-0.5 size-3 shrink-0" />
                    <span>{f.remark}</span>
                  </div>
                ) : null}
              </div>

              {/* 第 3 行：资产标签 + 流量证据 + 时间 */}
              <div className="flex flex-wrap items-center gap-1.5">
                <MobileAssetChips assets={f.assets} />
                <Badge variant="outline" className="h-5 px-1.5 font-normal text-[11px]">
                  {ui("screen.8a7bc1e3a1c1dd")}
                  {f.traffic_count ?? 0} {ui("screen.f004f1d84cf962")}
                </Badge>
                {matchedIds && !matchedIds.includes(Number(f.finding_id)) ? (
                  <Badge variant="outline" className="h-5 px-1.5 text-[11px]">
                    {ui("screen.7852ff0b787df8")}
                  </Badge>
                ) : null}
                <span className="ml-auto text-[11px] text-muted-foreground tabular-nums">{formatTime(f.ts, ui)}</span>
              </div>

              {/* 第 4 行：关联任务 + 快捷操作 */}
              <div className="flex flex-wrap items-center gap-1.5 border-t pt-2">
                {f.task_id ? (
                  <Link
                    href={`/function/tasks/detail?id=${f.task_id}`}
                    className="mr-auto inline-flex max-w-[11rem] items-center gap-1 truncate text-primary text-xs hover:underline"
                  >
                    <span className="truncate">{f.task_description || `#${f.task_id}`}</span>
                    <ArrowUpRightIcon className="size-3 shrink-0" />
                  </Link>
                ) : (
                  <span className="mr-auto" />
                )}

                {retest ? (
                  <Button asChild size="sm" variant="outline" className="h-7 px-2 text-xs">
                    <Link href={`/chat?c=${retest.conversation_id}`}>
                      <Spinner data-icon="inline-start" />
                      {ui("screen.9426ed1cf45977")}
                    </Link>
                  </Button>
                ) : null}

                {!retest && f.finding_id && !f.inherited ? (
                  <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => onRetest(f)}>
                    <RotateCcwIcon className="size-3" />
                    {ui("screen.d95315ddeb80c2")}
                  </Button>
                ) : null}

                {f.finding_id && f.task_id ? (
                  <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => onDeepen(f)}>
                    <FlaskConicalIcon className="size-3" />
                    {ui("screen.e952e0cafb0e8a")}
                  </Button>
                ) : null}

                {f.finding_id ? (
                  <AlertDialog>
                    <AlertDialogTrigger asChild>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="size-7 text-muted-foreground hover:text-destructive"
                        aria-label={ui("screen.623b2dfaaa3ba0")}
                      >
                        <Trash2Icon className="size-3.5" />
                      </Button>
                    </AlertDialogTrigger>
                    <AlertDialogContent>
                      <AlertDialogHeader>
                        <AlertDialogTitle>{ui("screen.fa4ee33b1be3d3")}</AlertDialogTitle>
                        <AlertDialogDescription className="break-words">
                          {ui("punctuation.b269e4a091")}
                          <span className="break-all">{f.name || f.vulnclass || f.summary || `#${f.finding_id}`}</span>
                          {ui("screen.10177194107fe4")}
                        </AlertDialogDescription>
                      </AlertDialogHeader>
                      <AlertDialogFooter>
                        <AlertDialogCancel>{ui("screen.2cd0f3be8738a8")}</AlertDialogCancel>
                        <AlertDialogAction onClick={() => onDelete(f)}>{ui("screen.2f9daa828907b9")}</AlertDialogAction>
                      </AlertDialogFooter>
                    </AlertDialogContent>
                  </AlertDialog>
                ) : null}
              </div>
            </div>

            {/* 展开详情区：全宽自适应单列，无任何横向溢出 */}
            {open && (
              <div className="min-w-0 space-y-3 border-t bg-muted/30 px-3 py-3">
                {f.finding_id && edit && (
                  <div className="space-y-2.5 rounded-lg border bg-background p-3">
                    <div className="space-y-1">
                      <Label className="text-muted-foreground text-xs">{ui("screen.f9d4d157ae40c7")}</Label>
                      <Input
                        value={edit.name}
                        onChange={(e) => onEditChange((s) => (s ? { ...s, name: e.target.value } : s))}
                        placeholder={ui("screen.e4ca1c94d239bd")}
                      />
                    </div>
                    <div className="grid grid-cols-2 gap-2">
                      <div className="min-w-0 space-y-1">
                        <Label className="text-muted-foreground text-xs">{ui("screen.0d12cbd6562bfb")}</Label>
                        <Input
                          value={edit.vulnclass}
                          onChange={(e) => onEditChange((s) => (s ? { ...s, vulnclass: e.target.value } : s))}
                          placeholder={ui("screen.18f8e077cc27a6")}
                        />
                      </div>
                      <div className="min-w-0 space-y-1">
                        <Label className="text-muted-foreground text-xs">{ui("screen.2e21284b7229e6")}</Label>
                        <Select
                          value={edit.severity}
                          onValueChange={(v) => onEditChange((s) => (s ? { ...s, severity: v as Severity } : s))}
                        >
                          <SelectTrigger className="w-full">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {SEVERITIES.map((sv) => (
                              <SelectItem key={sv} value={sv}>
                                {statusMeta("severity", sv, t).label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    </div>
                    <div className="space-y-1">
                      <Label className="text-muted-foreground text-xs">{ui("findingDetail.remark")}</Label>
                      <Input
                        value={edit.remark}
                        onChange={(e) => onEditChange((s) => (s ? { ...s, remark: e.target.value } : s))}
                        placeholder={ui("findingDetail.remarkPlaceholder")}
                      />
                    </div>
                    <div className="flex justify-end">
                      <Button size="sm" disabled={saving} onClick={() => onSave(f)}>
                        {saving ? ui("screen.ff509c9ba052a2") : ui("screen.a3030bf8f16dc6")}
                      </Button>
                    </div>
                  </div>
                )}

                {/* 证据元信息 */}
                <div className="space-y-1.5">
                  <div className="flex flex-wrap items-center gap-1.5 text-muted-foreground text-xs">
                    <ShieldAlertIcon className="size-3.5 shrink-0" />
                    <span>{ui("screen.d883c636d3f891")}</span>
                    {f.vulnclass && (
                      <code className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">
                        {f.vulnclass}
                      </code>
                    )}
                    {f.param_id && (
                      <code className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">
                        {f.param_id}
                      </code>
                    )}
                  </div>
                  {f.assets && f.assets.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1 text-muted-foreground text-xs">
                      <span>{ui("screen.a85936ba84b226")}</span>
                      {f.assets.map((a) => (
                        <code key={a.id} className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">
                          {a.label}
                        </code>
                      ))}
                    </div>
                  )}
                  <pre className="overflow-x-auto break-all whitespace-pre-wrap rounded-md bg-muted px-3 py-2 font-mono text-xs">
                    {f.evidence}
                  </pre>
                </div>

                {/* 详细报告 */}
                {f.finding_id && !isStructuredReport(reports[rowKey]?.text ?? "") && (
                  <div className="space-y-1.5">
                    <div className="flex items-center justify-between gap-2 text-muted-foreground text-xs">
                      <span className="flex items-center gap-1.5">
                        <FileTextIcon className="size-3.5 shrink-0" />
                        {ui("screen.566e5ab4ab0638")}
                      </span>
                      {reports[rowKey]?.status === "done" && reports[rowKey]?.text.trim() && (
                        <CopyButton
                          text={reports[rowKey]?.text}
                          successMessage={ui("screen.10a2e40390af5f")}
                          variant="ghost"
                          className="h-6 px-2 text-xs"
                        />
                      )}
                    </div>
                    {(() => {
                      const rep = reports[rowKey];
                      if (!rep || rep.status === "loading")
                        return <p className="text-muted-foreground text-xs">{ui("screen.4927a53bcc886a")}</p>;
                      if (rep.status === "error")
                        return <p className="text-muted-foreground text-xs">{ui("screen.bf456ab5176d85")}</p>;
                      if (!rep.text.trim())
                        return <p className="text-muted-foreground text-xs">{ui("screen.6283d9ab225878")}</p>;
                      return (
                        <div className="min-w-0 overflow-x-auto break-words rounded-md border bg-background px-3 py-2 text-sm [&_pre]:break-all [&_pre]:whitespace-pre-wrap">
                          <Markdown text={rep.text} />
                        </div>
                      );
                    })()}
                  </div>
                )}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
