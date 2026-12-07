import type { AnnualNamedCount, AnnualReport } from "@/lib/types";

export type AnnualCardSkin = "pop" | "glass" | "terminal";
export type AnnualCardRatio = "wide" | "story";

const SEGMENT_COLORS = ["#CEFF2E", "#FF369B", "#C5A3FF", "#FF5514", "#1E3BFF", "#38BDF8"] as const;

const EN_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const EN_MONTHS_FULL = [
  "January",
  "February",
  "March",
  "April",
  "May",
  "June",
  "July",
  "August",
  "September",
  "October",
  "November",
  "December",
];
const ZH_MONTHS = ["1 月", "2 月", "3 月", "4 月", "5 月", "6 月", "7 月", "8 月", "9 月", "10 月", "11 月", "12 月"];

export function formatMonthLabel(month: number, isEn: boolean, full = false): string {
  if (month < 1 || month > 12) return "—";
  if (isEn) return full ? EN_MONTHS_FULL[month - 1] : EN_MONTHS[month - 1];
  return ZH_MONTHS[month - 1];
}

export function formatCompactNumber(value: number): string {
  const n = Number.isFinite(value) ? value : 0;
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2).replace(/\.?0+$/, "")}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (n >= 10_000) return `${(n / 1_000).toFixed(1).replace(/\.0$/, "")}k`;
  return Math.round(n).toLocaleString("en-US");
}

export function formatExplorationHours(activeRunSeconds: number): { value: string; hours: number } {
  const sec = Math.max(0, activeRunSeconds || 0);
  const hours = sec / 3600;
  if (hours >= 10) {
    return { value: `${Math.round(hours).toLocaleString("en-US")}h`, hours: Math.round(hours) };
  }
  if (hours >= 1) {
    const rounded = Math.round(hours * 10) / 10;
    return { value: `${rounded}h`, hours: rounded };
  }
  const mins = Math.round(sec / 60);
  if (mins > 0) return { value: `${mins}m`, hours: 0 };
  return { value: "0h", hours: 0 };
}

export function buildHeatmapLevels(report: AnnualReport, cols: number, rows: number): number[] {
  const totalCells = cols * rows;
  const cells = new Array<number>(totalCells).fill(0);
  const daily = report.rhythm.daily_heatmap;
  if (daily.length === 0) return cells;

  const yearStart = Date.UTC(report.year, 0, 1);
  const msPerDay = 86_400_000;
  const maxDayIndex = 366;

  // Bucket each day of the year into totalCells slots and take max intensity per bucket.
  const bucketTotals = new Array<number>(totalCells).fill(0);
  let maxVal = 0;
  for (const item of daily) {
    if (!item.date || item.count <= 0) continue;
    const parts = item.date.split("-").map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) continue;
    const dayOffset = Math.floor((Date.UTC(parts[0], parts[1] - 1, parts[2]) - yearStart) / msPerDay);
    if (dayOffset < 0 || dayOffset > maxDayIndex) continue;
    const slot = Math.min(totalCells - 1, Math.floor((dayOffset / maxDayIndex) * totalCells));
    bucketTotals[slot] += item.count;
    if (bucketTotals[slot] > maxVal) maxVal = bucketTotals[slot];
  }
  if (maxVal <= 0) return cells;

  for (let i = 0; i < totalCells; i++) {
    const v = bucketTotals[i];
    if (v <= 0) {
      cells[i] = 0;
    } else {
      const ratio = v / maxVal;
      if (ratio >= 0.75) cells[i] = 4;
      else if (ratio >= 0.5) cells[i] = 3;
      else if (ratio >= 0.25) cells[i] = 2;
      else cells[i] = 1;
    }
  }
  return cells;
}

export function computeTopBreakdown(
  items: AnnualNamedCount[],
  limit = 5,
): Array<{ name: string; count: number; pct: number; color: string }> {
  const top = items.filter((it) => it.count > 0).slice(0, limit);
  const sum = top.reduce((acc, it) => acc + it.count, 0);
  if (sum <= 0) return [];
  return top.map((it, idx) => ({
    name: it.name || "Other",
    count: it.count,
    pct: Math.max(1, Math.round((it.count / sum) * 100)),
    color: SEGMENT_COLORS[idx % SEGMENT_COLORS.length],
  }));
}

export function loadBrandLogoImage(): Promise<HTMLImageElement | null> {
  if (typeof window === "undefined") return Promise.resolve(null);
  const { promise, resolve } = Promise.withResolvers<HTMLImageElement | null>();
  const img = new Image();
  img.crossOrigin = "anonymous";
  let settled = false;
  const done = (val: HTMLImageElement | null) => {
    if (settled) return;
    settled = true;
    resolve(val);
  };
  const timer = window.setTimeout(() => done(null), 2000);
  img.onload = () => {
    window.clearTimeout(timer);
    done(img);
  };
  img.onerror = () => {
    window.clearTimeout(timer);
    done(null);
  };
  img.src = "/logo.svg";
  return promise;
}

function roundRectPath(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const rr = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + rr, y);
  ctx.arcTo(x + w, y, x + w, y + h, rr);
  ctx.arcTo(x + w, y + h, x, y + h, rr);
  ctx.arcTo(x, y + h, x, y, rr);
  ctx.arcTo(x, y, x + w, y, rr);
  ctx.closePath();
}

function drawLogoBadge(
  ctx: CanvasRenderingContext2D,
  logoImg: HTMLImageElement | null | undefined,
  x: number,
  y: number,
  size: number,
  radius: number,
) {
  ctx.save();
  roundRectPath(ctx, x, y, size, size, radius);
  ctx.fillStyle = "#FFFFFF";
  ctx.fill();
  ctx.clip();
  if (logoImg?.complete && logoImg.naturalWidth > 0) {
    ctx.drawImage(logoImg, x, y, size, size);
  } else {
    ctx.fillStyle = "#6B34DB";
    ctx.fillRect(x, y, size, size);
    ctx.fillStyle = "#FFFFFF";
    ctx.font = `900 ${Math.round(size * 0.56)}px -apple-system, BlinkMacSystemFont, sans-serif`;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText("A", x + size / 2, y + size / 2 + 2);
    ctx.textAlign = "start";
    ctx.textBaseline = "alphabetic";
  }
  ctx.restore();
}

function drawMiniHeatmap(
  ctx: CanvasRenderingContext2D,
  levels: number[],
  x: number,
  y: number,
  cols: number,
  rows: number,
  cellSize: number,
  gap: number,
  palette: [string, string, string, string, string],
) {
  for (let i = 0; i < cols * rows; i++) {
    const col = i % cols;
    const row = Math.floor(i / cols);
    const lv = levels[i] ?? 0;
    roundRectPath(ctx, x + col * (cellSize + gap), y + row * (cellSize + gap), cellSize, cellSize, 2);
    ctx.fillStyle = palette[lv] ?? palette[0];
    ctx.fill();
  }
}

export interface RenderAnnualCardOptions {
  skin: AnnualCardSkin;
  ratio: AnnualCardRatio;
  isEn: boolean;
  personaLabel: string;
  rankLabel: string;
  logoImg?: HTMLImageElement | null;
}

/**
 * Renders a 2x Retina PNG data URL strictly from aggregate count data using
 * native Canvas 2D (no external libraries, immune to Tailwind v4 oklch issues).
 */
export function renderAnnualShareCardDataURL(report: AnnualReport, opts: RenderAnnualCardOptions): string {
  const { skin, ratio, isEn, personaLabel, rankLabel, logoImg } = opts;
  const W = ratio === "wide" ? 1200 : 900;
  const H = ratio === "wide" ? 675 : 1360;
  const scale = 2;

  const canvas = document.createElement("canvas");
  canvas.width = W * scale;
  canvas.height = H * scale;
  const ctx = canvas.getContext("2d");
  if (!ctx) return "";
  ctx.scale(scale, scale);

  const fontSans = `-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif`;
  const fontHeavy = `"Arial Black", "SF Pro Display", -apple-system, BlinkMacSystemFont, "PingFang SC", sans-serif`;
  const fontMono = `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace`;

  // Background per skin
  if (skin === "pop") {
    ctx.fillStyle = "#0D0D0E";
    ctx.fillRect(0, 0, W, H);
  } else if (skin === "glass") {
    const g = ctx.createLinearGradient(0, 0, W, H);
    g.addColorStop(0, "#171429");
    g.addColorStop(0.5, "#0B1120");
    g.addColorStop(1, "#071B1E");
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, W, H);

    const orb1 = ctx.createRadialGradient(W * 0.84, H * 0.14, 10, W * 0.84, H * 0.14, 340);
    orb1.addColorStop(0, "rgba(197, 163, 255, 0.24)");
    orb1.addColorStop(1, "rgba(197, 163, 255, 0)");
    ctx.fillStyle = orb1;
    ctx.fillRect(0, 0, W, H);

    const orb2 = ctx.createRadialGradient(W * 0.18, H * 0.82, 10, W * 0.18, H * 0.82, 300);
    orb2.addColorStop(0, "rgba(56, 189, 248, 0.18)");
    orb2.addColorStop(1, "rgba(56, 189, 248, 0)");
    ctx.fillStyle = orb2;
    ctx.fillRect(0, 0, W, H);
  } else {
    ctx.fillStyle = "#070B08";
    ctx.fillRect(0, 0, W, H);
    ctx.strokeStyle = "rgba(34, 197, 94, 0.08)";
    ctx.lineWidth = 1;
    for (let x = 0; x < W; x += 28) {
      ctx.beginPath();
      ctx.moveTo(x, 0);
      ctx.lineTo(x, H);
      ctx.stroke();
    }
    for (let y = 0; y < H; y += 28) {
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(W, y);
      ctx.stroke();
    }
  }

  // Tile palette per skin
  const SKIN_PALETTES: Record<AnnualCardSkin, { fills: string[]; borders: string[]; text: string[]; sub: string[] }> = {
    pop: {
      fills: ["#CEFF2E", "#FF369B", "#C5A3FF", "#FF5514", "#1E3BFF"],
      borders: ["transparent", "transparent", "transparent", "transparent", "transparent"],
      text: ["#0B0B0C", "#0B0B0C", "#0B0B0C", "#0B0B0C", "#FFFFFF"],
      sub: [
        "rgba(11,11,12,0.72)",
        "rgba(11,11,12,0.72)",
        "rgba(11,11,12,0.72)",
        "rgba(11,11,12,0.72)",
        "rgba(255,255,255,0.82)",
      ],
    },
    glass: {
      fills: [
        "rgba(255,255,255,0.08)",
        "rgba(255,255,255,0.08)",
        "rgba(255,255,255,0.08)",
        "rgba(255,255,255,0.08)",
        "rgba(255,255,255,0.08)",
      ],
      borders: Array(5).fill("rgba(255,255,255,0.16)"),
      text: ["#E2FF66", "#FF7AC2", "#D8C2FF", "#FF9A6C", "#7DD3FC"],
      sub: Array(5).fill("#CBD5E1"),
    },
    terminal: {
      fills: [
        "rgba(16,185,129,0.09)",
        "rgba(16,185,129,0.07)",
        "rgba(16,185,129,0.07)",
        "rgba(16,185,129,0.07)",
        "rgba(16,185,129,0.09)",
      ],
      borders: Array(5).fill("rgba(52,211,153,0.34)"),
      text: ["#4ADE80", "#4ADE80", "#86EFAC", "#4ADE80", "#34D399"],
      sub: Array(5).fill("#6EE7B7"),
    },
  };
  const { fills: tileFills, borders: tileBorders, text: tileText, sub: tileSub } = SKIN_PALETTES[skin];
  const heatPalette: [string, string, string, string, string] =
    skin === "terminal"
      ? ["#0F1F14", "#14532D", "#16A34A", "#22C55E", "#4ADE80"]
      : ["#1A1A1E", "#14532D", "#16A34A", "#22C55E", "#4ADE80"];

  const findingsTotal = formatCompactNumber(report.findings.total);
  const streakVal = String(report.rhythm.longest_streak || 0);
  const bestMonthVal = formatMonthLabel(report.rhythm.best_month || report.findings.peak_month, isEn, false);
  const hoursInfo = formatExplorationHours(report.tasks.active_run_seconds);
  const tokensVal = formatCompactNumber(report.arsenal.total_tokens);
  const activeDaysPill = isEn ? `${report.rhythm.active_days} Active Days` : `活跃 ${report.rhythm.active_days} 天`;

  const monthlyFindings = report.rhythm.monthly.map((m) => m.findings);
  const maxMonthFinding = Math.max(1, ...monthlyFindings);
  let peakMonthIdx = -1;
  let peakMonthVal = 0;
  monthlyFindings.forEach((v, idx) => {
    if (v > peakMonthVal) {
      peakMonthVal = v;
      peakMonthIdx = idx;
    }
  });

  // Breakdown strip: prefer top_vuln_classes, fallback to severity counts
  let breakdown = computeTopBreakdown(report.findings.top_vuln_classes, 5);
  let breakdownTitle = isEn ? "TOP VULN CLASSES" : "高频漏洞类型";
  if (breakdown.length === 0) {
    breakdownTitle = isEn ? "ASSET BREAKDOWN" : "覆盖资产分布";
    breakdown = computeTopBreakdown(report.assets.by_type, 5);
  }

  const drawTile = (idx: number, x: number, y: number, w: number, h: number, r: number) => {
    roundRectPath(ctx, x, y, w, h, r);
    ctx.fillStyle = tileFills[idx];
    ctx.fill();
    if (tileBorders[idx] !== "transparent") {
      ctx.strokeStyle = tileBorders[idx];
      ctx.lineWidth = 1.5;
      ctx.stroke();
    }
  };

  if (ratio === "wide") {
    // ===== WIDE 1200x675 (GitHubWrapped Layout) =====
    drawLogoBadge(ctx, logoImg, 44, 44, 72, 18);

    // Active days pill
    roundRectPath(ctx, 130, 62, 168, 36, 18);
    ctx.fillStyle = skin === "terminal" ? "rgba(74, 222, 128, 0.16)" : "#F4F4F5";
    ctx.fill();
    if (skin === "terminal") {
      ctx.strokeStyle = "rgba(74, 222, 128, 0.45)";
      ctx.lineWidth = 1.2;
      ctx.stroke();
    }
    ctx.fillStyle = skin === "terminal" ? "#4ADE80" : "#0B0B0C";
    ctx.font = `800 15px ${fontSans}`;
    ctx.fillText(activeDaysPill, 146, 86);

    // Big Hero "My 2026"
    ctx.fillStyle = skin === "terminal" ? "#4ADE80" : "#F8FAFC";
    ctx.font = `900 84px ${fontHeavy}`;
    ctx.fillText("My", 44, 232);
    ctx.fillText(String(report.year), 44, 316);

    ctx.fillStyle = skin === "terminal" ? "#6EE7B7" : "#A1A1AA";
    ctx.font = `700 20px ${fontSans}`;
    ctx.fillText(`@ARTEX · ${personaLabel}`, 44, 362);

    // Mini 26x7 yearly heatmap
    const heatLevels = buildHeatmapLevels(report, 26, 7);
    drawMiniHeatmap(ctx, heatLevels, 44, 444, 26, 7, 10, 3, heatPalette);

    // Bottom left brand watermark
    roundRectPath(ctx, 44, 594, 14, 14, 3);
    ctx.fillStyle = skin === "terminal" ? "#4ADE80" : "#FFFFFF";
    ctx.fill();
    ctx.fillStyle = skin === "terminal" ? "#86EFAC" : "#E4E4E7";
    ctx.font = `700 16px ${fontMono}`;
    ctx.fillText(`ARTEX ${report.year} WRAPPED`, 68, 607);

    ctx.fillStyle = "#71717A";
    ctx.font = `600 12px ${fontMono}`;
    ctx.fillText("COUNT-ONLY · ZERO SENSITIVE DATA", 44, 634);

    // Right Bento Grid (rx=416, total width=740)
    const rx = 416;

    // 1. Lime Hero: Findings + 12-month bars
    drawTile(0, rx, 44, 456, 250, 26);
    ctx.fillStyle = tileSub[0];
    ctx.font = `800 15px ${fontSans}`;
    ctx.fillText(isEn ? "FINDINGS" : "发现漏洞", rx + 26, 80);

    ctx.fillStyle = tileText[0];
    ctx.font = `900 76px ${fontHeavy}`;
    ctx.fillText(findingsTotal, rx + 26, 166);

    const barBaseY = 270;
    for (let i = 0; i < 12; i++) {
      const val = monthlyFindings[i] ?? 0;
      const bh = val > 0 ? Math.max(10, Math.round((val / maxMonthFinding) * 70)) : 6;
      const bx = rx + 26 + i * 34;
      roundRectPath(ctx, bx, barBaseY - bh, 26, bh, 5);
      if (i === peakMonthIdx && val > 0) {
        ctx.fillStyle = skin === "pop" ? "#0B0B0C" : "#CEFF2E";
      } else {
        ctx.fillStyle = skin === "pop" ? "rgba(11,11,12,0.28)" : "rgba(255,255,255,0.22)";
      }
      ctx.fill();
    }

    // 2. Pink: Streak
    drawTile(1, rx + 474, 44, 266, 250, 26);
    ctx.fillStyle = tileSub[1];
    ctx.font = `800 15px ${fontSans}`;
    ctx.fillText(isEn ? "STREAK" : "连续活跃", rx + 500, 80);
    ctx.fillStyle = tileText[1];
    ctx.font = `900 84px ${fontHeavy}`;
    ctx.fillText(streakVal, rx + 500, 198);
    ctx.fillStyle = tileSub[1];
    ctx.font = `800 19px ${fontSans}`;
    ctx.fillText(isEn ? "days in a row" : "天连击记录", rx + 500, 240);

    // Row 2: 3 equal blocks (y=312, h=180)
    const y2 = 312;
    const bw = 234;

    // 3. Purple: Best Month
    drawTile(2, rx, y2, bw, 180, 26);
    ctx.fillStyle = tileSub[2];
    ctx.font = `800 14px ${fontSans}`;
    ctx.fillText(isEn ? "BEST MONTH" : "最高产月份", rx + 24, y2 + 36);
    ctx.fillStyle = tileText[2];
    ctx.font = `900 44px ${fontHeavy}`;
    ctx.fillText(bestMonthVal, rx + 24, y2 + 128);

    // 4. Orange: Exploration Hours
    drawTile(3, rx + 253, y2, bw, 180, 26);
    ctx.fillStyle = tileSub[3];
    ctx.font = `800 14px ${fontSans}`;
    ctx.fillText(isEn ? "EXPLORE HOURS" : "探索时长", rx + 277, y2 + 36);
    ctx.fillStyle = tileText[3];
    ctx.font = `900 44px ${fontHeavy}`;
    ctx.fillText(hoursInfo.value, rx + 277, y2 + 128);

    // 5. Blue: LLM Tokens (or Tasks if 0 tokens)
    const showTokens = report.arsenal.total_tokens > 0;
    let fifthLabel = isEn ? "TASKS RUN" : "累计任务";
    if (showTokens) fifthLabel = isEn ? "LLM TOKENS" : "算力消耗";
    drawTile(4, rx + 506, y2, bw, 180, 26);
    ctx.fillStyle = tileSub[4];
    ctx.font = `800 14px ${fontSans}`;
    ctx.fillText(fifthLabel, rx + 530, y2 + 36);
    ctx.fillStyle = tileText[4];
    ctx.font = `900 44px ${fontHeavy}`;
    ctx.fillText(showTokens ? tokensVal : formatCompactNumber(report.tasks.total), rx + 530, y2 + 128);

    // Bottom strip (y=528..634)
    ctx.fillStyle = "#A1A1AA";
    ctx.font = `700 14px ${fontMono}`;
    ctx.fillText(breakdownTitle, rx, 540);

    ctx.fillStyle = "#FFFFFF";
    ctx.font = `900 20px ${fontSans}`;
    const rankW = ctx.measureText(rankLabel).width;
    ctx.fillText(rankLabel, rx + 740 - rankW, 540);

    // Segmented bar
    ctx.save();
    roundRectPath(ctx, rx, 558, 740, 22, 11);
    ctx.clip();
    if (breakdown.length > 0) {
      let sx = rx;
      const totalPct = breakdown.reduce((a, b) => a + b.pct, 0) || 100;
      for (const item of breakdown) {
        const sw = (item.pct / totalPct) * 740;
        ctx.fillStyle = item.color;
        ctx.fillRect(sx, 558, sw + 1, 22);
        sx += sw;
      }
    } else {
      ctx.fillStyle = "#27272A";
      ctx.fillRect(rx, 558, 740, 22);
    }
    ctx.restore();

    // Legend items
    let lx = rx;
    ctx.font = `600 15px ${fontSans}`;
    for (const item of breakdown) {
      const label = `${item.name} ${item.pct}%`;
      const itemW = 18 + ctx.measureText(label).width + 20;
      if (lx + itemW > rx + 748) break;
      roundRectPath(ctx, lx, 596, 12, 12, 3);
      ctx.fillStyle = item.color;
      ctx.fill();
      ctx.fillStyle = "#D4D4D8";
      ctx.fillText(label, lx + 18, 607);
      lx += itemW;
    }
  } else {
    // ===== STORY 900x1360 (Vertical 9:16 Share Card) =====
    drawLogoBadge(ctx, logoImg, 54, 54, 76, 20);

    roundRectPath(ctx, 148, 70, 210, 42, 21);
    ctx.fillStyle = skin === "terminal" ? "rgba(74, 222, 128, 0.16)" : "#F4F4F5";
    ctx.fill();
    ctx.fillStyle = skin === "terminal" ? "#4ADE80" : "#0B0B0C";
    ctx.font = `800 17px ${fontSans}`;
    ctx.fillText(activeDaysPill, 168, 97);

    ctx.fillStyle = skin === "terminal" ? "#4ADE80" : "#F8FAFC";
    ctx.font = `900 84px ${fontHeavy}`;
    ctx.fillText(`My ${report.year}`, 54, 232);

    ctx.fillStyle = skin === "terminal" ? "#6EE7B7" : "#A1A1AA";
    ctx.font = `700 22px ${fontSans}`;
    ctx.fillText(`${rankLabel} · ${personaLabel}`, 54, 278);

    // Tile 1: Findings full width
    drawTile(0, 54, 322, 792, 252, 28);
    ctx.fillStyle = tileSub[0];
    ctx.font = `800 17px ${fontSans}`;
    ctx.fillText(isEn ? "VULNERABILITIES DISCOVERED" : "全年发现漏洞", 86, 364);
    ctx.fillStyle = tileText[0];
    ctx.font = `900 92px ${fontHeavy}`;
    ctx.fillText(findingsTotal, 86, 466);

    const barY = 550;
    for (let i = 0; i < 12; i++) {
      const val = monthlyFindings[i] ?? 0;
      const bh = val > 0 ? Math.max(12, Math.round((val / maxMonthFinding) * 110)) : 8;
      const bx = 420 + i * 33;
      roundRectPath(ctx, bx, barY - bh, 24, bh, 5);
      if (i === peakMonthIdx && val > 0) {
        ctx.fillStyle = skin === "pop" ? "#0B0B0C" : "#CEFF2E";
      } else {
        ctx.fillStyle = skin === "pop" ? "rgba(11,11,12,0.28)" : "rgba(255,255,255,0.22)";
      }
      ctx.fill();
    }

    // Row 2: Streak + Best Month
    drawTile(1, 54, 594, 386, 212, 28);
    ctx.fillStyle = tileSub[1];
    ctx.font = `800 16px ${fontSans}`;
    ctx.fillText(isEn ? "LONGEST STREAK" : "最长连续活跃", 84, 636);
    ctx.fillStyle = tileText[1];
    ctx.font = `900 76px ${fontHeavy}`;
    ctx.fillText(`${streakVal}d`, 84, 738);

    drawTile(2, 460, 594, 386, 212, 28);
    ctx.fillStyle = tileSub[2];
    ctx.font = `800 16px ${fontSans}`;
    ctx.fillText(isEn ? "BEST MONTH" : "最高产月份", 490, 636);
    ctx.fillStyle = tileText[2];
    ctx.font = `900 62px ${fontHeavy}`;
    ctx.fillText(bestMonthVal, 490, 738);

    // Row 3: Explore Hours + Tokens/Tasks
    drawTile(3, 54, 826, 386, 200, 28);
    ctx.fillStyle = tileSub[3];
    ctx.font = `800 16px ${fontSans}`;
    ctx.fillText(isEn ? "ACTIVE EXPLORATION" : "有效探索时长", 84, 868);
    ctx.fillStyle = tileText[3];
    ctx.font = `900 64px ${fontHeavy}`;
    ctx.fillText(hoursInfo.value, 84, 962);

    const showTokens = report.arsenal.total_tokens > 0;
    let fifthLabel = isEn ? "TASKS RUN" : "累计运行任务";
    if (showTokens) fifthLabel = isEn ? "LLM TOKENS" : "全年算力消耗";
    drawTile(4, 460, 826, 386, 200, 28);
    ctx.fillStyle = tileSub[4];
    ctx.font = `800 16px ${fontSans}`;
    ctx.fillText(fifthLabel, 490, 868);
    ctx.fillStyle = tileText[4];
    ctx.font = `900 64px ${fontHeavy}`;
    ctx.fillText(showTokens ? tokensVal : formatCompactNumber(report.tasks.total), 490, 962);

    // Breakdown bar
    ctx.fillStyle = "#A1A1AA";
    ctx.font = `700 15px ${fontMono}`;
    ctx.fillText(breakdownTitle, 54, 1074);

    ctx.save();
    roundRectPath(ctx, 54, 1092, 792, 24, 12);
    ctx.clip();
    if (breakdown.length > 0) {
      let sx = 54;
      const totalPct = breakdown.reduce((a, b) => a + b.pct, 0) || 100;
      for (const item of breakdown) {
        const sw = (item.pct / totalPct) * 792;
        ctx.fillStyle = item.color;
        ctx.fillRect(sx, 1092, sw + 1, 24);
        sx += sw;
      }
    } else {
      ctx.fillStyle = "#27272A";
      ctx.fillRect(54, 1092, 792, 24);
    }
    ctx.restore();

    let lx = 54;
    ctx.font = `600 17px ${fontSans}`;
    for (const item of breakdown) {
      const label = `${item.name} ${item.pct}%`;
      const itemW = 20 + ctx.measureText(label).width + 22;
      if (lx + itemW > 850) break;
      roundRectPath(ctx, lx, 1134, 13, 13, 3);
      ctx.fillStyle = item.color;
      ctx.fill();
      ctx.fillStyle = "#E4E4E7";
      ctx.fillText(label, lx + 20, 1146);
      lx += itemW;
    }

    // Heatmap strip
    const heatLevels = buildHeatmapLevels(report, 38, 4);
    drawMiniHeatmap(ctx, heatLevels, 54, 1182, 38, 4, 16, 5, heatPalette);

    // Footer
    ctx.fillStyle = skin === "terminal" ? "#86EFAC" : "#E4E4E7";
    ctx.font = `700 18px ${fontMono}`;
    ctx.fillText(`ARTEX ${report.year} WRAPPED`, 54, 1312);
    ctx.fillStyle = "#71717A";
    ctx.font = `600 15px ${fontMono}`;
    const priv = "COUNT-ONLY · ZERO SENSITIVE DATA";
    const pw = ctx.measureText(priv).width;
    ctx.fillText(priv, 846 - pw, 1312);
  }

  return canvas.toDataURL("image/png");
}

/**
 * Generates a count-only Markdown annual recap suitable for sharing or archiving.
 * Contains zero domains, IPs, company names, task names, or finding titles.
 */
export function buildAnnualMarkdownSummary(
  report: AnnualReport,
  opts: { isEn: boolean; personaLabel: string; rankLabel: string },
): string {
  const { isEn, personaLabel, rankLabel } = opts;
  const hours = formatExplorationHours(report.tasks.active_run_seconds).value;
  const bestMonth = formatMonthLabel(report.rhythm.best_month || report.findings.peak_month, isEn, true);
  const topClasses = report.findings.top_vuln_classes
    .slice(0, 5)
    .map((c) => `${c.name} (${c.count})`)
    .join(", ");

  if (isEn) {
    const lines = [
      `# ARTEX ${report.year} Annual Wrapped`,
      "",
      `> Count-only summary (zero domains, IPs, companies, task names, or finding titles)`,
      "",
      `- **Rank & Persona**: ${rankLabel} · ${personaLabel}`,
      `- **Active Days / Longest Streak**: ${report.rhythm.active_days} days / ${report.rhythm.longest_streak} days in a row`,
      `- **Most Productive Month**: ${bestMonth}`,
      `- **Findings**: ${report.findings.total} total (Critical ${report.findings.critical} / High ${report.findings.high} / Medium ${report.findings.medium} / Low ${report.findings.low})`,
      `- **Verification & Retests**: Confirmed ${report.findings.confirmed}, Fixed ${report.findings.fixed}, Retests ${report.findings.retests_total} (${report.findings.retests_fixed} verified fixed)`,
      `- **Tasks & Exploration**: ${report.tasks.total} tasks (${report.tasks.completed} completed), ${hours} active runtime, ${formatCompactNumber(report.tasks.exploration_nodes)} exploration nodes`,
      `- **Covered Assets**: ${formatCompactNumber(report.assets.total)}`,
      `- **Conversations**: ${report.conversations.total} chats, ${formatCompactNumber(report.conversations.turns)} turns, ${report.conversations.side_questions} follow-ups`,
      `- **AI Arsenal**: ${formatCompactNumber(report.arsenal.tool_calls_total)} tool calls, ${formatCompactNumber(report.arsenal.skill_calls_total)} skill triggers, ${formatCompactNumber(report.arsenal.total_tokens)} LLM tokens (${report.arsenal.cache_hit_rate}% cache hit)`,
    ];
    if (report.traffic.available) {
      lines.push(
        `- **Captured Traffic**: ${formatCompactNumber(report.traffic.total_records)} records (${formatCompactNumber(report.traffic.http_exchanges)} HTTP / ${formatCompactNumber(report.traffic.net_flows)} flows / ${formatCompactNumber(report.traffic.dns_queries)} DNS)`,
      );
    }
    if (topClasses) {
      lines.push(`- **Top Vulnerability Classes**: ${topClasses}`);
    }
    return `${lines.join("\n")}\n`;
  }

  const lines = [
    `# ARTEX ${report.year} 年度总结报告`,
    "",
    `> 纯计数摘要（不含任何域名、IP、企业名、任务名或漏洞标题）`,
    "",
    `- **年度段位与标签**：${rankLabel} · ${personaLabel}`,
    `- **活跃天数 / 最长连击**：${report.rhythm.active_days} 天 / 连续 ${report.rhythm.longest_streak} 天`,
    `- **最高产月份**：${bestMonth}`,
    `- **发现漏洞总数**：${report.findings.total}（严重 ${report.findings.critical} / 高危 ${report.findings.high} / 中危 ${report.findings.medium} / 低危 ${report.findings.low}）`,
    `- **确认与复测闭环**：已确认 ${report.findings.confirmed}、已修复 ${report.findings.fixed}、复测 ${report.findings.retests_total} 次（复测确认修复 ${report.findings.retests_fixed} 次）`,
    `- **任务与探索**：运行任务 ${report.tasks.total} 个（已完成 ${report.tasks.completed} 个），有效探索 ${hours}，探索节点 ${formatCompactNumber(report.tasks.exploration_nodes)} 个`,
    `- **覆盖资产总数**：${formatCompactNumber(report.assets.total)}`,
    `- **对话协作**：${report.conversations.total} 次对话，${formatCompactNumber(report.conversations.turns)} 轮交互，${report.conversations.side_questions} 次追问`,
    `- **AI 军火库**：工具调用 ${formatCompactNumber(report.arsenal.tool_calls_total)} 次，Skill 触发 ${formatCompactNumber(report.arsenal.skill_calls_total)} 次，LLM 消耗 ${formatCompactNumber(report.arsenal.total_tokens)} Tokens（缓存命中率 ${report.arsenal.cache_hit_rate}%）`,
  ];
  if (report.traffic.available) {
    lines.push(
      `- **捕获流量记录**：${formatCompactNumber(report.traffic.total_records)} 条（HTTP ${formatCompactNumber(report.traffic.http_exchanges)} / 非 HTTP 流 ${formatCompactNumber(report.traffic.net_flows)} / DNS ${formatCompactNumber(report.traffic.dns_queries)}）`,
    );
  }
  if (topClasses) {
    lines.push(`- **高频漏洞类型**：${topClasses}`);
  }
  return `${lines.join("\n")}\n`;
}

export function downloadDataURL(dataUrl: string, filename: string) {
  if (!dataUrl || typeof document === "undefined") return;
  const a = document.createElement("a");
  a.href = dataUrl;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
}

export function downloadTextFile(content: string, filename: string, mime = "text/markdown;charset=utf-8") {
  if (typeof document === "undefined") return;
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
