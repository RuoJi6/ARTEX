"use client";

import * as React from "react";

import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useUITranslation } from "@/i18n/use-ui-translation";
import { formatTtftMs, isLowSampleCount, normalizeRateStats, ttftAvgMs } from "@/lib/tps";
import type { RateStats } from "@/lib/types";
import { cn } from "@/lib/utils";

// LowSampleBadge is the small visible low-confidence hint shown next to the
// speed value whenever 0 < samples < 5. "samples" are qualified speed calls
// (not sessions/conversations). It is display-only and does not change the
// metric or its qualification. The badge is visible in the row (not inside the
// TTFT-only disclosure), and is used only while 0 < samples < 5.
export function LowSampleBadge({
  samples,
  className,
}: {
  samples: number | null | undefined;
  className?: string;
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
      {ui("overview.tpsLowSampleShort")}
    </span>
  );
}

// RateTooltip is the minimal speed companion: its only hover/focus/click/tap
// content is one line — average TTFT to first output from `ttft_avg_ms`.
// It uses the same project Tooltip primitive/content as the token metrics hint
// (same dark surface, 12px text, arrow, default top placement) so every inline
// metric in a row gets the same hover-hint treatment.
//
// Interaction is controlled: Radix only contributes its content layer
// (dismiss on pointer-down outside / Escape) while this component owns
// opening. Radix's automatic hover/click handlers would otherwise close on
// pointer-down and reopen on click (flicker), or open immediately next to
// another tooltip whose grace area hasn't ended yet. Mouse hover opens after
// a short delay, click/tap toggles (using the state captured at pointer-down,
// so the synthetic focus from touch cannot flip a tap closed), keyboard focus
// opens and Enter closes/reopens.
// When the field is absent/null or there are no TTFT samples, children render
// as a plain non-interactive element (no overlay, no tab stop).
export function RateTooltip({
  rate,
  triggerClassName,
  children,
}: {
  rate?: Partial<RateStats> | null;
  triggerClassName?: string;
  children: React.ReactNode;
}) {
  const { ui } = useUITranslation();
  const avgMs = ttftAvgMs(normalizeRateStats(rate));
  const label = avgMs == null ? "" : ui("overview.tpsTtftAvg", { value: formatTtftMs(avgMs) });
  const [open, setOpen] = React.useState(false);
  const openRef = React.useRef(false);
  openRef.current = open;
  const closeTimer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const openTimer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const pointerDown = React.useRef(false);
  const wasOpenOnPointerDown = React.useRef(false);

  const cancelClose = React.useCallback(() => {
    if (closeTimer.current) {
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  }, []);
  const cancelOpen = React.useCallback(() => {
    if (openTimer.current) {
      clearTimeout(openTimer.current);
      openTimer.current = null;
    }
  }, []);
  const scheduleClose = React.useCallback(() => {
    cancelClose();
    closeTimer.current = setTimeout(() => setOpen(false), 140);
  }, [cancelClose]);
  React.useEffect(
    () => () => {
      cancelClose();
      cancelOpen();
    },
    [cancelClose, cancelOpen],
  );
  const handleOpenChange = React.useCallback(
    (next: boolean) => {
      // Radix's automatic trigger handlers call onOpenChange(true) on hover,
      // focus and synthesized touch focus. Opening is owned by the handlers
      // below; only dismissals (outside pointer-down, Escape, its own leave)
      // may close from Radix.
      if (next) return;
      cancelOpen();
      cancelClose();
      setOpen(false);
    },
    [cancelClose, cancelOpen],
  );
  const isHoverPointer = (event: React.PointerEvent) => event.pointerType !== "touch";

  if (avgMs == null) {
    return (
      <span className={cn("inline-flex max-w-full align-top", triggerClassName ?? "items-center")}>
        {children}
      </span>
    );
  }

  // Delay 0 overrides a surrounding 300ms TooltipProvider (Sessions uses
  // one): opening is owned by the timer below, and leaving Radix's own
  // delayed-open timer pending while we open would make it close again
  // ~300ms after pointer-enter.
  return (
    <Tooltip open={open} onOpenChange={handleOpenChange} delayDuration={0}>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={label}
          className={cn(
            "inline-flex max-w-full cursor-help appearance-none items-center rounded-sm border-0 bg-transparent p-0 text-left align-top font-[inherit] leading-[inherit] text-inherit focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-500",
            triggerClassName ?? "items-center",
          )}
          onPointerEnter={(event) => {
            if (!isHoverPointer(event)) return;
            cancelClose();
            cancelOpen();
            // Short delay lets an adjacent native tooltip finish its own
            // grace-close first (prevents two visible bubbles for a frame).
            openTimer.current = setTimeout(() => {
              openTimer.current = null;
              setOpen(true);
            }, 120);
          }}
          onPointerLeave={(event) => {
            if (!isHoverPointer(event)) return;
            cancelOpen();
            scheduleClose();
          }}
          onPointerDown={() => {
            wasOpenOnPointerDown.current = openRef.current;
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
            cancelOpen();
            cancelClose();
            setOpen(true);
          }}
          onBlur={(event) => {
            if (event.relatedTarget) {
              cancelOpen();
              scheduleClose();
            }
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              cancelOpen();
              cancelClose();
              setOpen(false);
            }
          }}
          onClick={(event) => {
            event.preventDefault();
            cancelOpen();
            cancelClose();
            // Keyboard activation (detail 0) toggles the current state; pointer
            // activation toggles the state captured before pointer-down, because
            // Radix already closed an open tooltip on that pointer-down.
            const next = event.detail === 0 ? !openRef.current : !wasOpenOnPointerDown.current;
            setOpen(next);
          }}
        >
          {children}
        </button>
      </TooltipTrigger>
      <TooltipContent
        onPointerEnter={(event) => {
          if (!isHoverPointer(event)) return;
          cancelOpen();
          cancelClose();
          setOpen(true);
        }}
        onPointerLeave={(event) => {
          if (!isHoverPointer(event)) return;
          cancelOpen();
          scheduleClose();
        }}
      >
        {label}
      </TooltipContent>
    </Tooltip>
  );
}
