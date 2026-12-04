"use client";
import * as React from "react";

import Link from "next/link";

import {
  ArrowUpRightIcon,
  BugIcon,
  ChevronRightIcon,
  ClockIcon,
  DownloadIcon,
  InfoIcon,
  SearchIcon,
  ShieldAlertIcon,
  SparklesIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { FindingCaseList, FindingCaseReviewPanel } from "@/components/finding-case-list";
import { FindingDateFilter, type FindingDateRange } from "@/components/finding-date-filter";
import { FindingRetestDialog } from "@/components/finding-retest-dialog";
import { StatusBadge } from "@/components/status-badge";
import { TablePagination } from "@/components/table-pagination";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useUITranslation } from "@/i18n/use-ui-translation";
import { api } from "@/lib/api";
import { findingDisplayName } from "@/lib/finding-label";
import { getLocalStorageValue, setLocalStorageValue } from "@/lib/local-storage.client";
import { SEVERITY_FILTER_OPTIONS, statusMeta } from "@/lib/status";
import type {
  ActiveFindingRetest,
  Finding,
  FindingAssetNode,
  FindingCaseListRow,
  FindingGroup,
  FindingStats,
  FindingStatus,
  Severity,
} from "@/lib/types";
import { cn } from "@/lib/utils";

import { AssetTree, assetPathOf } from "./_components/asset-tree";
import {
  FINDING_STATUSES,
  type FindingEdit,
  type FindingReport,
  FindingsTable,
  findingRowKey,
  fmtTime,
  isSameFinding,
  SEVERITIES,
  UNASSIGNED_TASK,
} from "./_components/findings-table";

const FINDING_LIST_PREFERENCE_KEY = "artex_finding_list_preferences";

// 列表视图:flat = 跨任务平铺大表(默认);grouped = 按任务分组折叠;
// asset = 左侧资产树 + 右侧该子树下的发现。
type FindingView = "cases" | "flat" | "grouped" | "asset";

const FINDING_VIEWS: FindingView[] = ["cases", "flat", "grouped", "asset"];

// 每页条数选项:分组视图的组头分页(组数)、组内发现列表、平铺/资产大表各一套。
const GROUP_PAGE_SIZES = [5, 10, 20];
const GROUP_FINDINGS_PAGE_SIZES = [10, 20, 50];
const FLAT_PAGE_SIZES = [10, 20, 50, 100];

// 展开状态与各处分页属于交互状态,但「从发现详情点返回」是 Link push,
// FindingsPage 会重挂载,state 全部回到初值(用户看到的就是面板收起 + 页码回到 1)。
// 所以和筛选一起落到同一条偏好记录里,水合时原样恢复。
interface FindingListSnapshot {
  expandedGroups: string[];
  groupPages: Record<string, { page: number; pageSize: number }>;
  page: number;
  pageSize: number;
  flatPage: number;
  flatPageSize: number;
}

// 只接受正整数(且落盘值必须在当前选项里),畸形/历史残留一律退回默认值。
function sanitizePageValue(value: unknown, fallback: number, allowed?: number[]) {
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1) return fallback;
  if (allowed && !allowed.includes(value)) return fallback;
  return value;
}

function parseListSnapshot(raw: unknown): FindingListSnapshot {
  const source = (raw ?? {}) as {
    expandedGroups?: unknown;
    groupPages?: unknown;
    page?: unknown;
    pageSize?: unknown;
    flatPage?: unknown;
    flatPageSize?: unknown;
  };
  const expandedGroups = Array.isArray(source.expandedGroups)
    ? source.expandedGroups.filter((key): key is string => typeof key === "string" && key.length > 0)
    : [];
  const groupPages: FindingListSnapshot["groupPages"] = {};
  if (source.groupPages && typeof source.groupPages === "object") {
    for (const [key, value] of Object.entries(source.groupPages as Record<string, unknown>)) {
      if (!value || typeof value !== "object") continue;
      const entry = value as { page?: unknown; pageSize?: unknown };
      groupPages[key] = {
        page: sanitizePageValue(entry.page, 1),
        pageSize: sanitizePageValue(entry.pageSize, 10, GROUP_FINDINGS_PAGE_SIZES),
      };
    }
  }
  return {
    expandedGroups,
    groupPages,
    page: sanitizePageValue(source.page, 1),
    pageSize: sanitizePageValue(source.pageSize, 10, GROUP_PAGE_SIZES),
    flatPage: sanitizePageValue(source.flatPage, 1),
    flatPageSize: sanitizePageValue(source.flatPageSize, 20, FLAT_PAGE_SIZES),
  };
}

// 资产树的一次性快照。与另外两个视图不同,资产视图不轮询:进入视图、改筛选、
// 或本页改动了发现之后才重新查询。
interface AssetTreeState {
  nodes: FindingAssetNode[];
  findingTotal: number;
  truncated: boolean;
  droppedKinds: string[];
  loaded: boolean;
  loading: boolean;
}

const EMPTY_ASSET_TREE: AssetTreeState = {
  nodes: [],
  findingTotal: 0,
  truncated: false,
  droppedKinds: [],
  loaded: false,
  loading: false,
};

// 分组视图里每个已展开任务组自带一份分页状态,彼此独立。
interface GroupFindingsState {
  caseRows: FindingCaseListRow[];
  items: Finding[];
  total: number;
  page: number;
  pageSize: number;
  loaded: boolean;
  loading: boolean;
}

// 平铺视图的页码单独放 state(而非塞进快照),筛选一变就能连带重置并触发重新加载。
interface FlatFindingsState {
  caseRows: FindingCaseListRow[];
  items: Finding[];
  total: number;
  loaded: boolean;
  loading: boolean;
}

const EMPTY_FLAT_STATE: FlatFindingsState = { caseRows: [], items: [], total: 0, loaded: false, loading: false };

function findingGroupKey(group: FindingGroup) {
  return group.task_id === null ? UNASSIGNED_TASK : String(group.task_id);
}

const EMPTY_STATS: FindingStats = {
  total: 0,
  pending: 0,
  critical: 0,
  high: 0,
  medium: 0,
  low: 0,
  vulnclasses: [],
  tasks: [],
};

export default function FindingsPage() {
  const { ui, liveUI } = useUITranslation();

  const { t } = useTranslation();
  const [view, setView] = React.useState<FindingView>("cases");
  const [severity, setSeverity] = React.useState<"all" | Severity>("all");
  const [status, setStatus] = React.useState<"all" | FindingStatus>("all");
  const [vulnclass, setVulnclass] = React.useState<string>("all");
  const [task, setTask] = React.useState<string>("all");
  const [sort, setSort] = React.useState<"severity" | "time">("severity");
  const [search, setSearch] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [dateRange, setDateRange] = React.useState<FindingDateRange>({});
  const [expanded, setExpanded] = React.useState<string | null>(null);
  const [flat, setFlat] = React.useState<FlatFindingsState>(EMPTY_FLAT_STATE);
  const [flatPage, setFlatPage] = React.useState(1);
  const [flatPageSize, setFlatPageSize] = React.useState(20);
  const [assetTree, setAssetTree] = React.useState<AssetTreeState>(EMPTY_ASSET_TREE);
  const [assetScope, setAssetScope] = React.useState<string | null>(null);
  const [groups, setGroups] = React.useState<FindingGroup[]>([]);
  const [groupTotal, setGroupTotal] = React.useState(0);
  const [expandedGroups, setExpandedGroups] = React.useState<Set<string>>(() => new Set());
  const [groupFindings, setGroupFindings] = React.useState<Record<string, GroupFindingsState>>({});
  const [total, setTotal] = React.useState(0);
  const [stats, setStats] = React.useState<FindingStats>(EMPTY_STATS);
  const [statsLoaded, setStatsLoaded] = React.useState(false);
  const [preferencesHydrated, setPreferencesHydrated] = React.useState(false);
  const [page, setPage] = React.useState(1);
  const [pageSize, setPageSize] = React.useState(10);
  const [deepenFinding, setDeepenFinding] = React.useState<Finding | null>(null);
  const [retestFinding, setRetestFinding] = React.useState<Finding | null>(null);
  const [activeRetests, setActiveRetests] = React.useState<Record<string, ActiveFindingRetest>>({});
  const activeRetestFingerprint = Object.values(activeRetests)
    .map((item) => item.id)
    .join(",");
  const retestRefreshVersion = React.useRef(0);
  const [deepenDescription, setDeepenDescription] = React.useState("");
  const [deepening, setDeepening] = React.useState(false);
  const filterFingerprint = JSON.stringify([
    severity,
    status,
    vulnclass,
    task,
    sort,
    query,
    dateRange.from,
    dateRange.to,
  ]);
  const activeFilterFingerprint = React.useRef(filterFingerprint);
  activeFilterFingerprint.current = filterFingerprint;

  // 一个轻量请求覆盖所有行/视图，避免逐行拉取完整复测历史；等待上一轮完成再轮询。
  React.useEffect(() => {
    let disposed = false;
    let failed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function refreshRetests() {
      const version = retestRefreshVersion.current;
      try {
        const rows = await api.activeFindingRetests();
        if (disposed || version !== retestRefreshVersion.current) return;
        setActiveRetests(Object.fromEntries(rows.map((item) => [item.finding_id, item])));
        failed = false;
      } catch (error) {
        if (!disposed && !failed) toast.error(liveUI("screen.34d011b1c81f43", { v0: (error as Error).message }));
        failed = true;
      } finally {
        if (!disposed) timer = setTimeout(() => void refreshRetests(), 3000);
      }
    }
    void refreshRetests();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [liveUI]);

  // 恢复出来但还没拉过数据的组页码:补拉时用,见下面的「恢复展开组补拉」effect。
  const restoredGroupPagesRef = React.useRef<FindingListSnapshot["groupPages"]>({});

  // 偏好水合:筛选 + 展开状态 + 各处分页一次性回填到同一批 state 里。
  // 分开回填会让首轮请求先按第 1 页/收起态跑一遍,再跳回恢复值。
  React.useEffect(() => {
    const raw = getLocalStorageValue(FINDING_LIST_PREFERENCE_KEY);
    if (raw) {
      try {
        const parsed = JSON.parse(raw) as {
          view?: unknown;
          severity?: unknown;
          status?: unknown;
          vulnclass?: unknown;
          task?: unknown;
          sort?: unknown;
          list?: unknown;
        };
        if (FINDING_VIEWS.includes(parsed.view as FindingView)) setView(parsed.view as FindingView);
        if (parsed.severity === "all" || SEVERITIES.includes(parsed.severity as Severity)) {
          setSeverity(parsed.severity as "all" | Severity);
        }
        if (parsed.status === "all" || FINDING_STATUSES.includes(parsed.status as FindingStatus)) {
          setStatus(parsed.status as "all" | FindingStatus);
        }
        if (typeof parsed.vulnclass === "string" && parsed.vulnclass) setVulnclass(parsed.vulnclass);
        if (typeof parsed.task === "string" && parsed.task) setTask(parsed.task);
        if (parsed.sort === "severity" || parsed.sort === "time") setSort(parsed.sort);
        if (parsed.list) {
          const list = parseListSnapshot(parsed.list);
          setPage(list.page);
          setPageSize(list.pageSize);
          setFlatPage(list.flatPage);
          setFlatPageSize(list.flatPageSize);
          restoredGroupPagesRef.current = list.groupPages;
          if (list.expandedGroups.length > 0) setExpandedGroups(new Set(list.expandedGroups));
        }
      } catch {
        // Ignore malformed or legacy preferences and retain the defaults.
      }
    }
    setPreferencesHydrated(true);
  }, []);

  // 展开状态/页码的快照串成 JSON 再做依赖:轮询刷新(值其实没变)不会反复写盘。
  const listSnapshotJson = React.useMemo(() => {
    const snapshot: FindingListSnapshot = {
      expandedGroups: [...expandedGroups].sort(),
      groupPages: Object.fromEntries(
        Object.entries(groupFindings).map(([key, state]) => [key, { page: state.page, pageSize: state.pageSize }]),
      ),
      page,
      pageSize,
      flatPage,
      flatPageSize,
    };
    return JSON.stringify(snapshot);
  }, [expandedGroups, flatPage, flatPageSize, groupFindings, page, pageSize]);

  React.useEffect(() => {
    if (!preferencesHydrated) return;
    setLocalStorageValue(
      FINDING_LIST_PREFERENCE_KEY,
      JSON.stringify({
        view,
        severity,
        status,
        vulnclass,
        task,
        sort,
        list: JSON.parse(listSnapshotJson) as FindingListSnapshot,
      }),
    );
  }, [listSnapshotJson, preferencesHydrated, severity, sort, status, task, view, vulnclass]);

  React.useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [search]);

  // setFindings 同时改写两个视图缓存里的同一条发现,切换视图不会看到过期状态。
  const setFindings = React.useCallback((update: (current: Finding[]) => Finding[]) => {
    function applyUpdate<T extends { items: Finding[]; caseRows: FindingCaseListRow[] }>(current: T): T {
      const items = update(current.items);
      const byId = new Map(items.map((f) => [findingRowKey(f), f]));
      const caseRows = current.caseRows.flatMap((row) => {
        if (row.case) return [row];
        const finding = row.finding ? byId.get(findingRowKey(row.finding)) : undefined;
        return finding ? [{ ...row, finding }] : [];
      });
      return { ...current, items, caseRows };
    }
    setFlat(applyUpdate);
    setGroupFindings((current) => {
      const next: Record<string, GroupFindingsState> = {};
      for (const [key, state] of Object.entries(current)) {
        next[key] = applyUpdate(state);
      }
      return next;
    });
  }, []);

  // 勾选导出:按 finding_id(独立表 id)记选中项,跨页保留。
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(() => new Set());
  // 导出弹窗状态:范围(当前筛选/全部/选中) × 格式(md 单文件/md 分文件 zip/csv/json)。
  const [exportOpen, setExportOpen] = React.useState(false);
  const [exportScope, setExportScope] = React.useState<"filtered" | "all" | "selected">("filtered");
  const [exportFormat, setExportFormat] = React.useState<"md-single" | "md-zip" | "csv" | "json">("md-single");
  const [includeOriginals, setIncludeOriginals] = React.useState(false);
  const [reviewing, setReviewing] = React.useState(false);
  const [exporting, setExporting] = React.useState(false);
  const [cleanupOpen, setCleanupOpen] = React.useState(false);
  const [cleanupScope, setCleanupScope] = React.useState<"filtered" | "all" | "selected">("all");
  const [cleaning, setCleaning] = React.useState(false);
  const [caseRefreshKey, setCaseRefreshKey] = React.useState(0);
  const [reviewRefreshKey, setReviewRefreshKey] = React.useState(0);

  const toggleSelected = React.useCallback((id: string, checked: boolean) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);

  const toggleSelectedPage = React.useCallback((ids: string[], checked: boolean) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      for (const id of ids) {
        if (checked) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  }, []);

  // 打开导出弹窗时,若有勾选项则默认范围切到「选中」,否则「当前筛选」。
  function openExport() {
    setExportScope(selectedIds.size > 0 ? "selected" : "filtered");
    setExportOpen(true);
  }

  const hasActiveFilters =
    severity !== "all" ||
    status !== "all" ||
    vulnclass !== "all" ||
    task !== "all" ||
    query !== "" ||
    Boolean(dateRange.from) ||
    Boolean(dateRange.to) ||
    (view === "asset" && assetScope !== null);

  function openCleanup() {
    if (selectedIds.size > 0) setCleanupScope("selected");
    else if (hasActiveFilters && stats.total > 0) setCleanupScope("filtered");
    else setCleanupScope("all");
    setCleanupOpen(true);
  }

  async function doExport() {
    setExporting(true);
    try {
      await api.exportFindings({
        format: exportFormat,
        scope: exportScope,
        filters: {
          severity,
          status,
          vulnclass,
          task,
          query,
          sort,
          ...dateRange,
          assetScope: view === "asset" ? (assetScope ?? undefined) : undefined,
        },
        ids: [...selectedIds],
        includeOriginals,
      });
      setExportOpen(false);
      toast.success(ui("screen.f8ac8adc09dfbb"));
    } catch (e) {
      toast.error(ui("screen.d264572f9d3110", { v0: (e as Error).message }));
    } finally {
      setExporting(false);
    }
  }

  const flatRequest = React.useRef(0);
  const assetTreeRequest = React.useRef(0);
  const groupRequests = React.useRef<Record<string, number>>({});
  const groupsRequest = React.useRef(0);
  const flatStateRef = React.useRef(flat);
  const expandedGroupsRef = React.useRef(expandedGroups);
  const groupFindingsRef = React.useRef(groupFindings);
  const visibleGroupKeysRef = React.useRef<Set<string>>(new Set());
  flatStateRef.current = flat;
  expandedGroupsRef.current = expandedGroups;
  groupFindingsRef.current = groupFindings;
  visibleGroupKeysRef.current = new Set(groups.map(findingGroupKey));

  // 资产视图右侧列表 = 平铺列表 + 选中子树的筛选,所以两个视图共用一份列表状态。
  const activeAssetScope = view === "asset" ? assetScope : null;

  // loadFlat 拉取平铺视图的当前页;task 筛选交给后端,与分组视图共用同一批筛选条件。
  const loadFlat = React.useCallback(async () => {
    const requestFilter = filterFingerprint;
    if (activeFilterFingerprint.current !== requestFilter) return;
    const request = ++flatRequest.current;
    setFlat((current) => ({ ...current, loading: true }));
    try {
      const result = await api.findingCases(
        {
          page: flatPage,
          pageSize: flatPageSize,
          severity,
          status,
          vulnclass,
          task,
          query,
          sort,
          assetScope: activeAssetScope ?? undefined,
          ...dateRange,
        },
        true,
      );
      if (request !== flatRequest.current || activeFilterFingerprint.current !== requestFilter) return;
      setFlat({
        caseRows: result.items,
        items: result.items.flatMap((row) => (row.finding ? [row.finding] : [])),
        total: result.total,
        loaded: true,
        loading: false,
      });
    } catch {
      if (request !== flatRequest.current || activeFilterFingerprint.current !== requestFilter) return;
      // Polling keeps the last successful snapshot visible.
      setFlat((current) => ({ ...current, loading: false }));
    }
  }, [
    activeAssetScope,
    dateRange,
    filterFingerprint,
    flatPage,
    flatPageSize,
    severity,
    status,
    vulnclass,
    task,
    query,
    sort,
  ]);

  // loadAssetTree 取整棵资产树。树不随选中节点变化(否则选一下就塌成一条链),
  // 所以这里不带 assetScope。
  const loadAssetTree = React.useCallback(async () => {
    const requestFilter = filterFingerprint;
    if (activeFilterFingerprint.current !== requestFilter) return;
    const request = ++assetTreeRequest.current;
    setAssetTree((current) => ({ ...current, loading: true }));
    try {
      const result = await api.findingAssetTree({ severity, status, vulnclass, task, query, sort, ...dateRange });
      if (request !== assetTreeRequest.current || activeFilterFingerprint.current !== requestFilter) return;
      setAssetTree({
        nodes: result.nodes ?? [],
        findingTotal: result.finding_total ?? 0,
        truncated: Boolean(result.truncated),
        droppedKinds: result.dropped_kinds ?? [],
        loaded: true,
        loading: false,
      });
    } catch (e) {
      if (request !== assetTreeRequest.current || activeFilterFingerprint.current !== requestFilter) return;
      setAssetTree((current) => ({ ...current, loading: false }));
      toast.error(liveUI("screen.4dfcf1b3cb8efc", { v0: (e as Error).message }));
    }
  }, [dateRange, filterFingerprint, severity, status, vulnclass, task, query, sort, liveUI]);

  const refreshGroups = React.useCallback(async () => {
    const requestFilter = filterFingerprint;
    if (activeFilterFingerprint.current !== requestFilter) return;
    const request = ++groupsRequest.current;
    try {
      const result = await api.findingGroups({
        page,
        pageSize,
        severity,
        status,
        vulnclass,
        task,
        query,
        sort,
        ...dateRange,
      });
      if (request !== groupsRequest.current || activeFilterFingerprint.current !== requestFilter) return;
      setGroups(result.items);
      setGroupTotal(result.total);
      setTotal(result.finding_total);
    } catch {
      // Polling keeps the last successful snapshot visible.
    }
  }, [dateRange, filterFingerprint, page, pageSize, severity, status, vulnclass, task, query, sort]);

  const loadGroup = React.useCallback(
    async (key: string, groupPage: number, groupPageSize: number) => {
      const request = (groupRequests.current[key] ?? 0) + 1;
      const requestFilter = filterFingerprint;
      if (activeFilterFingerprint.current !== requestFilter) return;
      groupRequests.current[key] = request;
      setGroupFindings((current) => ({
        ...current,
        [key]: {
          caseRows: current[key]?.caseRows ?? [],
          items: current[key]?.items ?? [],
          total: current[key]?.total ?? 0,
          page: groupPage,
          pageSize: groupPageSize,
          loaded: current[key]?.loaded ?? false,
          loading: true,
        },
      }));
      try {
        const result = await api.findingCases(
          {
            page: groupPage,
            pageSize: groupPageSize,
            severity,
            status,
            vulnclass,
            task: key,
            query,
            sort,
            ...dateRange,
          },
          true,
        );
        if (groupRequests.current[key] !== request || activeFilterFingerprint.current !== requestFilter) return;
        setGroupFindings((current) => ({
          ...current,
          [key]: {
            caseRows: result.items,
            items: result.items.flatMap((row) => (row.finding ? [row.finding] : [])),
            total: result.total,
            page: result.page,
            pageSize: result.page_size,
            loaded: true,
            loading: false,
          },
        }));
      } catch {
        if (groupRequests.current[key] !== request || activeFilterFingerprint.current !== requestFilter) return;
        setGroupFindings((current) => ({
          ...current,
          [key]: {
            ...(current[key] ?? {
              caseRows: [],
              items: [],
              total: 0,
              page: groupPage,
              pageSize: groupPageSize,
              loaded: false,
            }),
            loading: false,
          },
        }));
      }
    },
    [dateRange, filterFingerprint, severity, status, vulnclass, query, sort],
  );

  React.useEffect(() => {
    for (const [key, state] of Object.entries(groupFindings)) {
      if (!state.loaded || state.loading) continue;
      const lastPage = Math.max(1, Math.ceil(state.total / state.pageSize));
      if (state.page > lastPage) void loadGroup(key, lastPage, state.pageSize);
    }
  }, [groupFindings, loadGroup]);

  const toggleGroup = React.useCallback(
    (key: string) => {
      const opening = !expandedGroups.has(key);
      const next = new Set(expandedGroups);
      if (opening) next.add(key);
      else next.delete(key);
      setExpandedGroups(next);
      const state = groupFindings[key];
      if (opening && !state?.loaded && !state?.loading) {
        void loadGroup(key, state?.page ?? 1, state?.pageSize ?? 10);
      }
    },
    [expandedGroups, groupFindings, loadGroup],
  );

  // 行内改动后刷新当前视图:平铺视图重拉当前页,分组视图刷组头 + 该发现所在的组。
  const refreshAfterMutation = React.useCallback(
    (finding: Finding, removed = false) => {
      if (view === "asset") {
        // 资产视图不轮询,所以改完要顺带把树的计数也重新算一次。
        void loadFlat();
        void loadAssetTree();
        return;
      }
      if (view === "flat") {
        // 删空最后一页时,页码由越界修正 effect 回退并连带重新加载。
        void loadFlat();
        return;
      }
      void refreshGroups();
      const key = finding.task_id ?? UNASSIGNED_TASK;
      const state = groupFindingsRef.current[key];
      if (state?.loaded) {
        const nextTotal = Math.max(0, state.total - (removed ? 1 : 0));
        const lastPage = Math.max(1, Math.ceil(nextTotal / state.pageSize));
        void loadGroup(key, Math.min(state.page, lastPage), state.pageSize);
      }
    },
    [loadAssetTree, loadFlat, loadGroup, refreshGroups, view],
  );

  // 恢复出来的展开组没有行数据缓存:等分组列表回来后按记住的页码补拉一次。
  // 只在「已展开但没有数据」时动手,且 groupFindings 走 ref 不进依赖,失败不会自旋。
  React.useEffect(() => {
    if (!preferencesHydrated || view !== "grouped") return;
    for (const key of expandedGroups) {
      if (!groups.some((group) => findingGroupKey(group) === key)) continue;
      const state = groupFindingsRef.current[key];
      if (state?.loaded || state?.loading) continue;
      const saved = restoredGroupPagesRef.current[key];
      void loadGroup(key, saved?.page ?? state?.page ?? 1, saved?.pageSize ?? state?.pageSize ?? 10);
    }
  }, [expandedGroups, groups, loadGroup, preferencesHydrated, view]);

  // Reset every view's pagination and expansion when a shared finding filter changes.
  // 首轮(水合完的那一帧)不算「筛选变了」:那正是刚恢复出来的展开状态与页码要生效的时候,
  // 照旧重置会把它们立刻清掉,用户看到的仍是「面板收起 + 页码回到 1」。
  const filterBaselineRef = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!preferencesHydrated) return;
    void filterFingerprint;
    if (filterBaselineRef.current === null || filterBaselineRef.current === filterFingerprint) {
      filterBaselineRef.current = filterFingerprint;
      return;
    }
    filterBaselineRef.current = filterFingerprint;
    setPage(1);
    setExpanded(null);
    setExpandedGroups(new Set());
    setGroupFindings({});
    setFlatPage(1);
    setFlat(EMPTY_FLAT_STATE);
    // 筛选变了树也会变,原先选中的节点可能已经不在树里,退回「全部资产」。
    setAssetScope(null);
    setAssetTree(EMPTY_ASSET_TREE);
    // 旧的组页码对应的是上一套筛选结果,不再适用。
    restoredGroupPagesRef.current = {};
  }, [filterFingerprint, preferencesHydrated]);

  // 换资产节点等于换了一份结果集,回到第一页。首帧同理不算「换了节点」,
  // 否则会把刚水合回来的平铺页码按回第 1 页。
  const assetScopeBaselineRef = React.useRef<string | null | undefined>(undefined);
  React.useEffect(() => {
    if (assetScopeBaselineRef.current === undefined) {
      assetScopeBaselineRef.current = assetScope;
      return;
    }
    if (assetScopeBaselineRef.current === assetScope) return;
    assetScopeBaselineRef.current = assetScope;
    setFlatPage(1);
  }, [assetScope]);

  // 资产树只在进入视图 / 筛选变化时查一次(以及本页改动发现后由
  // refreshAfterMutation 主动重拉),不做轮询。
  React.useEffect(() => {
    if (!preferencesHydrated || view !== "asset") return;
    void activeRetestFingerprint; // 复测结束可能改变状态筛选下的资产计数。
    void loadAssetTree();
  }, [activeRetestFingerprint, loadAssetTree, preferencesHydrated, view]);

  // 只轮询当前视图:平铺视图刷当前页,分组视图刷组头与每个已展开的组(其分页彼此独立)。
  // 资产视图只查一次(见下面的 return),它的左树是导航结构,没必要每 5 秒重算。
  // 等偏好水合后再发首个请求,否则会先按默认视图/筛选白拉一次。
  React.useEffect(() => {
    if (!preferencesHydrated) return;
    void activeRetestFingerprint; // 包括不定时轮询的资产视图，也在复测结束后刷新处置状态。
    const refresh = () => {
      if (view === "flat" || view === "asset") {
        if (!flatStateRef.current.loading) void loadFlat();
        return;
      }
      void refreshGroups();
      for (const key of expandedGroupsRef.current) {
        if (!visibleGroupKeysRef.current.has(key)) continue;
        const state = groupFindingsRef.current[key];
        if (state?.loaded && !state.loading) void loadGroup(key, state.page, state.pageSize);
      }
    };
    refresh();
    if (view === "asset") return;
    const timer = setInterval(refresh, 5000);
    return () => clearInterval(timer);
  }, [activeRetestFingerprint, loadFlat, loadGroup, preferencesHydrated, refreshGroups, view]);

  React.useEffect(() => {
    const lastPage = Math.max(1, Math.ceil(groupTotal / pageSize));
    if (page > lastPage) setPage(lastPage);
  }, [groupTotal, page, pageSize]);

  React.useEffect(() => {
    if (!flat.loaded) return;
    const lastPage = Math.max(1, Math.ceil(flat.total / flatPageSize));
    if (flatPage > lastPage) setFlatPage(lastPage);
  }, [flat.loaded, flat.total, flatPage, flatPageSize]);

  const statsQuery = React.useMemo(
    () => ({ severity, status, vulnclass, task, query, ...dateRange, assetScope: activeAssetScope ?? undefined }),
    [severity, status, vulnclass, task, query, dateRange, activeAssetScope],
  );
  const statsFingerprint = JSON.stringify(statsQuery);
  const activeStatsFingerprint = React.useRef(statsFingerprint);
  activeStatsFingerprint.current = statsFingerprint;
  const statsRequest = React.useRef(0);
  const refreshStats = React.useCallback(async () => {
    if (activeStatsFingerprint.current !== statsFingerprint) return;
    const request = ++statsRequest.current;
    try {
      const result = await api.findingStats(statsQuery);
      if (request !== statsRequest.current || activeStatsFingerprint.current !== statsFingerprint) return;
      setStats(result);
      setStatsLoaded(true);
    } catch {
      // Retain the previous snapshot during transient refresh failures.
    }
  }, [statsQuery, statsFingerprint]);

  // Counts use the current filters and asset subtree, independently of pagination.
  React.useEffect(() => {
    if (!preferencesHydrated) return;
    void activeRetestFingerprint;
    void refreshStats();
    const t = setInterval(() => void refreshStats(), 5000);
    return () => {
      statsRequest.current++;
      clearInterval(t);
    };
  }, [preferencesHydrated, refreshStats, activeRetestFingerprint]);

  React.useEffect(() => {
    if (!statsLoaded) return;
    if (vulnclass !== "all" && !stats.vulnclasses.includes(vulnclass)) setVulnclass("all");
    if (
      task !== "all" &&
      task !== UNASSIGNED_TASK &&
      !(stats.tasks ?? []).some((option) => String(option.id) === task)
    ) {
      setTask("all");
    }
  }, [stats, statsLoaded, task, vulnclass]);

  // updateStatus optimistically flips one finding's triage state, reverting on error.
  const updateStatus = React.useCallback(
    async (f: Finding, next: FindingStatus) => {
      if (!f.finding_id || next === f.status) return;
      const prev = f.status;
      setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, status: next } : x)));
      try {
        await api.setFindingStatus(f.finding_id, next);
        toast.success(liveUI("screen.caef7e7d3c7ddb", { v0: statusMeta("finding", next, t).label }));
        // refresh stat cards (pending count) and drop the row if it no longer matches the status filter
        void refreshStats();
        if (status !== "all" && next !== status) {
          setFindings((cur) => cur.filter((x) => !isSameFinding(x, f)));
          setTotal((t) => Math.max(0, t - 1));
          setFlat((cur) => ({ ...cur, total: Math.max(0, cur.total - 1) }));
        }
        refreshAfterMutation(f);
      } catch (e) {
        setFindings((cur) => cur.map((x) => (isSameFinding(x, f) ? { ...x, status: prev } : x)));
        toast.error(liveUI("screen.4cdda2a76dca47", { v0: (e as Error).message }));
      }
    },
    [refreshAfterMutation, refreshStats, setFindings, status, t, liveUI],
  );

  // 行内展开的详细报告缓存按全局稳定行键存。report 是大段 Markdown,列表查询不带它,
  // 故展开时才按 finding_id 单独拉取一次;done 且文本为空 = 该漏洞暂无报告。
  const [reports, setReports] = React.useState<Record<string, FindingReport>>({});

  // 行内可编辑缓冲:当前展开行的名称/类别/严重等级,展开时用该行数据初始化,收起清空。
  // 单行展开,故一份缓冲即可。
  const [edit, setEdit] = React.useState<FindingEdit | null>(null);
  const [saving, setSaving] = React.useState(false);

  // toggle 展开/收起一行;新展开时初始化编辑缓冲,并(尚未取过时)按 finding_id 拉一次报告缓存。
  const toggleRow = React.useCallback(
    (f: Finding) => {
      const key = findingRowKey(f);
      const willOpen = expanded !== key;
      setExpanded(willOpen ? key : null);
      if (!willOpen) {
        setEdit(null);
        return;
      }
      setEdit({ name: f.name ?? "", vulnclass: f.vulnclass, severity: f.severity, remark: f.remark ?? "" });
      if (!f.finding_id || reports[key]) return;
      const fid = f.finding_id;
      setReports((r) => ({ ...r, [key]: { status: "loading", text: "" } }));
      api
        .getFinding(fid)
        .then((full) => setReports((r) => ({ ...r, [key]: { status: "done", text: full.report ?? "" } })))
        .catch(() => setReports((r) => ({ ...r, [key]: { status: "error", text: "" } })));
    },
    [expanded, reports],
  );

  // saveEdit 保存当前展开行的名称/类别/严重等级,回写本地列表并刷新统计(类别下拉/严重计数可能变)。
  const saveEdit = React.useCallback(
    async (f: Finding) => {
      if (!f.finding_id || !edit) return;
      setSaving(true);
      try {
        const updated = await api.updateFinding(f.finding_id, {
          name: edit.name.trim(),
          vulnclass: edit.vulnclass.trim(),
          severity: edit.severity,
          remark: edit.remark.trim(),
        });
        setFindings((cur) =>
          cur.map((x) =>
            isSameFinding(x, f)
              ? {
                  ...x,
                  name: updated.name,
                  vulnclass: updated.vulnclass,
                  severity: updated.severity,
                  remark: updated.remark,
                }
              : x,
          ),
        );
        toast.success(liveUI("screen.1bd91a7d0c53c9"));
        void refreshStats();
        refreshAfterMutation(f);
      } catch (e) {
        toast.error(liveUI("screen.20e1b0f2590bc7", { v0: (e as Error).message }));
      } finally {
        setSaving(false);
      }
    },
    [edit, refreshAfterMutation, refreshStats, setFindings, liveUI],
  );

  // deleteFinding 删除一个漏洞(需二次确认):删成功后从列表移除、收起行、刷新统计。
  const deleteFinding = React.useCallback(
    async (f: Finding) => {
      if (!f.finding_id) return;
      try {
        await api.deleteFinding(f.finding_id);
        setFindings((cur) => cur.filter((x) => !isSameFinding(x, f)));
        setSelectedIds((current) => {
          const next = new Set(current);
          next.delete(f.finding_id as string);
          return next;
        });
        setTotal((t) => Math.max(0, t - 1));
        setFlat((cur) => ({ ...cur, total: Math.max(0, cur.total - 1) }));
        const rowKey = findingRowKey(f);
        setExpanded((cur) => (cur === rowKey ? null : cur));
        toast.success(liveUI("screen.0fe9181fee53be"));
        void refreshStats();
        refreshAfterMutation(f, true);
      } catch (e) {
        toast.error(liveUI("screen.77dcc9d08e857c", { v0: (e as Error).message }));
      }
    },
    [refreshAfterMutation, refreshStats, setFindings, liveUI],
  );

  async function doCleanup() {
    if (cleaning) return;
    setCleaning(true);
    try {
      const res = await api.cleanupFindings({
        scope: cleanupScope,
        filters: {
          severity,
          status,
          vulnclass,
          task,
          query,
          sort,
          ...dateRange,
          assetScope: view === "asset" ? (assetScope ?? undefined) : undefined,
        },
        ids: [...selectedIds],
      });
      setCleanupOpen(false);
      setSelectedIds(new Set());
      setExpanded(null);
      setEdit(null);
      setReports({});
      setPage(1);
      setFlatPage(1);
      setExpandedGroups(new Set());
      setGroupFindings({});
      if (view === "asset" && cleanupScope === "all") {
        setAssetScope(null);
      }
      setCaseRefreshKey((v) => v + 1);
      void refreshStats();
      if (view === "asset") {
        void loadFlat();
        void loadAssetTree();
      } else if (view === "flat") {
        void loadFlat();
      } else if (view === "grouped") {
        void refreshGroups();
      }
      if (res.deleted > 0) {
        toast.success(t("findingsCleanup.success", { count: res.deleted }));
      } else {
        toast.info(t("findingsCleanup.empty"));
      }
    } catch (e) {
      toast.error(t("findingsCleanup.failed", { message: (e as Error).message }));
    } finally {
      setCleaning(false);
    }
  }

  const refreshAfterAutoMerge = React.useCallback(() => {
    void refreshStats();
    if (view === "cases") {
      setCaseRefreshKey((v) => v + 1);
    } else if (view === "asset") {
      void loadFlat();
      void loadAssetTree();
    } else if (view === "flat") {
      void loadFlat();
    } else if (view === "grouped") {
      void refreshGroups();
    }
  }, [loadAssetTree, loadFlat, refreshGroups, refreshStats, view]);

  async function doAutoMerge() {
    if (reviewing) return;
    setReviewing(true);
    try {
      const res = await api.autoMergeFindings({
        severity,
        status,
        vulnclass,
        task,
        query,
        ...dateRange,
        assetScope: view === "asset" ? (assetScope ?? undefined) : undefined,
      });
      setReviewRefreshKey((v) => v + 1);
      if (res.runs.length > 0) {
        if (res.skipped_busy && res.skipped_busy > 0) {
          toast.success(
            t("findingsAutoMerge.startedWithSkipped", { count: res.runs.length, skipped: res.skipped_busy }),
          );
        } else {
          toast.success(t("findingsAutoMerge.started", { count: res.runs.length }));
        }
      } else {
        toast.info(t("findingsAutoMerge.empty"));
      }
    } catch (e) {
      toast.error(t("findingsAutoMerge.failed", { message: (e as Error).message }));
    } finally {
      setReviewing(false);
    }
  }
  const openDeepen = React.useCallback((f: Finding) => {
    setDeepenFinding(f);
    setDeepenDescription("");
  }, []);

  async function submitDeepen() {
    if (!deepenFinding?.finding_id || !deepenDescription.trim() || deepening) return;
    setDeepening(true);
    try {
      const result = await api.deepenFinding(deepenFinding.finding_id, deepenDescription.trim());
      toast.success(
        result.queued
          ? ui("screen.44edee80661c59", { v0: result.intent_id })
          : ui("screen.d16e422fd48cba", { v0: result.intent_id }),
      );
      refreshAfterMutation(deepenFinding);
      setDeepenFinding(null);
      setDeepenDescription("");
    } catch (error) {
      toast.error(ui("screen.fd68c8cd2c3e99", { v0: (error as Error).message }));
    } finally {
      setDeepening(false);
    }
  }

  const statCards = [
    { label: ui("screen.a8819d5b21f49d"), value: stats.distinct?.total ?? stats.total, icon: BugIcon },
    { label: ui("screen.bfec0e30c3ac5a"), value: stats.total, tone: "text-amber-500", icon: ClockIcon },
    { label: ui("screen.73eb0e14e307cd"), value: stats.critical, tone: "text-rose-600", icon: ShieldAlertIcon },
    { label: ui("screen.4aa71c5705662f"), value: stats.high, tone: "text-red-500", icon: TriangleAlertIcon },
    { label: ui("screen.36a7c77b623b5a"), value: stats.medium, tone: "text-amber-500", icon: TriangleAlertIcon },
    { label: ui("screen.27a7f42a0afb52"), value: stats.low, tone: "text-slate-500", icon: InfoIcon },
  ];

  // 导出弹窗里「当前筛选」的条数:两个视图的筛选一致,只是统计口径来源不同。
  // 平铺与资产视图共用 flat 列表状态,分组视图的口径来自组接口的 finding_total。
  const [caseTotal, setCaseTotal] = React.useState(0);
  const filteredTotal = view === "cases" ? caseTotal : view === "grouped" ? total : flat.total;
  const assetPath = React.useMemo(
    () => (view === "asset" ? assetPathOf(assetTree.nodes, assetScope) : []),
    [assetScope, assetTree.nodes, view],
  );

  const rowProps = {
    selectedIds,
    onToggleSelected: toggleSelected,
    onToggleSelectedPage: toggleSelectedPage,
    expandedKey: expanded,
    onToggleRow: toggleRow,
    reports,
    edit,
    onEditChange: setEdit,
    saving,
    onSave: saveEdit,
    onStatusChange: updateStatus,
    onRetest: setRetestFinding,
    activeRetests,
    onDeepen: openDeepen,
    onDelete: deleteFinding,
  };

  // 平铺视图与资产视图右侧是同一张表 + 同一份分页,只是筛选条件不同。
  const flatListCard = (
    <Card className="gap-0 py-0">
      <CardContent className="px-0">
        {flat.loading && !flat.loaded ? (
          <div className="flex min-h-36 items-center justify-center">
            <Spinner />
          </div>
        ) : (
          <>
            <FindingsTable
              items={flat.items}
              caseRows={flat.caseRows}
              presentation={view === "asset" ? "asset" : "records"}
              selectAllLabel={ui("screen.bc039dd5faffdd")}
              {...rowProps}
            />
            <TablePagination
              page={flatPage}
              pageSize={flatPageSize}
              total={flat.total}
              onPageChange={setFlatPage}
              onPageSizeChange={(nextSize) => {
                setFlatPageSize(nextSize);
                setFlatPage(1);
              }}
              pageSizeOptions={FLAT_PAGE_SIZES}
            />
          </>
        )}
      </CardContent>
    </Card>
  );

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{ui("screen.10493d06b90f6b")}</h1>
          <p className="text-muted-foreground text-sm">{ui("screen.ca66d0605ee54c")}</p>
        </div>
        <Tabs value={view} onValueChange={(v) => setView(v as FindingView)}>
          <TabsList>
            <TabsTrigger value="cases">{ui("screen.f8524eae6e2203")}</TabsTrigger>
            <TabsTrigger value="flat">{ui("screen.69c04c96fe6017")}</TabsTrigger>
            <TabsTrigger value="grouped">{ui("screen.db5e08278bfd13")}</TabsTrigger>
            <TabsTrigger value="asset">{ui("screen.ee7a3d75fc91e4")}</TabsTrigger>
          </TabsList>
        </Tabs>
      </div>
      <div className="flex flex-1 flex-col gap-4 md:gap-6">
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-6">
          {statCards.map((stat) => {
            const StatIcon = stat.icon;
            return (
              <Card key={stat.label} className="gap-1 py-4">
                <CardHeader className="px-4">
                  <CardDescription>{stat.label}</CardDescription>
                  <CardTitle className={cn("flex items-center gap-2 text-2xl tabular-nums", stat.tone)}>
                    <StatIcon className="size-5" aria-hidden="true" />
                    {stat.value}
                  </CardTitle>
                </CardHeader>
              </Card>
            );
          })}
        </div>

        <div className="scrollbar-none flex min-w-0 flex-nowrap items-center gap-2 overflow-x-auto pb-1">
          <InputGroup className="w-72 shrink-0">
            <InputGroupInput
              type="search"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder={ui("screen.3e04372feb7849")}
              aria-label={ui("screen.3e04372feb7849")}
            />
            <InputGroupAddon>
              <SearchIcon aria-hidden="true" />
            </InputGroupAddon>
          </InputGroup>

          <ToggleGroup
            type="single"
            value={severity}
            onValueChange={(value) => value && setSeverity(value as "all" | Severity)}
            variant="outline"
            size="sm"
            spacing={0}
          >
            {SEVERITY_FILTER_OPTIONS.map(([val]) => (
              <ToggleGroupItem
                key={val}
                value={val}
                aria-label={ui("screen.53d32aa661fad3", {
                  v0: val === "all" ? t("common.all") : t(`status.severity.${val}`),
                })}
              >
                {val === "all" ? t("common.all") : t(`status.severity.${val}`)}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>

          <Select value={status} onValueChange={(v) => setStatus(v as "all" | FindingStatus)}>
            <SelectTrigger size="sm" className="w-32 shrink-0">
              <SelectValue placeholder={ui("screen.6320b4a8722a85")} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{ui("screen.0a379c1e7398fb")}</SelectItem>
              {FINDING_STATUSES.map((st) => (
                <SelectItem key={st} value={st}>
                  {statusMeta("finding", st, t).label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select value={vulnclass} onValueChange={setVulnclass}>
            <SelectTrigger size="sm" className="w-40 shrink-0">
              <SelectValue placeholder={ui("screen.5600494fad709b")} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{ui("screen.267c4a7a86dd18")}</SelectItem>
              {stats.vulnclasses.map((vc) => (
                <SelectItem key={vc} value={vc}>
                  {vc}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select value={task} onValueChange={setTask}>
            <SelectTrigger size="sm" className="w-48 shrink-0">
              <SelectValue placeholder={ui("screen.5253040db8643c")} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{ui("screen.6ff947356394e3")}</SelectItem>
              <SelectItem value={UNASSIGNED_TASK}>{ui("screen.dde6973aeb2ebd")}</SelectItem>
              {(stats.tasks ?? []).map((t) => {
                const id = String(t.id);
                const label = t.name || t.description || ui("screen.7745921f06386f", { v0: id });
                return (
                  <SelectItem key={id} value={id}>
                    <span className="flex w-full items-center gap-2">
                      <span className="max-w-[14rem] truncate" title={label}>
                        {label}
                      </span>
                      <span className="inline-flex items-center gap-1 text-muted-foreground tabular-nums">
                        <BugIcon className="size-3.5" aria-hidden="true" />
                        {t.count}
                      </span>
                    </span>
                  </SelectItem>
                );
              })}
            </SelectContent>
          </Select>

          <FindingDateFilter value={dateRange} onChange={setDateRange} />

          <Select value={sort} onValueChange={(v) => setSort(v as "severity" | "time")}>
            <SelectTrigger size="sm" className="w-36 shrink-0">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="severity">{ui("screen.51b3f7e930e994")}</SelectItem>
              <SelectItem value="time">{ui("screen.5f622df4ed5693")}</SelectItem>
            </SelectContent>
          </Select>

          <div className="ml-auto flex shrink-0 items-center gap-3">
            {selectedIds.size > 0 && (
              <span className="text-xs text-muted-foreground tabular-nums">
                {ui("screen.7ecf1cde648680")}
                {selectedIds.size} {ui("screen.f004f1d84cf962")}
              </span>
            )}
            <Button
              size="sm"
              variant="outline"
              disabled={reviewing || (statsLoaded && stats.total < 2)}
              onClick={doAutoMerge}
            >
              {reviewing ? <Spinner /> : <SparklesIcon />}
              {reviewing ? t("findingsAutoMerge.running") : t("findingsAutoMerge.button")}
            </Button>
            <Button size="sm" variant="outline" onClick={openExport}>
              <DownloadIcon /> {ui("screen.76420433f22d1c")}
            </Button>
            <Button
              size="sm"
              variant="outline"
              className="text-destructive hover:bg-destructive/10 hover:text-destructive"
              disabled={cleaning || (statsLoaded && !hasActiveFilters && stats.total === 0 && selectedIds.size === 0)}
              onClick={openCleanup}
            >
              <Trash2Icon /> {t("findingsCleanup.button")}
            </Button>
          </div>
        </div>

        <FindingCaseReviewPanel
          taskId={task === "all" || task === UNASSIGNED_TASK ? undefined : task}
          refreshKey={reviewRefreshKey}
          onChange={refreshAfterAutoMerge}
        />

        {view === "flat" && flatListCard}

        {view === "asset" && (
          <div className="grid min-h-0 items-start gap-4 lg:grid-cols-[20rem_minmax(0,1fr)] xl:grid-cols-[24rem_minmax(0,1fr)]">
            <Card className="gap-0 py-3 lg:sticky lg:top-4">
              <CardContent className="flex flex-col px-3">
                {assetTree.loading && !assetTree.loaded ? (
                  <div className="flex min-h-36 items-center justify-center">
                    <Spinner />
                  </div>
                ) : (
                  <AssetTree
                    nodes={assetTree.nodes}
                    selected={assetScope}
                    onSelect={setAssetScope}
                    loading={assetTree.loading}
                    truncated={assetTree.truncated}
                    droppedKinds={assetTree.droppedKinds}
                    findingTotal={assetTree.findingTotal}
                    onRefresh={() => void loadAssetTree()}
                  />
                )}
              </CardContent>
            </Card>
            <div className="flex min-w-0 flex-col gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-1 text-sm text-muted-foreground">
                <button
                  type="button"
                  className={cn("hover:text-foreground", assetScope === null && "font-medium text-foreground")}
                  onClick={() => setAssetScope(null)}
                >
                  {ui("screen.036f4b70eb7f43")}
                </button>
                {assetPath.map((node) => (
                  <React.Fragment key={node.key}>
                    <ChevronRightIcon className="size-3.5 shrink-0" aria-hidden="true" />
                    <button
                      type="button"
                      className={cn(
                        "max-w-[16rem] truncate hover:text-foreground",
                        node.key === assetScope && "font-medium text-foreground",
                      )}
                      title={node.label}
                      onClick={() => setAssetScope(node.key)}
                    >
                      {node.display}
                    </button>
                  </React.Fragment>
                ))}
                <span className="ml-auto shrink-0 text-xs tabular-nums">
                  {ui("screen.76e547a8fa5463")}
                  {flat.total} {ui("screen.f004f1d84cf962")}
                </span>
              </div>
              {flatListCard}
            </div>
          </div>
        )}

        {view === "cases" && (
          <FindingCaseList
            viewStateKey="findings.cases"
            onTotal={setCaseTotal}
            query={{ severity, status, vulnclass, task, query, sort, ...dateRange }}
            selectedIds={selectedIds}
            onSelect={toggleSelected}
            showReviewPanel={false}
            refreshKey={caseRefreshKey}
          />
        )}
        {view === "grouped" && (
          <div className="flex flex-col gap-3">
            {groups.map((group) => {
              const key = findingGroupKey(group);
              const groupOpen = expandedGroups.has(key);
              const state = groupFindings[key] ?? {
                caseRows: [],
                items: [],
                total: group.count,
                page: 1,
                pageSize: 10,
                loaded: false,
                loading: false,
              };
              return (
                <Card key={key} className="gap-0 py-0">
                  <CardHeader className="px-4 py-3">
                    <div className="flex min-w-0 flex-wrap items-center gap-3">
                      <button
                        type="button"
                        className="flex min-w-0 flex-1 items-center gap-3 text-left"
                        aria-expanded={groupOpen}
                        onClick={() => toggleGroup(key)}
                      >
                        <ChevronRightIcon
                          className={cn(
                            "size-4 shrink-0 text-muted-foreground transition-transform",
                            groupOpen && "rotate-90",
                          )}
                        />
                        <div className="flex min-w-0 flex-col gap-1">
                          <CardTitle className="truncate text-sm">
                            {group.task_id === null
                              ? ui("screen.dde6973aeb2ebd")
                              : group.task_name
                                ? ui("screen.e618ab1e086a8c", { v0: group.task_name, v1: group.task_id })
                                : ui("screen.f4fc8dc74e621b", { v0: group.task_id })}
                          </CardTitle>
                          <CardDescription className="truncate" title={group.task_description}>
                            {group.task_description || ui("screen.bec39379e8824b")}
                          </CardDescription>
                        </div>
                      </button>
                      <div className="flex flex-wrap items-center gap-2">
                        {group.task_status && (
                          <StatusBadge
                            domain="task"
                            value={group.task_status}
                            stopReason={group.task_stop_reason}
                            dot
                          />
                        )}
                        {SEVERITIES.map((level) => {
                          const count = group[level];
                          if (count === 0) return null;
                          return (
                            <span key={level} className="inline-flex items-center gap-1">
                              <StatusBadge domain="severity" value={level} dot />
                              <span className="text-xs tabular-nums text-muted-foreground">{count}</span>
                            </span>
                          );
                        })}
                        <span className="text-xs tabular-nums text-muted-foreground">
                          {fmtTime(group.last_found_at, ui)}
                        </span>
                        {group.task_id !== null && (
                          <Button size="icon-sm" variant="ghost" asChild>
                            <Link
                              href={`/function/tasks/detail?id=${group.task_id}`}
                              aria-label={ui("screen.d0f996cde6afde", { v0: group.task_id })}
                            >
                              <ArrowUpRightIcon />
                            </Link>
                          </Button>
                        )}
                      </div>
                    </div>
                  </CardHeader>
                  {groupOpen && (
                    <CardContent className="px-0">
                      {state.loading && !state.loaded ? (
                        <div className="flex min-h-36 items-center justify-center">
                          <Spinner />
                        </div>
                      ) : (
                        <>
                          <FindingsTable
                            items={state.items}
                            caseRows={state.caseRows}
                            presentation="task"
                            selectAllLabel={ui("screen.60b5f5dfff4d45")}
                            {...rowProps}
                          />
                          <TablePagination
                            page={state.page}
                            pageSize={state.pageSize}
                            total={state.total}
                            onPageChange={(nextPage) => void loadGroup(key, nextPage, state.pageSize)}
                            onPageSizeChange={(nextSize) => void loadGroup(key, 1, nextSize)}
                            pageSizeOptions={GROUP_FINDINGS_PAGE_SIZES}
                          />
                        </>
                      )}
                    </CardContent>
                  )}
                </Card>
              );
            })}
            {groups.length === 0 && (
              <Card>
                <CardContent className="py-12 text-center text-sm text-muted-foreground">
                  {ui("screen.839ae9d1758f4a")}
                </CardContent>
              </Card>
            )}
            <TablePagination
              page={page}
              pageSize={pageSize}
              total={groupTotal}
              onPageChange={setPage}
              onPageSizeChange={(nextPageSize) => {
                setPageSize(nextPageSize);
                setPage(1);
              }}
              pageSizeOptions={GROUP_PAGE_SIZES}
            />
          </div>
        )}
      </div>

      {retestFinding?.finding_id ? (
        <FindingRetestDialog
          key={retestFinding.finding_id}
          findingId={retestFinding.finding_id}
          findingName={findingDisplayName(retestFinding, "", true)}
          onStarted={(retest) => {
            const findingId = retestFinding.finding_id;
            if (!findingId || retest.conversation_id == null || !["pending", "running"].includes(retest.status)) return;
            retestRefreshVersion.current++;
            const active: ActiveFindingRetest = {
              id: retest.id,
              finding_id: findingId,
              conversation_id: retest.conversation_id,
              status: retest.status === "pending" ? "pending" : "running",
            };
            setActiveRetests((current) => ({ ...current, [findingId]: active }));
          }}
          onClose={() => setRetestFinding(null)}
        />
      ) : null}

      <Dialog
        open={deepenFinding !== null}
        onOpenChange={(open) => {
          if (open || deepening) return;
          setDeepenFinding(null);
          setDeepenDescription("");
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{ui("screen.9703e9887e5940")}</DialogTitle>
            <DialogDescription className="break-words">
              {ui("screen.ae2c474ad88c48")}
              {deepenFinding?.task_id} {ui("screen.a813537b558a6b")}
              {deepenFinding ? findingDisplayName(deepenFinding, "", true) : ""}
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="finding-deepen-description">{ui("screen.7c7038468d578f")}</FieldLabel>
              <Textarea
                id="finding-deepen-description"
                value={deepenDescription}
                onChange={(event) => setDeepenDescription(event.target.value)}
                maxLength={4000}
                placeholder={ui("screen.c5557823c91052")}
                disabled={deepening}
              />
              <FieldDescription className="flex justify-between gap-3">
                <span>{ui("screen.283dfd33125455")}</span>
                <span className="shrink-0 tabular-nums">{deepenDescription.length} / 4000</span>
              </FieldDescription>
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setDeepenFinding(null);
                setDeepenDescription("");
              }}
              disabled={deepening}
            >
              {ui("screen.2cd0f3be8738a8")}
            </Button>
            <Button onClick={submitDeepen} disabled={deepening || !deepenDescription.trim()}>
              {deepening && <Spinner data-icon="inline-start" />}
              {ui("screen.41337e581d41d9")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={exportOpen} onOpenChange={setExportOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{ui("screen.c97beaad217117")}</DialogTitle>
            <DialogDescription>{ui("screen.64588aa4a1da47")}</DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-5 py-1">
            <div className="flex flex-col gap-2">
              <span className="text-xs text-muted-foreground">{ui("screen.16ab91a55018dd")}</span>
              <RadioGroup value={exportScope} onValueChange={(v) => setExportScope(v as typeof exportScope)}>
                <label htmlFor="export-scope-filtered" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-scope-filtered" value="filtered" /> {ui("screen.b678270a3e215a")}
                  {filteredTotal} {ui("screen.34265e57698b1a")}
                </label>
                <label htmlFor="export-scope-all" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-scope-all" value="all" /> {ui("screen.d97210c26098c8")}
                </label>
                <label
                  htmlFor="export-scope-selected"
                  className={cn("flex items-center gap-2 text-sm", selectedIds.size === 0 && "text-muted-foreground")}
                >
                  <RadioGroupItem id="export-scope-selected" value="selected" disabled={selectedIds.size === 0} />
                  {ui("screen.9e9172e4396ac7")}
                  {selectedIds.size} {ui("screen.f004f1d84cf962")}
                </label>
              </RadioGroup>
            </div>

            <div className="flex flex-col gap-2">
              <span className="text-xs text-muted-foreground">{ui("screen.7a1260e05e2987")}</span>
              <div className="flex items-center gap-2">
                <Checkbox
                  id="include-original-reports"
                  checked={includeOriginals}
                  onCheckedChange={(v) => setIncludeOriginals(v === true)}
                />
                <label htmlFor="include-original-reports" className="text-sm">
                  {ui("screen.ba2f108c6a2219")}
                </label>
              </div>
              <RadioGroup value={exportFormat} onValueChange={(v) => setExportFormat(v as typeof exportFormat)}>
                <label htmlFor="export-format-md-single" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-md-single" value="md-single" /> {ui("screen.22784c5f85b06e")}
                </label>
                <label htmlFor="export-format-md-zip" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-md-zip" value="md-zip" /> {ui("screen.de6807188ce84d")}
                </label>
                <label htmlFor="export-format-csv" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-csv" value="csv" /> {ui("screen.c2147bef528be8")}
                </label>
                <label htmlFor="export-format-json" className="flex items-center gap-2 text-sm">
                  <RadioGroupItem id="export-format-json" value="json" /> {ui("punctuation.5432cbf694")}
                </label>
              </RadioGroup>
            </div>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => setExportOpen(false)} disabled={exporting}>
              {ui("screen.2cd0f3be8738a8")}
            </Button>
            <Button onClick={doExport} disabled={exporting || (exportScope === "selected" && selectedIds.size === 0)}>
              <DownloadIcon /> {exporting ? ui("screen.dce6e572314e88") : ui("screen.76420433f22d1c")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={cleanupOpen}
        onOpenChange={(open) => {
          if (!cleaning) setCleanupOpen(open);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("findingsCleanup.title")}</DialogTitle>
            <DialogDescription>{t("findingsCleanup.description")}</DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-2 py-1">
            <span className="text-muted-foreground text-xs">{t("findingsCleanup.scopeLabel")}</span>
            <RadioGroup value={cleanupScope} onValueChange={(v) => setCleanupScope(v as typeof cleanupScope)}>
              <label
                htmlFor="cleanup-scope-filtered"
                className={cn("flex items-center gap-2 text-sm", stats.total === 0 && "text-muted-foreground")}
              >
                <RadioGroupItem id="cleanup-scope-filtered" value="filtered" disabled={stats.total === 0} />
                {t("findingsCleanup.scopeFiltered", { count: stats.total })}
              </label>
              <label
                htmlFor="cleanup-scope-selected"
                className={cn("flex items-center gap-2 text-sm", selectedIds.size === 0 && "text-muted-foreground")}
              >
                <RadioGroupItem id="cleanup-scope-selected" value="selected" disabled={selectedIds.size === 0} />
                {t("findingsCleanup.scopeSelected", { count: selectedIds.size })}
              </label>
              <label htmlFor="cleanup-scope-all" className="flex items-center gap-2 text-sm">
                <RadioGroupItem id="cleanup-scope-all" value="all" />
                {t("findingsCleanup.scopeAll")}
              </label>
            </RadioGroup>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => setCleanupOpen(false)} disabled={cleaning}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={doCleanup}
              disabled={
                cleaning ||
                (cleanupScope === "selected" && selectedIds.size === 0) ||
                (cleanupScope === "filtered" && stats.total === 0)
              }
            >
              {cleaning ? <Spinner data-icon="inline-start" /> : <Trash2Icon />}
              {cleaning ? t("findingsCleanup.cleaning") : t("findingsCleanup.confirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
