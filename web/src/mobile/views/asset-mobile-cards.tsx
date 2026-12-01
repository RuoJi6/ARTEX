"use client";

import type * as React from "react";

import { KeyRoundIcon, Trash2Icon } from "lucide-react";

import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { useUITranslation } from "@/i18n/use-ui-translation";
import type { Asset, Company } from "@/lib/types";
import { cn } from "@/lib/utils";

const METHOD_COLOR: Record<string, string> = {
  GET: "bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-400",
  POST: "bg-blue-100 text-blue-700 dark:bg-blue-500/15 dark:text-blue-400",
  PUT: "bg-amber-100 text-amber-700 dark:bg-amber-500/15 dark:text-amber-400",
  PATCH: "bg-orange-100 text-orange-700 dark:bg-orange-500/15 dark:text-orange-400",
  DELETE: "bg-red-100 text-red-700 dark:bg-red-500/15 dark:text-red-400",
  HEAD: "bg-purple-100 text-purple-700 dark:bg-purple-500/15 dark:text-purple-400",
  OPTIONS: "bg-slate-100 text-slate-600 dark:bg-slate-500/15 dark:text-slate-300",
};

function statusTone(code: number) {
  if (code >= 500) return "text-red-500";
  if (code >= 400) return "text-amber-500";
  if (code >= 300) return "text-blue-500";
  if (code >= 200) return "text-emerald-500";
  return "text-muted-foreground";
}

function MobileChips({ items, mono }: { items: string[]; mono?: boolean }) {
  const clean = items.filter(Boolean);
  if (clean.length === 0) return null;
  return (
    <div className="flex flex-wrap gap-1">
      {clean.map((s, i) => (
        <Badge key={`${s}-${i}`} variant="outline" className={cn("h-5 px-1.5 text-[10px]", mono && "font-mono")}>
          {s}
        </Badge>
      ))}
    </div>
  );
}

export function MobileCompanyList({
  companies,
  renderActions,
}: {
  companies: Company[];
  renderActions: (company: Company) => React.ReactNode;
}) {
  const { ui } = useUITranslation();

  if (companies.length === 0) {
    return <Card className="p-8 text-center text-muted-foreground text-sm">{ui("screen.1b38865e529a92")}</Card>;
  }

  return (
    <div className="flex flex-col gap-2">
      {companies.map((c) => {
        const initial = (c.name.trim()[0] ?? "?").toUpperCase();
        return (
          <Card key={c.id} className="gap-2.5 p-3">
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                <Avatar className="size-7 shrink-0">
                  {c.logo ? <AvatarImage src={c.logo} alt={c.name} /> : null}
                  <AvatarFallback className="text-xs">{initial}</AvatarFallback>
                </Avatar>
                <span className="truncate font-medium text-sm">{c.name}</span>
              </div>
              <Badge variant="secondary" className="shrink-0 tabular-nums text-[11px]">
                {c.asset_count} {ui("screen.ae4728f0882849")}
              </Badge>
            </div>

            {c.scope?.length ? (
              <div className="flex flex-wrap gap-1">
                {c.scope.map((s, i) => (
                  <Badge key={`${s.raw}-${i}`} variant="secondary" className="break-all font-mono text-[11px]">
                    {s.raw}
                  </Badge>
                ))}
              </div>
            ) : (
              <p className="text-muted-foreground text-xs">{ui("screen.8d66a21a659363")}</p>
            )}

            <div className="flex items-center justify-end gap-1.5 border-t pt-2">{renderActions(c)}</div>
          </Card>
        );
      })}
    </div>
  );
}

export function MobileAssetList({
  type,
  rows,
  loaded,
  selected,
  onToggle,
  onToggleAll,
  onDelete,
  companyName,
}: {
  type: string;
  rows: Asset[];
  loaded: boolean;
  selected: Set<number>;
  onToggle: (id: number) => void;
  onToggleAll: (ids: number[]) => void;
  onDelete: (id: number) => void;
  companyName: (id?: number) => string;
}) {
  const { ui } = useUITranslation();

  if (rows.length === 0) {
    return (
      <div className="py-10 text-center text-muted-foreground text-sm">
        {loaded ? ui("screen.ef3763ae265043") : ui("screen.4927a53bcc886a")}
      </div>
    );
  }

  const pageIds = rows.map((r) => r.id);
  const allSelected = pageIds.length > 0 && pageIds.every((id) => selected.has(id));
  const someSelected = pageIds.some((id) => selected.has(id));

  return (
    <div className="divide-y">
      {/* 全选条 */}
      <div className="flex items-center justify-between bg-muted/30 px-3 py-2 text-muted-foreground text-xs">
        <label htmlFor={`asset-select-all-${type}`} className="flex cursor-pointer items-center gap-2">
          <Checkbox
            id={`asset-select-all-${type}`}
            checked={allSelected ? true : someSelected ? "indeterminate" : false}
            onCheckedChange={() => onToggleAll(pageIds)}
          />
          <span>{allSelected ? ui("screen.f4d4bae588c4c0") : ui("screen.3a5040b68abf75")}</span>
        </label>
        <span className="tabular-nums">{rows.length}</span>
      </div>

      {rows.map((a) => {
        const checked = selected.has(a.id);
        return (
          <div key={a.id} className={cn("flex items-start gap-2.5 px-3 py-2.5", checked && "bg-muted/40")}>
            <Checkbox className="mt-0.5 shrink-0" checked={checked} onCheckedChange={() => onToggle(a.id)} />
            <div className="min-w-0 flex-1 space-y-1.5">
              {type === "root_domain" && (
                <>
                  <div className="break-all font-medium font-mono text-sm">{a.domain || "—"}</div>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground text-xs">
                    {a.icp && <span>{a.icp}</span>}
                    <span>{companyName(a.company_id) || ui("screen.96181a00e02657")}</span>
                  </div>
                </>
              )}

              {type === "ip" && (
                <>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium font-mono text-sm">{a.ip || "—"}</span>
                    {a.c_segment && (
                      <Badge variant="secondary" className="h-4 px-1.5 font-mono text-[10px]">
                        {a.c_segment}
                      </Badge>
                    )}
                  </div>
                  <MobileChips items={a.bound_domains ?? []} mono />
                  <MobileChips
                    items={(a.open_ports ?? []).map((p) => (p.service ? `${p.port}/${p.service}` : String(p.port)))}
                    mono
                  />
                </>
              )}

              {type === "subdomain" && (
                <>
                  <div className="break-all font-medium font-mono text-sm">{a.domain || "—"}</div>
                  <div className="flex flex-wrap items-center gap-1.5 text-muted-foreground text-xs">
                    {a.root_domain && <span className="font-mono">{a.root_domain}</span>}
                    {a.record_type && (
                      <Badge variant="secondary" className="h-4 px-1.5 font-mono text-[10px]">
                        {a.record_type}
                      </Badge>
                    )}
                  </div>
                  {a.record_value && (
                    <div className="break-all font-mono text-[11px] text-muted-foreground">
                      {Array.isArray(a.record_value) ? a.record_value.join(", ") : a.record_value}
                    </div>
                  )}
                </>
              )}

              {type === "app" && (
                <>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-medium text-sm">{a.app_name || "—"}</span>
                    {a.category && (
                      <Badge variant="secondary" className="h-4 px-1.5 text-[10px]">
                        {a.category}
                      </Badge>
                    )}
                  </div>
                  {a.bundle_id && (
                    <div className="break-all font-mono text-muted-foreground text-xs">{a.bundle_id}</div>
                  )}
                  {a.app_icp && <div className="text-muted-foreground text-xs">{a.app_icp}</div>}
                </>
              )}

              {type === "service" &&
                (() => {
                  const isHttp = a.service_type === "http";
                  const svc = a.service_name || (isHttp ? "http" : "") || a.service_type || "—";
                  return (
                    <>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant={isHttp ? "default" : "secondary"} className="h-4 px-1.5 font-mono text-[10px]">
                          {svc}
                        </Badge>
                        {a.status_code != null && (
                          <span
                            className={cn("font-mono font-semibold text-xs tabular-nums", statusTone(a.status_code))}
                          >
                            {a.status_code}
                          </span>
                        )}
                        {a.ip && (
                          <span className="font-mono text-muted-foreground text-xs">
                            {a.ip}
                            {a.port ? `:${a.port}` : ""}
                          </span>
                        )}
                      </div>
                      {(a.domain || a.url) && (
                        <div className="break-all font-mono text-xs">
                          {isHttp && a.url ? (
                            <a
                              href={a.url}
                              target="_blank"
                              rel="noreferrer"
                              className="text-blue-600 hover:underline dark:text-blue-400"
                            >
                              {a.domain || a.url}
                            </a>
                          ) : (
                            a.domain || a.url
                          )}
                        </div>
                      )}
                      {a.page_title && <div className="line-clamp-2 text-muted-foreground text-xs">{a.page_title}</div>}
                      <MobileChips items={a.technologies ?? []} />
                      {(a.auth ?? []).length > 0 && (
                        <div className="flex flex-wrap items-center gap-2">
                          {(a.auth ?? []).map((authItem, i) => {
                            const item = authItem as Record<string, string>;
                            const label = item.type || item.username || ui("screen.d2d648bd1c94b7");
                            return (
                              <span key={`${label}-${i}`} className="inline-flex items-center gap-1 text-[11px]">
                                <KeyRoundIcon className="size-3 text-muted-foreground" />
                                <span className="font-mono">{label}</span>
                              </span>
                            );
                          })}
                        </div>
                      )}
                    </>
                  );
                })()}

              {type === "endpoint" &&
                (() => {
                  const m = (a.method || "").toUpperCase();
                  return (
                    <>
                      <div className="flex items-start gap-1.5">
                        <span
                          className={cn(
                            "mt-0.5 inline-block shrink-0 rounded px-1.5 py-0.5 font-mono font-semibold text-[10px] leading-none",
                            METHOD_COLOR[m] ?? "bg-muted text-muted-foreground",
                          )}
                        >
                          {m || "—"}
                        </span>
                        <span className="break-all font-mono text-xs">{a.url || "—"}</span>
                      </div>
                      <MobileChips
                        items={(a.params ?? []).map((p) => {
                          const item = p as Record<string, string>;
                          return item.name ? `${item.name}(${item.location || "?"})` : "?";
                        })}
                        mono
                      />
                    </>
                  );
                })()}
            </div>

            <Button
              variant="ghost"
              size="icon"
              className="size-7 shrink-0 text-muted-foreground hover:text-destructive"
              onClick={() => onDelete(a.id)}
              aria-label={ui("screen.2bf7036e5e76dc", { v0: a.domain || a.ip || a.url || a.app_name || a.id })}
            >
              <Trash2Icon className="size-3.5" />
            </Button>
          </div>
        );
      })}
    </div>
  );
}
