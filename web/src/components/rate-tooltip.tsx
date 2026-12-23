"use client";

import * as React from "react";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { type UITranslate, useUITranslation } from "@/i18n/use-ui-translation";
import { e2eReference, formatTps, formatTtftMs, isLowSample, isLowSampleCount, normalizeRateStats } from "@/lib/tps";
import type { RateStats } from "@/lib/types";
import { cn } from "@/lib/utils";

export type RateScope = "global" | "profile" | "task" | "model" | "session" | "chat";

type DisclosureLine = { text: string; kind?: "label" | "warning" };

// rateDisclosureLines is the single source for both the visible/accessible
// disclosure content and the trigger's complete aria-label, so keyboard and
// screen-reader users get the same basis, coverage and caveats as hover users.
function rateDisclosureLines(ui: UITranslate, rate: RateStats, scope: RateScope, label?: string): DisclosureLine[] {
  const lines: DisclosureLine[] = [];
  if (label) lines.push({ text: label, kind: "label" });
  if (rate.samples <= 0 || rate.output_tps == null) {
    lines.push({ text: ui("overview.tpsNoSamplesReason") });
  } else if (isLowSample(rate)) {
    lines.push({ text: ui("overview.tpsTtLowSample", { samples: rate.samples }), kind: "warning" });
  }
  lines.push({ text: ui("overview.tpsTtWeighted", { weighted: formatTps(rate.output_tps) }) });
  lines.push({
    text: ui("overview.tpsTtPercentiles", { p50: formatTps(rate.p50_tps), p90: formatTps(rate.p90_tps) }),
  });
  lines.push({
    text: ui("overview.tpsTtTtft", {
      ttftSamples: rate.ttft_samples,
      ttftP50: formatTtftMs(rate.ttft_p50_ms),
      ttftP90: formatTtftMs(rate.ttft_p90_ms),
    }),
  });
  lines.push({ text: ui("overview.tpsTtSamples", { samples: rate.samples, attempts: rate.attempts }) });
  lines.push({ text: ui("overview.tpsTtSource") });
  if (scope === "global") lines.push({ text: ui("overview.tpsTtScopeGlobal") });
  if (scope === "profile") lines.push({ text: ui("overview.tpsTtScopeProfile") });
  if (scope === "task") lines.push({ text: ui("overview.tpsTtScopeTask") });
  if (scope === "model") lines.push({ text: ui("overview.tpsTtScopeModel") });
  if (scope === "session") lines.push({ text: ui("overview.tpsTtScopeSession") });
  if (scope === "chat") lines.push({ text: ui("overview.tpsTtScopeChat") });
  const e2e = e2eReference(rate);
  if (e2e) {
    const detail =
      e2e.kind === "upgraded"
        ? ui("overview.tpsE2eUpgraded", { value: formatTps(e2e.value), samples: e2e.samples })
        : ui("overview.tpsE2eAllTime", { value: formatTps(e2e.value), samples: e2e.samples });
    lines.push({ text: `${ui("overview.tpsE2eLabel")}：${detail}` });
  }
  return lines;
}

// RateTooltipContent is the complete speed disclosure shared by every TPS
// display: basis, low-confidence warning, weighted aggregate, per-call
// percentiles, independent TTFT, qualification, coverage (samples / attempts),
// source and scope caveats.
export function RateTooltipContent({
  rate,
  scope,
  label,
}: {
  rate?: Partial<RateStats> | null;
  scope: RateScope;
  label?: string;
}) {
  const { ui } = useUITranslation();
  const lines = React.useMemo(
    () => rateDisclosureLines(ui, normalizeRateStats(rate), scope, label),
    [ui, rate, scope, label],
  );
  return (
    <div className="flex flex-col gap-1 text-left text-[11px] leading-relaxed">
      {lines.map((line, index) => (
        <div
          key={`${index}-${line.text}`}
          className={cn(
            line.kind === "label" && "mb-0.5 text-xs font-semibold",
            line.kind === "warning" && "font-semibold text-amber-300",
          )}
        >
          {line.text}
        </div>
      ))}
    </div>
  );
}

// LowSampleBadge is the visible low-confidence warning shown next to the main
// speed value whenever 0 < samples < 5. It is display-only: the metric, its
// qualification and thresholds are unchanged.
export function LowSampleBadge({
  samples,
  className,
  short = false,
}: {
  samples: number | null | undefined;
  className?: string;
  short?: boolean;
}) {
  const { ui } = useUITranslation();
  if (!isLowSampleCount(samples)) return null;
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center rounded border border-amber-500/40 bg-amber-500/15 px-1.5 py-0.5 text-[10px] leading-none font-medium text-amber-700 dark:text-amber-300",
        className,
      )}
    >
      {short
        ? ui("overview.tpsLowSampleShort")
        : ui("overview.tpsLowSample", { samples: samples as number })}
    </span>
  );
}

// RateTooltip is a self-contained accessible disclosure.
// - Trigger is a real <button>: Tab reaches it, focus-visible opens the panel,
//   and its complete aria-label carries the whole basis/coverage text.
// - Hover opens it without stealing focus; moving into the panel keeps it open.
// - Click/tap toggles it, so touch users and keyboard users (Enter/Space after
//   Escape) can open it too; Escape and outside interaction close it.
export function RateTooltip({
  rate,
  scope,
  label,
  side = "top",
  align = "center",
  triggerClassName,
  children,
}: {
  rate?: Partial<RateStats> | null;
  scope: RateScope;
  label?: string;
  side?: "top" | "right" | "bottom" | "left";
  align?: "start" | "center" | "end";
  triggerClassName?: string;
  children: React.ReactNode;
}) {
  const { ui } = useUITranslation();
  const normalized = normalizeRateStats(rate);
  const lines = React.useMemo(
    () => rateDisclosureLines(ui, normalized, scope, label),
    [ui, normalized, scope, label],
  );
  const ariaLabel = React.useMemo(() => lines.map((line) => line.text).join(" "), [lines]);
  const [open, setOpen] = React.useState(false);
  const contentId = React.useId();
  const closeTimer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const pointerDown = React.useRef(false);

  const cancelClose = React.useCallback(() => {
    if (closeTimer.current) {
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  }, []);
  const scheduleClose = React.useCallback(() => {
    cancelClose();
    closeTimer.current = setTimeout(() => setOpen(false), 140);
  }, [cancelClose]);
  React.useEffect(() => cancelClose, [cancelClose]);

  const handleOpenChange = React.useCallback(
    (next: boolean) => {
      cancelClose();
      setOpen(next);
    },
    [cancelClose],
  );
  const isHoverPointer = (event: React.PointerEvent) => event.pointerType !== "touch";

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={ariaLabel}
          aria-expanded={open}
          aria-controls={open ? contentId : undefined}
          aria-describedby={open ? contentId : undefined}
          className={cn(
            "inline-flex max-w-full cursor-help appearance-none items-center rounded-sm border-0 bg-transparent p-0 text-left align-top font-[inherit] leading-[inherit] text-inherit focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-500",
            triggerClassName ?? "items-center",
          )}
          onPointerEnter={(event) => {
            if (!isHoverPointer(event)) return;
            cancelClose();
            setOpen(true);
          }}
          onPointerLeave={(event) => {
            if (!isHoverPointer(event)) return;
            scheduleClose();
          }}
          onPointerDown={() => {
            pointerDown.current = true;
            window.setTimeout(() => {
              pointerDown.current = false;
            }, 0);
          }}
          onFocus={(event) => {
            if (pointerDown.current) return;
            let keyboard = true;
            try {
              keyboard = event.currentTarget.matches(":focus-visible");
            } catch {
              // Older engines without :focus-visible: treat focus as keyboard.
            }
            if (!keyboard) return;
            cancelClose();
            setOpen(true);
          }}
          onBlur={(event) => {
            // Tabbing away (relatedTarget set) closes; pointer interaction outside
            // is handled by Radix's dismissable layer, and clicks/taps inside the
            // panel must not close it before they can scroll/read it.
            if (event.relatedTarget) scheduleClose();
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              cancelClose();
              setOpen(false);
            }
          }}
        >
          {children}
        </button>
      </PopoverTrigger>
      <PopoverContent
        id={contentId}
        role="tooltip"
        side={side}
        align={align}
        sideOffset={8}
        onOpenAutoFocus={(event) => event.preventDefault()}
        onCloseAutoFocus={(event) => event.preventDefault()}
        onPointerEnter={(event) => {
          if (!isHoverPointer(event)) return;
          cancelClose();
          setOpen(true);
        }}
        onPointerLeave={(event) => {
          if (!isHoverPointer(event)) return;
          scheduleClose();
        }}
        className="block max-h-[70vh] w-auto max-w-sm overflow-y-auto bg-foreground p-3 text-[11px] leading-relaxed text-background shadow-lg ring-0"
      >
        <RateTooltipContent rate={normalized} scope={scope} label={label} />
      </PopoverContent>
    </Popover>
  );
}

// RateSummaryRow is the compact, dashboard-style TPS display used inside the
// existing token cards: label + weighted tok/s only (plus a small low-sample
// hint when relevant). All diagnostics stay in the accessible hover/tap popover
// so the speed metric does not dominate the original token cards.
export function RateSummaryRow({
  rate,
  scope,
  label,
  className,
}: {
  rate?: Partial<RateStats> | null;
  scope: RateScope;
  label?: string;
  className?: string;
}) {
  const { ui } = useUITranslation();
  const normalized = normalizeRateStats(rate);
  const hasSpeed = normalized.samples > 0 && normalized.output_tps != null;
  return (
    <RateTooltip
      rate={normalized}
      scope={scope}
      label={label}
      side="top"
      align="end"
      triggerClassName="w-full"
    >
      <span
        className={cn(
          "flex w-full items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2 text-[10px]",
          className,
        )}
      >
        <span className="text-muted-foreground">{ui("overview.tpsTitle")}</span>
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span
            className={cn(
              "font-semibold tabular-nums underline decoration-dotted underline-offset-2",
              hasSpeed ? "text-cyan-700 dark:text-cyan-300" : "text-muted-foreground",
            )}
          >
            {hasSpeed ? formatTps(normalized.output_tps) : "—"}
          </span>
          {hasSpeed && <span className="text-[9px] font-normal text-muted-foreground">tok/s</span>}
          <LowSampleBadge samples={normalized.samples} short className="px-1 py-0 text-[9px]" />
        </span>
      </span>
    </RateTooltip>
  );
}
