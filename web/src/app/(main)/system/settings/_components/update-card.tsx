"use client";

import * as React from "react";

import {
  CheckCircle2Icon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FolderOpenIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  ShieldCheckIcon,
  TerminalIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api, openSSE } from "@/lib/api";
import { buildDockerHostUpgradeCommand } from "@/lib/host-upgrade-command";
import type { UpdateCheck, UpdateProgress, UpdateSettings } from "@/lib/types";

/** 等待新版本上线的最长时间。一次升级要经过三次进程启动（暂存 → 换装 → 新版），
 *  每次都是秒级，三分钟足够覆盖慢磁盘和 Docker 容器重建。 */
const RESTART_TIMEOUT_MS = 180_000;

function humanSize(n?: number): string {
  if (!n || n <= 0) return "";
  const units = ["B", "KB", "MB", "GB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export function UpdateCard() {
  const { t, liveT } = useLiveTranslation();
  const [info, setInfo] = React.useState<UpdateCheck | null>(null);
  const [checking, setChecking] = React.useState(true);
  const [sandboxEnabled, setSandboxEnabled] = React.useState<boolean | null>(null);
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  const [progress, setProgress] = React.useState<UpdateProgress | null>(null);
  // 与 progress 分开：暂存完成后进程就没了，SSE 会断，此时要切到轮询 /api/version。
  const [restarting, setRestarting] = React.useState(false);
  const [busy, setBusy] = React.useState(false);

  const [network, setNetwork] = React.useState<UpdateSettings | null>(null);
  const [savedNetwork, setSavedNetwork] = React.useState<UpdateSettings | null>(null);
  const [savingNetwork, setSavingNetwork] = React.useState(false);
  const [networkError, setNetworkError] = React.useState<{ key: string; cause: unknown } | null>(null);
  const streamRef = React.useRef<ReturnType<typeof openSSE> | null>(null);
  const networkDirty = network?.proxy !== savedNetwork?.proxy;
  const [copiedHostCmd, setCopiedHostCmd] = React.useState(false);
  const [runHintShown, setRunHintShown] = React.useState(false);
  const copyTimerRef = React.useRef<number | null>(null);

  React.useEffect(() => {
    let active = true;
    api
      .getUpdateSettings()
      .then((settings) => {
        if (!active) return;
        setNetwork(settings);
        setSavedNetwork(settings);
      })
      .catch((e) => {
        if (active) setNetworkError({ key: "settings.updateNetworkLoadFailed", cause: e });
      });
    return () => {
      active = false;
    };
  }, []);

  React.useEffect(() => {
    let active = true;
    api
      .sandboxStatus(false)
      .then((st) => {
        if (active) setSandboxEnabled(Boolean(st.enabled));
      })
      .catch(() => {
        // keep null if sandbox status is unavailable
      });
    return () => {
      active = false;
    };
  }, []);

  React.useEffect(
    () => () => {
      streamRef.current?.close();
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    },
    [],
  );

  // quiet 同时决定要不要绕过后端缓存：进页面时的自动检查用缓存（顶栏刚查过），
  // 用户手动点「检查更新」则强制回源，否则刚发布的版本要等缓存过期才看得到。
  const check = React.useCallback(
    (quiet = false) => {
      setChecking(true);
      api
        .checkUpdate(!quiet)
        .then((r) => {
          setInfo(r);
          if (!quiet) {
            if (r.error) toast.error(liveT("settings.updateCheckFailedPrefix") + r.error);
            else if (r.has_update) toast.success(liveT("settings.newVersion", { version: r.latest }));
            else if (r.comparable) toast.success(liveT("settings.upToDate"));
          }
        })
        .catch((e) => {
          if (!quiet) toast.error(liveT("settings.updateCheckFailedPrefix") + localizedError(e, liveT));
        })
        .finally(() => setChecking(false));
    },
    [liveT],
  );

  React.useEffect(() => {
    check(true);
  }, [check]);

  const saveNetwork = async () => {
    if (!network) return;
    setSavingNetwork(true);
    setNetworkError(null);
    try {
      const settings = await api.saveUpdateSettings({
        proxy: network.proxy,
      });
      setNetwork(settings);
      setSavedNetwork(settings);
      toast.success(t("settings.updateNetworkSaved"));
      check();
    } catch (e) {
      setNetworkError({ key: "settings.saveFailed", cause: e });
    } finally {
      setSavingNetwork(false);
    }
  };

  // 携带管理员 JWT 轮询 /api/version 直到版本号变化。
  //
  // 判据必须是"版本变了"而不是"能连上了"：换装过程中旧版本会短暂地重新起来一次
  // （那一次只负责把 artex.new 换上去然后立刻退出），只看连通性会误判成功。
  const waitForNewVersion = React.useCallback(
    async (fromVersion: string) => {
      setRestarting(true);
      const deadline = Date.now() + RESTART_TIMEOUT_MS;
      while (Date.now() < deadline) {
        await sleep(2000);
        try {
          const { version } = await api.version();
          if (version && version !== fromVersion) {
            toast.success(liveT("settings.updatedVersion", { version: version }));
            await sleep(800);
            window.location.reload();
            return;
          }
        } catch {
          // 重启窗口内连不上是预期的，继续轮询。
        }
      }
      setRestarting(false);
      setBusy(false);
      toast.error(liveT("settings.restartTimeout"));
    },
    [liveT],
  );

  // 订阅更新进度。SSE 不走 Next 的 /api 重写（那层会缓冲，事件推不出来）。
  const openStream = React.useCallback(
    (fromVersion: string) => {
      streamRef.current?.close();
      const es = openSSE("/api/update/stream");
      es.onmessage = (ev) => {
        let p: UpdateProgress;
        try {
          p = JSON.parse(ev.data) as UpdateProgress;
        } catch {
          return;
        }
        setProgress(p);
        if (p.phase === "failed") {
          es.close();
          setBusy(false);
          toast.error(liveT("settings.updateFailedPrefix") + (p.error || p.message));
          return;
        }
        if (p.phase === "staged") {
          es.close();
          void waitForNewVersion(fromVersion);
        }
      };
      streamRef.current = es;
      es.onerror = () => {
        // 进程退出时 SSE 必然断开。如果已经进入等待重启，这属于正常现象，
        // 交给 /api/version 轮询继续判定即可。
        // EventSource 自动重连，恢复服务端保存的当前进度。
      };
      return es;
    },
    [waitForNewVersion, liveT],
  );

  const executeUpdate = () => {
    if (!info) return;
    const from = info.current;
    setConfirmOpen(false);
    setBusy(true);
    setProgress({ phase: "downloading", percent: 0, message: t("settings.preparing") });
    api
      .applyUpdate()
      .then(() => {
        openStream(from);
      })
      .catch((e) => {
        setBusy(false);
        setProgress(null);
        toast.error(t("settings.updateStartFailedPrefix") + localizedError(e, t));
      });
  };

  const doRollback = () => {
    if (!info) return;
    const confirmMsg =
      info.mode === "docker"
        ? t("settings.confirmRollback") + t("settings.dockerRollbackWarning")
        : t("settings.confirmRollback");
    if (!window.confirm(confirmMsg)) return;
    const from = info.current;
    setBusy(true);
    api
      .rollbackUpdate()
      .then(() => {
        toast.success(t("settings.rollingBack"));
        void waitForNewVersion(from);
      })
      .catch((e) => {
        setBusy(false);
        toast.error(t("settings.rollbackFailedPrefix") + localizedError(e, t));
      });
  };

  const isDocker = info?.mode === "docker";
  const hostUpgrade = React.useMemo(
    () =>
      buildDockerHostUpgradeCommand({
        deployTag: info?.deploy_tag,
        latestVersion: info?.latest,
        proxy: network?.proxy,
      }),
    [info?.deploy_tag, info?.latest, network?.proxy],
  );

  const copyHostUpgradeCommand = React.useCallback(
    async (showRunGuidance: boolean) => {
      if (!hostUpgrade.command || hostUpgrade.proxyError) return;
      try {
        await navigator.clipboard.writeText(hostUpgrade.command);
        setCopiedHostCmd(true);
        if (showRunGuidance) setRunHintShown(true);
        toast.success(
          info?.deploy_dir
            ? liveT("settings.hostUpgradeCommandCopiedWithDir", { dir: info.deploy_dir })
            : liveT("settings.hostUpgradeCommandCopiedGeneric"),
        );
        if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = window.setTimeout(() => setCopiedHostCmd(false), 2000);
      } catch {
        toast.error(liveT("settings.hostUpgradeCopyFailed"));
      }
    },
    [hostUpgrade.command, hostUpgrade.proxyError, info?.deploy_dir, liveT],
  );

  const phase = progress?.phase;
  const showProgress = busy || restarting;
  // 只有下载阶段拿得到真实百分比（按 Content-Length 算）。校验/解压/等待重启都是
  // 时长不可知的阶段，进度条填满并加个脉冲动画表示"在忙但说不准还要多久"。
  const downloading = !restarting && phase === "downloading";
  const pct = downloading ? Math.max(progress?.percent ?? 0, 0) : 100;

  const binaryUpdateDisabled =
    checking ||
    networkDirty ||
    savingNetwork ||
    !network ||
    busy ||
    restarting ||
    !!info?.error ||
    !info?.has_update ||
    info?.asset_available === false;

  const proxyField = (
    <FieldGroup>
      <Field
        data-invalid={!!networkError || (isDocker && !!hostUpgrade.proxyError)}
        data-disabled={busy || restarting || savingNetwork || !network}
      >
        <FieldLabel htmlFor="update-proxy" className="text-sm font-normal text-muted-foreground">
          {t("settings.updateProxy")}
        </FieldLabel>
        <div className="flex items-center gap-2">
          <Input
            id="update-proxy"
            autoComplete="off"
            placeholder={t("settings.proxyPlaceholder")}
            value={network?.proxy ?? ""}
            disabled={busy || restarting || savingNetwork || !network}
            aria-invalid={!!networkError || (isDocker && !!hostUpgrade.proxyError)}
            onChange={(e) => {
              if (!network) return;
              setNetworkError(null);
              setNetwork({ proxy: e.target.value });
            }}
          />
          <Button
            type="button"
            variant={isDocker ? "outline" : "default"}
            onClick={() => void saveNetwork()}
            disabled={!network || savingNetwork || checking || busy || restarting}
          >
            {savingNetwork ? t("settings.saving") : t("settings.save")}
          </Button>
        </div>
        <FieldDescription className="text-xs">
          {isDocker ? t("settings.dockerHostProxyHelp") : t("settings.updateProxyHelp")}
        </FieldDescription>
        {isDocker && hostUpgrade.proxyError && (
          <p role="alert" className="text-xs text-destructive">
            {t("settings.dockerHostProxyInvalid")}
          </p>
        )}
        {networkDirty && <p className="text-xs text-muted-foreground">{t("settings.unsavedUpdateNetwork")}</p>}
        {networkError && (
          <p role="alert" className="text-xs text-destructive">
            {t(networkError.key, { message: localizedError(networkError.cause, t) })}
          </p>
        )}
      </Field>
    </FieldGroup>
  );

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <DownloadIcon className="size-4" />
          {t("settings.versionUpdates")}
        </CardTitle>
        <CardDescription>{t("settings.versionUpdatesHelp")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="text-muted-foreground">{t("settings.currentVersion")}</span>
          <Badge variant="secondary" className="font-mono">
            {info?.current ?? "…"}
          </Badge>
          {info && (
            <>
              <Badge variant="outline" className="font-mono">
                {info.os}/{info.arch}
              </Badge>
              <Badge variant="outline">{isDocker ? "Docker" : t("settings.standalone")}</Badge>
            </>
          )}
          {info?.latest && (
            <>
              <span className="text-muted-foreground">{t("settings.latestVersion")}</span>
              <Badge variant={info.has_update ? "default" : "secondary"} className="font-mono">
                {info.latest}
              </Badge>
            </>
          )}
          {info?.html_url && (
            <a
              href={info.html_url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 hover:underline"
            >
              {t("settings.changelog")}
              <ExternalLinkIcon className="size-3" />
            </a>
          )}
        </div>

        {info?.boot_notice && (
          <p className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 p-2 text-xs text-amber-700 dark:text-amber-400">
            <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0" />
            {info.boot_notice}
          </p>
        )}

        {info?.error && (
          <p className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-2 text-xs text-destructive">
            <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0" />
            {t("settings.githubUnavailablePrefix")}
            {info.error}
            {"　"}
            {t("settings.retryUpdateNetwork")}
          </p>
        )}

        {info && !info.comparable && info.reason && (
          <p className="text-xs text-muted-foreground">{t("settings.nonReleaseVersion", { version: info.current })}</p>
        )}

        {info && !info.has_update && info.comparable && !info.error && (
          <p className="flex items-center gap-2 text-xs text-muted-foreground">
            <CheckCircle2Icon className="size-3.5 text-emerald-600" />
            {t("settings.upToDateDetail")}
          </p>
        )}

        {isDocker ? (
          <>
            <div className="space-y-3 rounded-lg border border-primary/30 bg-muted/35 p-4">
              <div className="flex flex-wrap items-center gap-2">
                <TerminalIcon className="size-4 text-primary" />
                <span className="text-sm font-medium">{t("settings.dockerHostUpgradeTitle")}</span>
                <Badge variant="default" className="text-[11px]">
                  {t("settings.dockerHostUpgradeBadge")}
                </Badge>
              </div>
              <p className="text-xs leading-relaxed text-muted-foreground">{t("settings.dockerHostUpgradeIntro")}</p>

              <div className="flex flex-wrap items-center gap-2 rounded-md border bg-background/80 px-3 py-2 text-xs">
                <FolderOpenIcon className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="text-muted-foreground">{t("settings.dockerHostDeployDirLabel")}:</span>
                {info?.deploy_dir ? (
                  <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-foreground">{info.deploy_dir}</code>
                ) : (
                  <span className="text-foreground">{t("settings.dockerHostDeployDirGeneric")}</span>
                )}
              </div>

              {proxyField}

              <div className="space-y-1.5">
                <span className="text-xs font-medium text-muted-foreground">
                  {t("settings.dockerHostCommandLabel")}
                </span>
                {hostUpgrade.command ? (
                  <div className="flex items-start justify-between gap-2 rounded-md border bg-background px-3 py-2.5">
                    <pre className="min-w-0 flex-1 overflow-x-auto font-mono text-xs leading-relaxed text-foreground">
                      <code>{hostUpgrade.command}</code>
                    </pre>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                      disabled={!!hostUpgrade.proxyError}
                      onClick={() => void copyHostUpgradeCommand(false)}
                    >
                      {copiedHostCmd ? <CheckIcon className="size-3.5" /> : <CopyIcon className="size-3.5" />}
                      {copiedHostCmd ? t("settings.hostUpgradeCommandCopied") : t("settings.copyHostUpgradeCommand")}
                    </Button>
                  </div>
                ) : (
                  <p className="rounded-md border border-dashed bg-background/60 px-3 py-2.5 text-xs text-muted-foreground">
                    {checking ? t("settings.dockerHostCommandChecking") : t("settings.dockerHostCommandPending")}
                  </p>
                )}
              </div>

              {hostUpgrade.pinnedTag && hostUpgrade.targetTag && (
                <p className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 p-2.5 text-xs text-amber-800 dark:text-amber-300">
                  <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0" />
                  <span>
                    {t("settings.dockerHostPinnedTagWarning", {
                      tag: hostUpgrade.pinnedTag,
                      target: hostUpgrade.targetTag,
                    })}
                  </span>
                </p>
              )}

              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  size="sm"
                  disabled={!hostUpgrade.command || !!hostUpgrade.proxyError}
                  onClick={() => void copyHostUpgradeCommand(true)}
                >
                  <TerminalIcon className="size-4" />
                  {t("settings.runHostUpgradeCommand")}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => check(false)}
                  disabled={checking || busy || restarting || networkDirty || savingNetwork || !network}
                >
                  <RefreshCwIcon className={checking ? "size-4 animate-spin" : "size-4"} />
                  {t("settings.checkUpdates")}
                </Button>
              </div>

              {runHintShown && hostUpgrade.command && (
                <p className="flex items-start gap-2 rounded-md border border-emerald-500/40 bg-emerald-500/10 p-2.5 text-xs text-emerald-800 dark:text-emerald-300">
                  <CheckCircle2Icon className="mt-0.5 size-3.5 shrink-0" />
                  <span>
                    {info?.deploy_dir
                      ? t("settings.hostUpgradeCommandCopiedWithDir", { dir: info.deploy_dir })
                      : t("settings.hostUpgradeCommandCopiedGeneric")}
                  </span>
                </p>
              )}

              <p className="text-xs leading-relaxed text-muted-foreground">{t("settings.dockerHostCommandOnlyHint")}</p>
            </div>

            <div className="space-y-3 rounded-lg border border-dashed p-3.5">
              <p className="text-xs font-medium text-muted-foreground">{t("settings.dockerBinaryOnlyTitle")}</p>
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t("settings.dockerUpdateHelpStart")}
                <span className="font-mono"> ./update.sh --upgrade </span>
                {t("settings.dockerUpdateHelpMiddle")}
                <span className="font-mono"> ./update.sh --rollback</span>
                {t("settings.dockerUpdateHelpEnd")}
              </p>

              {info?.has_update && info.asset_available === false && (
                <p className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-2 text-xs text-destructive">
                  <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0" />
                  {info.latest}
                  {t("settings.missingPackageStart")}
                  {info.os}/{info.arch}
                  {t("settings.missingPackageMiddle")}
                  {info.asset}
                  {t("settings.missingPackageEnd")}
                </p>
              )}

              {info?.has_update && info.asset_available !== false && (
                <p className="text-xs text-muted-foreground">
                  {t("settings.downloadStart")}
                  <span className="font-mono">{info.asset}</span>
                  {info.size ? `（${humanSize(info.size)}）` : ""}
                  {t("settings.downloadEnd")}
                </p>
              )}

              {progress?.phase === "failed" && (
                <p role="alert" className="text-xs text-destructive">
                  {t("settings.updateFailedPrefix")}
                  {progress.error || progress.message}
                </p>
              )}

              {showProgress && (
                <div className="space-y-1.5">
                  <Progress value={pct} className={downloading ? undefined : "animate-pulse"} />
                  <p className="text-xs text-muted-foreground">
                    {restarting
                      ? t("settings.restarting")
                      : progress
                        ? t(
                            `settings.progress.${progress.phase === "staged" && progress.percent < 0 ? "rollback_unprotected" : progress.phase}`,
                            { defaultValue: progress.message },
                          )
                        : t("settings.preparing")}
                  </p>
                </div>
              )}

              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setConfirmOpen(true)}
                  disabled={binaryUpdateDisabled}
                >
                  <DownloadIcon className="size-4" />
                  {info?.has_update
                    ? t("settings.dockerBinaryOnlyUpdateTo", { version: info.latest })
                    : t("settings.dockerBinaryOnlyUpdateNow")}
                </Button>
                {info?.has_backup && (
                  <Button type="button" variant="ghost" size="sm" onClick={doRollback} disabled={busy || restarting}>
                    <RotateCcwIcon className="size-4" />
                    {t("settings.rollback")}
                  </Button>
                )}
              </div>
            </div>
          </>
        ) : (
          <>
            {proxyField}

            {info?.has_update && info.asset_available === false && (
              <p className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-2 text-xs text-destructive">
                <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0" />
                {info.latest}
                {t("settings.missingPackageStart")}
                {info.os}/{info.arch}
                {t("settings.missingPackageMiddle")}
                {info.asset}
                {t("settings.missingPackageEnd")}
              </p>
            )}

            {info?.has_update && info.asset_available !== false && (
              <p className="text-xs text-muted-foreground">
                {t("settings.downloadStart")}
                <span className="font-mono">{info.asset}</span>
                {info.size ? `（${humanSize(info.size)}）` : ""}
                {t("settings.downloadEnd")}
              </p>
            )}

            {progress?.phase === "failed" && (
              <p role="alert" className="text-xs text-destructive">
                {t("settings.updateFailedPrefix")}
                {progress.error || progress.message}
              </p>
            )}

            {showProgress && (
              <div className="space-y-1.5">
                <Progress value={pct} className={downloading ? undefined : "animate-pulse"} />
                <p className="text-xs text-muted-foreground">
                  {restarting
                    ? t("settings.restarting")
                    : progress
                      ? t(
                          `settings.progress.${progress.phase === "staged" && progress.percent < 0 ? "rollback_unprotected" : progress.phase}`,
                          { defaultValue: progress.message },
                        )
                      : t("settings.preparing")}
                </p>
              </div>
            )}

            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => check(false)}
                disabled={checking || busy || restarting || networkDirty || savingNetwork || !network}
              >
                <RefreshCwIcon className={checking ? "size-4 animate-spin" : "size-4"} />
                {t("settings.checkUpdates")}
              </Button>
              <Button type="button" size="sm" onClick={() => setConfirmOpen(true)} disabled={binaryUpdateDisabled}>
                <DownloadIcon className="size-4" />
                {info?.has_update ? t("settings.updateTo", { version: info.latest }) : t("settings.updateNow")}
              </Button>
              {info?.has_backup && (
                <Button type="button" variant="ghost" size="sm" onClick={doRollback} disabled={busy || restarting}>
                  <RotateCcwIcon className="size-4" />
                  {t("settings.rollback")}
                </Button>
              )}
            </div>

            <p className="text-xs text-muted-foreground">
              {t("settings.restartScriptHelpStart")}
              <span className="font-mono">start.sh</span>
              {t("settings.restartScriptHelpMiddle")}
              <span className="font-mono"> start.bat</span>
              {t("settings.restartScriptHelpEnd")}
            </p>
          </>
        )}
      </CardContent>
      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent className="sm:max-w-md">
          <AlertDialogHeader>
            <AlertDialogTitle>{t("settings.confirmUpdateVersion", { version: info?.latest ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="space-y-2.5 text-left">
                <p>{t("settings.updateInterruptWarning")}</p>
                {info?.mode === "docker" && sandboxEnabled === false && (
                  <div className="space-y-1 rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-amber-800 text-xs dark:text-amber-300">
                    <p className="flex items-center gap-1.5 font-medium">
                      <ShieldCheckIcon className="size-4 shrink-0" />
                      {t("settings.standaloneToSandboxTitle")}
                    </p>
                    <p className="leading-relaxed">{t("settings.standaloneToSandboxWarning")}</p>
                  </div>
                )}
                {info?.mode === "docker" && (
                  <p className="text-muted-foreground text-xs">{t("settings.dockerUpdateWarning")}</p>
                )}
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={executeUpdate}>{t("settings.confirmUpgradeAction")}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
