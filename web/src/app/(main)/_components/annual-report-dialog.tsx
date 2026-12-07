"use client";

import * as React from "react";

import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  FileTextIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  SparklesIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import {
  type AnnualCardRatio,
  type AnnualCardSkin,
  buildAnnualMarkdownSummary,
  buildHeatmapLevels,
  computeTopBreakdown,
  downloadDataURL,
  downloadTextFile,
  formatCompactNumber,
  formatExplorationHours,
  formatMonthLabel,
  loadBrandLogoImage,
  renderAnnualShareCardDataURL,
} from "@/lib/annual-report-export";
import { api } from "@/lib/api";
import type { AnnualReport } from "@/lib/types";
import { cn } from "@/lib/utils";

export const ANNUAL_REPORT_YEAR = 2026;
export const OPEN_ANNUAL_REPORT_EVENT = "artex:open-annual-report";

const SESSION_DISMISS_KEY = `artex.dismiss_annual_report_${ANNUAL_REPORT_YEAR}`;

const SCREENS = [
  { id: "cover", theme: "bg-[#0C0C0E] text-white", dark: true },
  { id: "findings", theme: "bg-[#CEFF2E] text-[#0B0B0C]", dark: false },
  { id: "streak", theme: "bg-[#FF369B] text-[#0B0B0C]", dark: false },
  { id: "month", theme: "bg-[#C5A3FF] text-[#0B0B0C]", dark: false },
  { id: "explore", theme: "bg-[#FF5514] text-[#0B0B0C]", dark: false },
  { id: "arsenal", theme: "bg-[#1E3BFF] text-white", dark: true },
  { id: "rank", theme: "bg-[#0C0C0E] text-white", dark: true },
  { id: "share", theme: "bg-[#0C0C0E] text-white", dark: true },
] as const;

const HEATMAP_CELL_CLASS = [
  "bg-[#1A1A1E]",
  "bg-[#14532D]",
  "bg-[#16A34A]",
  "bg-[#22C55E]",
  "bg-[#4ADE80] shadow-[0_0_5px_rgba(74,222,128,0.55)]",
] as const;

export function openAnnualReportDialog() {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent(OPEN_ANNUAL_REPORT_EVENT));
}

function readSessionDismissed(): boolean {
  try {
    return typeof window !== "undefined" && window.sessionStorage.getItem(SESSION_DISMISS_KEY) === "1";
  } catch {
    return false;
  }
}

function writeSessionDismissed(dismissed: boolean) {
  try {
    if (typeof window === "undefined") return;
    if (dismissed) {
      window.sessionStorage.setItem(SESSION_DISMISS_KEY, "1");
    } else {
      window.sessionStorage.removeItem(SESSION_DISMISS_KEY);
    }
  } catch {
    // Ignore storage quota/security errors.
  }
}

export function AnnualReportDialog() {
  const { liveT, isEn } = useLiveTranslation();
  const [open, setOpen] = React.useState(false);
  const [loading, setLoading] = React.useState(false);
  const [refreshing, setRefreshing] = React.useState(false);
  const [markingSeen, setMarkingSeen] = React.useState(false);
  const [error, setError] = React.useState("");
  const [report, setReport] = React.useState<AnnualReport | null>(null);
  const [step, setStep] = React.useState(0);
  const [skin, setSkin] = React.useState<AnnualCardSkin>("pop");
  const [ratio, setRatio] = React.useState<AnnualCardRatio>("wide");
  const [logoImg, setLogoImg] = React.useState<HTMLImageElement | null>(null);
  const [copiedMd, setCopiedMd] = React.useState(false);

  const loadReport = React.useCallback(async (forceRefresh = false): Promise<AnnualReport | null> => {
    if (forceRefresh) setRefreshing(true);
    else setLoading(true);
    setError("");
    try {
      const data = await api.annualReport(ANNUAL_REPORT_YEAR, forceRefresh);
      setReport(data);
      return data;
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return null;
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, []);

  // Strategy A auto-open: yield while legacy docker-socket-proxy host upgrade is pending.
  // Once the host upgrade finishes (docker_proxy_needs_upgrade=false), auto-open once
  // for instances with 2026 activity until the operator marks it seen.
  React.useEffect(() => {
    let alive = true;
    void Promise.all([
      api.sandboxStatus(false).catch(() => null),
      api.annualReport(ANNUAL_REPORT_YEAR, false).catch(() => null),
    ]).then(([sandboxStatus, rep]) => {
      if (!alive || !rep) return;
      setReport(rep);
      if (sandboxStatus?.docker_proxy_needs_upgrade) {
        return;
      }
      if (rep.has_data && !rep.seen && !readSessionDismissed()) {
        setStep(0);
        setOpen(true);
      }
    });
    return () => {
      alive = false;
    };
  }, []);

  // Manual open from topbar button (always opens regardless of seen/upgrade/data state).
  React.useEffect(() => {
    const onOpen = () => {
      setStep(0);
      setOpen(true);
      if (!report) {
        void loadReport(false);
      }
    };
    window.addEventListener(OPEN_ANNUAL_REPORT_EVENT, onOpen);
    return () => window.removeEventListener(OPEN_ANNUAL_REPORT_EVENT, onOpen);
  }, [report, loadReport]);

  // Preload ARTEX SVG logo when modal opens so Canvas PNG export renders crisp branding.
  React.useEffect(() => {
    if (!open || logoImg) return;
    let alive = true;
    void loadBrandLogoImage().then((img) => {
      if (alive && img) setLogoImg(img);
    });
    return () => {
      alive = false;
    };
  }, [open, logoImg]);

  // Keyboard arrow navigation while dialog is open.
  React.useEffect(() => {
    if (!open || !report?.has_data) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "ArrowRight") {
        setStep((prev) => Math.min(SCREENS.length - 1, prev + 1));
      } else if (e.key === "ArrowLeft") {
        setStep((prev) => Math.max(0, prev - 1));
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, report?.has_data]);

  const personaLabel = React.useMemo(() => {
    const code = report?.persona_code || "steady_operator";
    return liveT(`annual.persona.${code}`, { defaultValue: liveT("annual.persona.steady_operator") });
  }, [report?.persona_code, liveT]);

  const rankLabel = React.useMemo(() => {
    const tier = report?.rank_tier || "rookie";
    return liveT(`annual.rank.${tier}`, { defaultValue: liveT("annual.rank.rookie") });
  }, [report?.rank_tier, liveT]);

  const shareCardUrl = React.useMemo(() => {
    if (!open || !report?.has_data || step !== SCREENS.length - 1) return "";
    return renderAnnualShareCardDataURL(report, {
      skin,
      ratio,
      isEn,
      personaLabel,
      rankLabel,
      logoImg,
    });
  }, [open, report, step, skin, ratio, isEn, personaLabel, rankLabel, logoImg]);

  const handleMarkSeenAndClose = React.useCallback(async () => {
    if (!report || report.seen) {
      setOpen(false);
      return;
    }
    setMarkingSeen(true);
    try {
      await api.markAnnualReportSeen(report.year);
      setReport((prev) => (prev ? { ...prev, seen: true } : prev));
      writeSessionDismissed(false);
    } catch {
      writeSessionDismissed(true);
    } finally {
      setMarkingSeen(false);
      setOpen(false);
    }
  }, [report]);

  const handleRemindLater = React.useCallback(() => {
    writeSessionDismissed(true);
    setOpen(false);
  }, []);

  const handleOpenChange = React.useCallback(
    (next: boolean) => {
      if (!next) {
        // Reaching the final Share Studio screen and closing counts as read; earlier closes remind later.
        if (report?.has_data && !report.seen && step === SCREENS.length - 1) {
          void handleMarkSeenAndClose();
          return;
        }
        writeSessionDismissed(true);
      }
      setOpen(next);
    },
    [report, step, handleMarkSeenAndClose],
  );

  const handleSavePng = () => {
    if (!report) return;
    const url =
      shareCardUrl ||
      renderAnnualShareCardDataURL(report, {
        skin,
        ratio,
        isEn,
        personaLabel,
        rankLabel,
        logoImg,
      });
    downloadDataURL(url, `artex-${report.year}-wrapped-${skin}-${ratio}.png`);
    toast.success(liveT("annual.share.savedPng"));
  };

  const handleDownloadMd = () => {
    if (!report) return;
    const md = buildAnnualMarkdownSummary(report, { isEn, personaLabel, rankLabel });
    downloadTextFile(md, `artex-${report.year}-annual-report.md`);
    toast.success(liveT("annual.share.savedMd"));
  };

  const handleCopyMd = async () => {
    if (!report) return;
    const md = buildAnnualMarkdownSummary(report, { isEn, personaLabel, rankLabel });
    try {
      await navigator.clipboard.writeText(md);
      setCopiedMd(true);
      toast.success(liveT("annual.share.copiedMd"));
      window.setTimeout(() => setCopiedMd(false), 2000);
    } catch {
      toast.error(liveT("annual.share.copyFailed"));
    }
  };

  const activeScreen = SCREENS[step] ?? SCREENS[0];
  const screenTheme = report?.has_data ? activeScreen.theme : "bg-[#0C0C0E] text-white";
  const isDarkScreen = !report?.has_data || activeScreen.dark;

  const heatmapLevels = React.useMemo(() => {
    if (!report) return [];
    return buildHeatmapLevels(report, 26, 7);
  }, [report]);

  const monthlyStats = report?.rhythm.monthly ?? [];
  const maxMonthFindings = Math.max(1, ...monthlyStats.map((m) => m.findings));
  const maxMonthTotal = Math.max(1, ...monthlyStats.map((m) => m.total));

  const vulnBreakdown = React.useMemo(
    () => (report ? computeTopBreakdown(report.findings.top_vuln_classes, 5) : []),
    [report],
  );

  const hoursInfo = formatExplorationHours(report?.tasks.active_run_seconds ?? 0);
  const bestMonthNum = report?.rhythm.best_month || report?.findings.peak_month || 0;
  const bestMonthData = bestMonthNum >= 1 && bestMonthNum <= 12 ? monthlyStats[bestMonthNum - 1] : null;
  const bestWeekdayLabel =
    report && report.rhythm.best_weekday >= 0 && report.rhythm.best_weekday <= 6
      ? liveT(`annual.weekday.${report.rhythm.best_weekday}`)
      : "—";
  const peakHourLabel =
    report && report.rhythm.peak_hour >= 0 && report.rhythm.peak_hour <= 23
      ? `${String(report.rhythm.peak_hour).padStart(2, "0")}:00–${String((report.rhythm.peak_hour + 1) % 24).padStart(2, "0")}:00`
      : "—";

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        showCloseButton={false}
        className={cn(
          "overflow-hidden border-0 p-0 shadow-2xl transition-colors duration-300 sm:max-w-4xl",
          screenTheme,
        )}
      >
        <DialogTitle className="sr-only">{liveT("annual.topbarTitle")}</DialogTitle>
        <DialogDescription className="sr-only">{liveT("annual.countOnlyBadge")}</DialogDescription>

        <div className="flex min-h-[540px] flex-col justify-between p-5 sm:p-7">
          {/* Top Story Progress + Meta Header */}
          <div className="space-y-3">
            {report?.has_data ? (
              <div className="grid grid-cols-8 gap-1.5">
                {SCREENS.map((s, idx) => (
                  <button
                    key={s.id}
                    type="button"
                    aria-label={liveT(`annual.step.${s.id}`)}
                    onClick={() => setStep(idx)}
                    className={cn(
                      "h-1.5 cursor-pointer rounded-full bg-current transition-opacity",
                      idx === step && "opacity-100",
                      idx < step && "opacity-60",
                      idx > step && "opacity-20 hover:opacity-40",
                    )}
                  />
                ))}
              </div>
            ) : null}

            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 font-bold text-xs uppercase tracking-wider opacity-80">
                <SparklesIcon className="size-3.5" />
                <span>{liveT("annual.badge", { year: report?.year ?? ANNUAL_REPORT_YEAR })}</span>
                <span className="hidden rounded-full border border-current/25 px-2 py-0.5 font-semibold text-[10px] normal-case tracking-normal sm:inline-flex">
                  {liveT("annual.countOnlyBadge")}
                </span>
              </div>

              <div className="flex items-center gap-1.5">
                {report?.has_data ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={refreshing}
                    onClick={() => void loadReport(true)}
                    className={cn(
                      "h-7 gap-1 rounded-full px-2.5 text-xs",
                      isDarkScreen
                        ? "text-white/80 hover:bg-white/10 hover:text-white"
                        : "text-black/75 hover:bg-black/10 hover:text-black",
                    )}
                  >
                    <RefreshCwIcon className={cn("size-3.5", refreshing && "animate-spin")} />
                    <span className="hidden sm:inline">
                      {refreshing ? liveT("annual.refreshing") : liveT("annual.refresh")}
                    </span>
                  </Button>
                ) : null}
                <Button
                  type="button"
                  size="icon-sm"
                  variant="ghost"
                  aria-label={liveT("annual.close")}
                  onClick={() => handleOpenChange(false)}
                  className={cn(
                    "size-7 rounded-full",
                    isDarkScreen
                      ? "text-white/80 hover:bg-white/10 hover:text-white"
                      : "text-black/75 hover:bg-black/10 hover:text-black",
                  )}
                >
                  <XIcon className="size-4" />
                </Button>
              </div>
            </div>
          </div>

          {/* Center Body */}
          <div className="my-5 flex flex-1 flex-col justify-center">
            {(() => {
              if (loading && !report) {
                return (
                  <div className="flex flex-col items-center justify-center gap-3 py-16 text-center">
                    <RefreshCwIcon className="size-6 animate-spin text-[#CEFF2E]" />
                    <p className="text-sm text-zinc-300">{liveT("annual.loading", { year: ANNUAL_REPORT_YEAR })}</p>
                  </div>
                );
              }
              if (error) {
                return (
                  <div className="flex flex-col items-center justify-center gap-3 py-16 text-center">
                    <p className="font-semibold text-base text-red-400">{liveT("annual.loadError")}</p>
                    <p className="max-w-md text-xs text-zinc-400">{error}</p>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      className="border-white/20 bg-white/5 text-white hover:bg-white/15"
                      onClick={() => void loadReport(true)}
                    >
                      {liveT("common.retry")}
                    </Button>
                  </div>
                );
              }
              if (!report?.has_data) {
                return (
                  <div className="flex flex-col items-center justify-center gap-3 py-14 text-center">
                    {/* biome-ignore lint/performance/noImgElement: static export brand svg */}
                    <img src="/logo.svg" alt="ARTEX" className="size-16 rounded-2xl bg-white p-1 shadow-lg" />
                    <h3 className="font-bold text-white text-xl">
                      {liveT("annual.emptyTitle", { year: report?.year ?? ANNUAL_REPORT_YEAR })}
                    </h3>
                    <p className="max-w-md text-sm text-zinc-400">{liveT("annual.emptyDesc")}</p>
                  </div>
                );
              }
              switch (activeScreen.id) {
                case "cover":
                  return (
                    <div className="grid items-center gap-6 md:grid-cols-[1.15fr_1fr]">
                      <div className="space-y-4">
                        <div className="flex items-center gap-3">
                          {/* biome-ignore lint/performance/noImgElement: static export brand svg */}
                          <img src="/logo.svg" alt="ARTEX" className="size-14 rounded-2xl bg-white shadow-md" />
                          <span className="inline-flex items-center rounded-full bg-white px-3 py-1 font-extrabold text-[#0B0B0C] text-xs">
                            {liveT("annual.cover.activeDays", { count: report.rhythm.active_days })}
                          </span>
                        </div>
                        <div className="font-black text-6xl text-white leading-[0.95] tracking-tight sm:text-7xl">
                          {liveT("annual.cover.hero", { year: report.year })}
                        </div>
                        <p className="max-w-md text-sm text-zinc-400 leading-relaxed">
                          {liveT("annual.cover.subtitle", { year: report.year })}
                        </p>
                        {report.rhythm.first_activity_date ? (
                          <p className="font-mono text-[#CEFF2E] text-xs">
                            {liveT("annual.cover.firstDay", { date: report.rhythm.first_activity_date })}
                          </p>
                        ) : null}
                      </div>

                      <div className="rounded-2xl border border-white/10 bg-white/[0.04] p-4">
                        <p className="mb-3 font-mono text-[11px] text-zinc-400">{liveT("annual.cover.heatmapLabel")}</p>
                        <div className="grid grid-cols-[repeat(26,minmax(0,1fr))] gap-1">
                          {heatmapLevels.map((lv, idx) => (
                            <span
                              // biome-ignore lint/suspicious/noArrayIndexKey: fixed-size positional heatmap grid
                              key={idx}
                              className={cn(
                                "aspect-square rounded-[2px]",
                                HEATMAP_CELL_CLASS[lv] ?? HEATMAP_CELL_CLASS[0],
                              )}
                            />
                          ))}
                        </div>
                        <div className="mt-4 grid grid-cols-3 gap-2">
                          <div className="rounded-xl bg-white/[0.06] p-2.5">
                            <div className="text-[11px] text-zinc-400">{liveT("annual.step.findings")}</div>
                            <div className="mt-0.5 font-black font-mono text-[#CEFF2E] text-lg">
                              {formatCompactNumber(report.findings.total)}
                            </div>
                          </div>
                          <div className="rounded-xl bg-white/[0.06] p-2.5">
                            <div className="text-[11px] text-zinc-400">{liveT("annual.step.streak")}</div>
                            <div className="mt-0.5 font-black font-mono text-[#FF369B] text-lg">
                              {report.rhythm.longest_streak}d
                            </div>
                          </div>
                          <div className="rounded-xl bg-white/[0.06] p-2.5">
                            <div className="text-[11px] text-zinc-400">{liveT("annual.step.explore")}</div>
                            <div className="mt-0.5 font-black font-mono text-[#C5A3FF] text-lg">{hoursInfo.value}</div>
                          </div>
                        </div>
                      </div>
                    </div>
                  );
                case "findings":
                  return (
                    <div className="space-y-5">
                      <div>
                        <div className="font-extrabold text-xs uppercase tracking-widest opacity-75">
                          {liveT("annual.findings.eyebrow")}
                        </div>
                        <div className="mt-1 flex flex-wrap items-baseline gap-4">
                          <span className="font-black text-7xl leading-none tracking-tight sm:text-8xl">
                            {formatCompactNumber(report.findings.total)}
                          </span>
                          <span className="font-bold text-lg opacity-80">{liveT("annual.findings.headline")}</span>
                        </div>
                      </div>

                      {/* 12-month mini bar chart */}
                      <div className="space-y-1.5">
                        <div className="flex items-center justify-between font-bold text-xs opacity-75">
                          <span>{liveT("annual.findings.monthlyBars")}</span>
                          {report.findings.peak_day ? (
                            <span>
                              {liveT("annual.findings.peakDay", {
                                date: report.findings.peak_day,
                                count: report.findings.peak_day_count,
                              })}
                            </span>
                          ) : null}
                        </div>
                        <div className="grid h-24 grid-cols-12 items-end gap-2 pt-2">
                          {monthlyStats.map((m) => {
                            const pct =
                              m.findings > 0 ? Math.max(14, Math.round((m.findings / maxMonthFindings) * 100)) : 8;
                            const isPeak = m.month === report.findings.peak_month && m.findings > 0;
                            return (
                              <div key={m.month} className="flex h-full flex-col items-center justify-end gap-1">
                                <div
                                  title={`${formatMonthLabel(m.month, isEn)}: ${m.findings}`}
                                  style={{ height: `${pct}%` }}
                                  className={cn(
                                    "w-full rounded-md transition-all",
                                    isPeak ? "bg-[#0B0B0C]" : "bg-black/25",
                                  )}
                                />
                                <span className="font-bold font-mono text-[10px] opacity-75">{m.month}</span>
                              </div>
                            );
                          })}
                        </div>
                      </div>

                      <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-6">
                        {[
                          [liveT("annual.findings.critical"), report.findings.critical],
                          [liveT("annual.findings.high"), report.findings.high],
                          [liveT("annual.findings.medium"), report.findings.medium],
                          [liveT("annual.findings.low"), report.findings.low],
                          [liveT("annual.findings.confirmed"), report.findings.confirmed],
                          [liveT("annual.findings.retests"), report.findings.retests_total],
                        ].map(([label, val]) => (
                          <div key={String(label)} className="rounded-xl bg-black/10 px-3 py-2.5">
                            <div className="font-bold text-[11px] opacity-75">{label}</div>
                            <div className="mt-0.5 font-black font-mono text-2xl">
                              {formatCompactNumber(Number(val))}
                            </div>
                          </div>
                        ))}
                      </div>
                    </div>
                  );
                case "streak":
                  return (
                    <div className="space-y-6">
                      <div>
                        <div className="font-extrabold text-xs uppercase tracking-widest opacity-75">
                          {liveT("annual.streak.eyebrow")}
                        </div>
                        <div className="mt-1 flex flex-wrap items-baseline gap-3">
                          <span className="font-black text-7xl leading-none tracking-tight sm:text-8xl">
                            {report.rhythm.longest_streak}
                          </span>
                          <span className="font-extrabold text-2xl">{liveT("annual.streak.daysUnit")}</span>
                        </div>
                        {report.rhythm.streak_start && report.rhythm.streak_end ? (
                          <p className="mt-2 font-bold font-mono text-xs opacity-80">
                            {liveT("annual.streak.range", {
                              start: report.rhythm.streak_start,
                              end: report.rhythm.streak_end,
                            })}
                          </p>
                        ) : null}
                      </div>

                      <div className="grid gap-3 sm:grid-cols-3">
                        <div className="rounded-2xl bg-black/12 p-4">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.streak.activeDays")}</div>
                          <div className="mt-1 font-black font-mono text-4xl">{report.rhythm.active_days}</div>
                        </div>
                        <div className="rounded-2xl bg-black/12 p-4">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.streak.bestWeekday")}</div>
                          <div className="mt-1 font-black text-4xl">{bestWeekdayLabel}</div>
                          {report.rhythm.best_weekday_count > 0 ? (
                            <div className="mt-1 font-mono font-semibold text-xs opacity-80">
                              {liveT("annual.streak.weekdayOps", { count: report.rhythm.best_weekday_count })}
                            </div>
                          ) : null}
                        </div>
                        <div className="rounded-2xl bg-black/12 p-4">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.streak.peakHour")}</div>
                          <div className="mt-1 font-black font-mono text-3xl">{peakHourLabel}</div>
                        </div>
                      </div>
                    </div>
                  );
                case "month":
                  return (
                    <div className="space-y-5">
                      <div>
                        <div className="font-extrabold text-xs uppercase tracking-widest opacity-75">
                          {liveT("annual.month.eyebrow")}
                        </div>
                        <div className="mt-1 font-black text-6xl leading-none tracking-tight sm:text-7xl">
                          {formatMonthLabel(bestMonthNum, isEn, true)}
                        </div>
                        <p className="mt-2 font-bold text-sm opacity-80">
                          {liveT("annual.month.totalOps", { count: report.rhythm.best_month_activity })}
                        </p>
                      </div>

                      {bestMonthData ? (
                        <div className="grid grid-cols-3 gap-3">
                          <div className="rounded-2xl bg-black/10 p-3.5">
                            <div className="font-bold text-xs opacity-75">{liveT("annual.month.findings")}</div>
                            <div className="mt-1 font-black font-mono text-3xl">{bestMonthData.findings}</div>
                          </div>
                          <div className="rounded-2xl bg-black/10 p-3.5">
                            <div className="font-bold text-xs opacity-75">{liveT("annual.month.tasks")}</div>
                            <div className="mt-1 font-black font-mono text-3xl">{bestMonthData.tasks}</div>
                          </div>
                          <div className="rounded-2xl bg-black/10 p-3.5">
                            <div className="font-bold text-xs opacity-75">{liveT("annual.month.chats")}</div>
                            <div className="mt-1 font-black font-mono text-3xl">{bestMonthData.conversations}</div>
                          </div>
                        </div>
                      ) : null}

                      <div className="space-y-1.5">
                        <div className="font-bold text-xs opacity-75">{liveT("annual.month.trend")}</div>
                        <div className="grid h-24 grid-cols-12 items-end gap-2 pt-2">
                          {monthlyStats.map((m) => {
                            const pct = m.total > 0 ? Math.max(12, Math.round((m.total / maxMonthTotal) * 100)) : 8;
                            const isPeak = m.month === bestMonthNum && m.total > 0;
                            return (
                              <div key={m.month} className="flex h-full flex-col items-center justify-end gap-1">
                                <div
                                  title={`${formatMonthLabel(m.month, isEn)}: ${m.total}`}
                                  style={{ height: `${pct}%` }}
                                  className={cn("w-full rounded-md", isPeak ? "bg-[#0B0B0C]" : "bg-black/25")}
                                />
                                <span className="font-bold font-mono text-[10px] opacity-75">{m.month}</span>
                              </div>
                            );
                          })}
                        </div>
                      </div>
                    </div>
                  );
                case "explore":
                  return (
                    <div className="space-y-5">
                      <div>
                        <div className="font-extrabold text-xs uppercase tracking-widest opacity-75">
                          {liveT("annual.explore.eyebrow")}
                        </div>
                        <div className="mt-1 flex flex-wrap items-baseline gap-3">
                          <span className="font-black text-7xl leading-none tracking-tight sm:text-8xl">
                            {hoursInfo.value}
                          </span>
                          <span className="font-extrabold text-xl">{liveT("annual.explore.hoursUnit")}</span>
                        </div>
                      </div>

                      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                        <div className="rounded-2xl bg-black/12 p-3.5">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.explore.tasks")}</div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.tasks.total)} / {formatCompactNumber(report.tasks.completed)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-black/12 p-3.5">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.explore.nodes")}</div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.tasks.exploration_nodes)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-black/12 p-3.5">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.explore.assets")}</div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.assets.total)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-black/12 p-3.5">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.explore.schedules")}</div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.tasks.scheduled_tasks || report.tasks.schedules_total)}
                          </div>
                        </div>
                      </div>

                      {report.assets.by_type.length > 0 ? (
                        <div className="space-y-2">
                          <div className="font-bold text-xs opacity-75">{liveT("annual.explore.assetTypes")}</div>
                          <div className="flex flex-wrap gap-2">
                            {report.assets.by_type.map((it) => (
                              <span
                                key={it.name}
                                className="inline-flex items-center gap-2 rounded-full bg-black/15 px-3 py-1 font-bold text-xs"
                              >
                                <span>{liveT(`annual.assetType.${it.name}`, { defaultValue: it.name })}</span>
                                <span className="font-mono">{formatCompactNumber(it.count)}</span>
                              </span>
                            ))}
                          </div>
                        </div>
                      ) : null}
                    </div>
                  );
                case "arsenal":
                  return (
                    <div className="space-y-5">
                      <div>
                        <div className="font-extrabold text-white/75 text-xs uppercase tracking-widest">
                          {liveT("annual.arsenal.eyebrow")}
                        </div>
                        <div className="mt-1 flex flex-wrap items-baseline gap-3">
                          <span className="font-black text-6xl text-white leading-none tracking-tight sm:text-7xl">
                            {formatCompactNumber(report.arsenal.total_tokens)}
                          </span>
                          <span className="font-bold text-base text-white/85">
                            {liveT("annual.arsenal.tokensHeadline")}
                          </span>
                          {report.arsenal.cache_hit_rate > 0 ? (
                            <span className="rounded-full bg-[#CEFF2E] px-2.5 py-0.5 font-extrabold text-[#0B0B0C] text-xs">
                              {liveT("annual.arsenal.cacheHit", { rate: report.arsenal.cache_hit_rate })}
                            </span>
                          ) : null}
                        </div>
                      </div>

                      <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-5">
                        <div className="rounded-2xl bg-white/12 p-3">
                          <div className="font-semibold text-[11px] text-white/75">
                            {liveT("annual.arsenal.llmCalls")}
                          </div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.arsenal.llm_calls)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-white/12 p-3">
                          <div className="font-semibold text-[11px] text-white/75">
                            {liveT("annual.arsenal.toolCalls")}
                          </div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.arsenal.tool_calls_total)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-white/12 p-3">
                          <div className="font-semibold text-[11px] text-white/75">
                            {liveT("annual.arsenal.skillCalls")}
                          </div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {formatCompactNumber(report.arsenal.skill_calls_total)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-white/12 p-3">
                          <div className="font-semibold text-[11px] text-white/75">
                            {liveT("annual.arsenal.conversations")}
                          </div>
                          <div className="mt-1 font-black font-mono text-xl">
                            {formatCompactNumber(report.conversations.total)} /{" "}
                            {formatCompactNumber(report.conversations.turns)}
                          </div>
                        </div>
                        <div className="rounded-2xl bg-white/12 p-3">
                          <div className="font-semibold text-[11px] text-white/75">
                            {liveT("annual.arsenal.traffic")}
                          </div>
                          <div className="mt-1 font-black font-mono text-2xl">
                            {report.traffic.available ? formatCompactNumber(report.traffic.total_records) : "—"}
                          </div>
                        </div>
                      </div>

                      <div className="grid gap-3 sm:grid-cols-2">
                        {report.arsenal.top_tools.length > 0 ? (
                          <div className="rounded-2xl bg-black/20 p-3.5">
                            <div className="mb-2 font-bold text-white/80 text-xs">
                              {liveT("annual.arsenal.topTools")}
                            </div>
                            <div className="flex flex-wrap gap-1.5">
                              {report.arsenal.top_tools.map((tool) => (
                                <span
                                  key={tool.name}
                                  className="inline-flex items-center gap-1.5 rounded-full bg-white/15 px-2.5 py-1 font-mono text-xs"
                                >
                                  <span>{tool.name}</span>
                                  <span className="font-bold text-[#CEFF2E]">{formatCompactNumber(tool.count)}</span>
                                </span>
                              ))}
                            </div>
                          </div>
                        ) : null}

                        {report.arsenal.top_models.length > 0 ? (
                          <div className="rounded-2xl bg-black/20 p-3.5">
                            <div className="mb-2 font-bold text-white/80 text-xs">
                              {liveT("annual.arsenal.topModels")}
                            </div>
                            <div className="space-y-1.5">
                              {report.arsenal.top_models.slice(0, 3).map((m) => (
                                <div
                                  key={m.model}
                                  className="flex items-center justify-between gap-2 font-mono text-xs"
                                >
                                  <span className="truncate text-white/90">{m.model}</span>
                                  <span className="shrink-0 font-bold text-[#CEFF2E]">
                                    {formatCompactNumber(m.total_tokens)}
                                  </span>
                                </div>
                              ))}
                            </div>
                          </div>
                        ) : null}
                      </div>
                    </div>
                  );
                case "rank":
                  return (
                    <div className="space-y-6">
                      <div>
                        <div className="font-extrabold text-[#CEFF2E] text-xs uppercase tracking-widest">
                          {liveT("annual.rank.eyebrow", { year: report.year })}
                        </div>
                        <div className="mt-2 font-black text-4xl text-white tracking-tight sm:text-5xl">
                          {rankLabel} · {personaLabel}
                        </div>
                      </div>

                      <div className="space-y-3 rounded-2xl border border-white/10 bg-white/[0.04] p-5">
                        <div className="font-bold text-xs text-zinc-400">{liveT("annual.rank.vulnClasses")}</div>
                        {vulnBreakdown.length > 0 ? (
                          <>
                            <div className="flex h-5 w-full overflow-hidden rounded-full bg-zinc-800">
                              {vulnBreakdown.map((item) => (
                                <div
                                  key={item.name}
                                  style={{ width: `${item.pct}%`, backgroundColor: item.color }}
                                  className="h-full"
                                />
                              ))}
                            </div>
                            <div className="flex flex-wrap gap-x-5 gap-y-2 pt-1 text-xs text-zinc-200">
                              {vulnBreakdown.map((item) => (
                                <span key={item.name} className="inline-flex items-center gap-2 font-medium">
                                  <span className="size-2.5 rounded-xs" style={{ backgroundColor: item.color }} />
                                  <span>{item.name}</span>
                                  <span className="font-mono text-zinc-400">
                                    {item.pct}% ({formatCompactNumber(item.count)})
                                  </span>
                                </span>
                              ))}
                            </div>
                          </>
                        ) : (
                          <p className="text-xs text-zinc-500">{liveT("annual.rank.noClasses")}</p>
                        )}
                      </div>
                    </div>
                  );
                default:
                  return (
                    <div className="space-y-3.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="mr-1 font-semibold text-xs text-zinc-400">
                            {liveT("annual.share.styleLabel")}
                          </span>
                          {(["pop", "glass", "terminal"] as const).map((sk) => (
                            <button
                              key={sk}
                              type="button"
                              onClick={() => setSkin(sk)}
                              className={cn(
                                "cursor-pointer rounded-full border px-3 py-1 font-bold text-xs transition-colors",
                                skin === sk
                                  ? "border-[#CEFF2E] bg-[#CEFF2E] text-[#0B0B0C]"
                                  : "border-white/15 bg-white/5 text-zinc-300 hover:bg-white/10",
                              )}
                            >
                              {liveT(`annual.share.skin.${sk}`)}
                            </button>
                          ))}
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          {(["wide", "story"] as const).map((rt) => (
                            <button
                              key={rt}
                              type="button"
                              onClick={() => setRatio(rt)}
                              className={cn(
                                "cursor-pointer rounded-full border px-3 py-1 font-bold text-xs transition-colors",
                                ratio === rt
                                  ? "border-white bg-white text-[#0B0B0C]"
                                  : "border-white/15 bg-white/5 text-zinc-300 hover:bg-white/10",
                              )}
                            >
                              {liveT(`annual.share.ratio.${rt}`)}
                            </button>
                          ))}
                        </div>
                      </div>

                      {/* Live rendered Canvas PNG preview */}
                      <div className="flex max-h-[340px] items-center justify-center overflow-hidden rounded-2xl border border-white/10 bg-black/50 p-3">
                        {shareCardUrl ? (
                          // biome-ignore lint/performance/noImgElement: dynamic Canvas PNG data URL preview
                          <img
                            src={shareCardUrl}
                            alt={`ARTEX ${report.year} Wrapped`}
                            className="max-h-[314px] w-auto rounded-xl shadow-2xl"
                          />
                        ) : null}
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p className="flex items-center gap-1.5 text-[11px] text-zinc-400">
                          <ShieldCheckIcon className="size-3.5 shrink-0 text-emerald-400" />
                          <span>{liveT("annual.share.privacyNote")}</span>
                        </p>
                        <div className="flex flex-wrap items-center gap-2">
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            onClick={() => void handleCopyMd()}
                            className="h-8 gap-1.5 border-white/20 bg-white/5 text-white text-xs hover:bg-white/15 hover:text-white"
                          >
                            {copiedMd ? (
                              <CheckIcon className="size-3.5 text-emerald-400" />
                            ) : (
                              <CopyIcon className="size-3.5" />
                            )}
                            {liveT("annual.share.copyMd")}
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            onClick={handleDownloadMd}
                            className="h-8 gap-1.5 border-white/20 bg-white/5 text-white text-xs hover:bg-white/15 hover:text-white"
                          >
                            <FileTextIcon className="size-3.5" />
                            {liveT("annual.share.saveMd")}
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            onClick={handleSavePng}
                            className="h-8 gap-1.5 bg-[#CEFF2E] font-bold text-[#0B0B0C] text-xs hover:bg-[#d8ff59]"
                          >
                            <DownloadIcon className="size-3.5" />
                            {liveT("annual.share.savePng")}
                          </Button>
                        </div>
                      </div>
                    </div>
                  );
              }
            })()}
          </div>

          {/* Bottom Story Navigation & Seen Actions */}
          <div className="flex flex-wrap items-center justify-between gap-2 border-current/15 border-t pt-3.5">
            <div className="flex items-center gap-2">
              {report?.has_data && step > 0 ? (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => setStep((s) => Math.max(0, s - 1))}
                  className={cn(
                    "h-8 gap-1 rounded-full border border-current/30 px-3.5 font-bold text-xs",
                    isDarkScreen ? "hover:bg-white/10" : "hover:bg-black/10",
                  )}
                >
                  <ArrowLeftIcon className="size-3.5" />
                  {liveT("annual.prev")}
                </Button>
              ) : null}

              {report?.has_data && !report.seen ? (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={handleRemindLater}
                  className={cn(
                    "h-8 rounded-full px-3 text-xs opacity-75 hover:opacity-100",
                    isDarkScreen ? "hover:bg-white/10" : "hover:bg-black/10",
                  )}
                >
                  {liveT("annual.remindLater")}
                </Button>
              ) : null}
            </div>

            <div className="flex items-center gap-2">
              {(() => {
                if (!report?.has_data) {
                  return (
                    <Button
                      type="button"
                      size="sm"
                      onClick={() => setOpen(false)}
                      className="h-8 rounded-full bg-white px-4 font-bold text-[#0B0B0C] text-xs hover:bg-zinc-200"
                    >
                      {liveT("annual.close")}
                    </Button>
                  );
                }
                if (step < SCREENS.length - 1) {
                  return (
                    <Button
                      type="button"
                      size="sm"
                      onClick={() => setStep((s) => Math.min(SCREENS.length - 1, s + 1))}
                      className={cn(
                        "h-8 gap-1.5 rounded-full px-4 font-extrabold text-xs",
                        isDarkScreen
                          ? "bg-white text-[#0B0B0C] hover:bg-zinc-200"
                          : "bg-[#0B0B0C] text-white hover:bg-black/85",
                      )}
                    >
                      <span>
                        {step === 0
                          ? liveT("annual.start", { year: report.year })
                          : `${liveT("annual.next")} · ${liveT(`annual.step.${SCREENS[step + 1].id}`)}`}
                      </span>
                      <ArrowRightIcon className="size-3.5" />
                    </Button>
                  );
                }
                return (
                  <Button
                    type="button"
                    size="sm"
                    disabled={markingSeen}
                    onClick={() => void handleMarkSeenAndClose()}
                    className="h-8 rounded-full bg-white px-4 font-extrabold text-[#0B0B0C] text-xs hover:bg-zinc-200"
                  >
                    {report.seen ? liveT("annual.close") : liveT("annual.markSeen")}
                  </Button>
                );
              })()}
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
