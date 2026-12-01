"use client";

import * as React from "react";

import { LibraryIcon, PlusIcon, SaveIcon, Settings2Icon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { AssetInterceptRulesEditor } from "@/components/asset-intercept-rules-editor";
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
import { Button } from "@/components/ui/button";
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { taskError } from "@/i18n/task-runtime";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import {
  type AssetInterceptRuleInput,
  MAX_TASK_REMARK_RUNES,
  MAX_TASK_WORKER_COUNT,
  parseWorkerCountInput,
  type TaskCategory,
  type TaskTemplate,
} from "@/lib/types";
import { cn } from "@/lib/utils";

interface TemplateDraft {
  name: string;
  description: string;
  goal: string;
  remark: string;
  categoryID: number | null;
  interceptRules: AssetInterceptRuleInput[];
  workerCount: string; // 输入框用字符串;空/0=用全局默认
}

// TemplateSeed 是「另存为模板」时从创建表单带入的初值。
type TemplateSeed = Pick<
  TemplateDraft,
  "description" | "goal" | "remark" | "categoryID" | "interceptRules" | "workerCount"
>;

interface TaskTemplateManagerProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  templates: TaskTemplate[];
  seed: TemplateSeed | null;
  onCreated: (template: TaskTemplate) => void;
  onUpdated: (template: TaskTemplate) => void;
  onDeleted: (id: number) => void;
}

const emptyDraft = (): TemplateDraft => ({
  name: "",
  description: "",
  goal: "",
  remark: "",
  categoryID: null,
  interceptRules: [],
  workerCount: "",
});

function templateDraft(template: TaskTemplate): TemplateDraft {
  return {
    name: template.name,
    description: template.description,
    goal: template.goal,
    remark: template.remark ?? "",
    categoryID: template.category_id ?? null,
    interceptRules: template.intercept_rules ?? [],
    workerCount: template.worker_count ? String(template.worker_count) : "",
  };
}

function TaskTemplateManager({
  open,
  onOpenChange,
  templates,
  seed,
  onCreated,
  onUpdated,
  onDeleted,
}: TaskTemplateManagerProps) {
  const { t: translate } = useLiveTranslation();
  const [selectedID, setSelectedID] = React.useState<number | null>(null);
  const [draft, setDraft] = React.useState<TemplateDraft>(emptyDraft);
  const [saving, setSaving] = React.useState(false);
  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);
  const [categories, setCategories] = React.useState<TaskCategory[]>([]);
  const [mobilePane, setMobilePane] = React.useState<"list" | "editor">("list");
  const wasOpen = React.useRef(false);

  React.useEffect(() => {
    if (!open) return;
    api
      .taskCategories()
      .then(setCategories)
      .catch(() => setCategories([]));
  }, [open]);

  React.useEffect(() => {
    if (open && !wasOpen.current) {
      if (seed) {
        setSelectedID(null);
        setDraft({
          name: "",
          description: seed.description,
          goal: seed.goal,
          remark: seed.remark,
          categoryID: seed.categoryID,
          interceptRules: seed.interceptRules,
          workerCount: seed.workerCount,
        });
        setMobilePane("editor");
      } else if (templates[0]) {
        setSelectedID(templates[0].id);
        setDraft(templateDraft(templates[0]));
        setMobilePane("list");
      } else {
        setSelectedID(null);
        setDraft(emptyDraft());
        setMobilePane("editor");
      }
    }
    wasOpen.current = open;
  }, [open, seed, templates]);

  const selectTemplate = (template: TaskTemplate) => {
    setSelectedID(template.id);
    setDraft(templateDraft(template));
    setMobilePane("editor");
  };

  const startNew = () => {
    setSelectedID(null);
    setDraft(emptyDraft());
    setMobilePane("editor");
  };

  const updateDraft = (field: "name" | "description" | "goal" | "remark" | "workerCount", value: string) => {
    setDraft((current) => ({ ...current, [field]: value }));
  };

  const patchDraft = (patch: Partial<TemplateDraft>) => {
    setDraft((current) => ({ ...current, ...patch }));
  };

  async function save() {
    const workerCount = parseWorkerCountInput(draft.workerCount);
    if (workerCount == null) {
      toast.error(translate("taskUI.invalidWorkers", { max: MAX_TASK_WORKER_COUNT }));
      return;
    }
    const input = {
      name: draft.name.trim(),
      description: draft.description.trim(),
      goal: draft.goal.trim(),
      remark: draft.remark.trim(),
      category_id: draft.categoryID,
      worker_count: workerCount,
      intercept_rules: draft.interceptRules
        .map((r) => ({ ...r, pattern: r.pattern.trim() }))
        .filter((r) => r.pattern !== ""),
    };
    if (!input.name || !input.description || !input.goal) {
      toast.error(translate("taskUI.templateRequired"));
      return;
    }
    setSaving(true);
    try {
      if (selectedID == null) {
        const created = await api.createTaskTemplate(input);
        onCreated(created);
        setSelectedID(created.id);
        setDraft(templateDraft(created));
        toast.success(translate("taskUI.templateCreated"));
      } else {
        const updated = await api.updateTaskTemplate(selectedID, input);
        onUpdated(updated);
        setDraft(templateDraft(updated));
        toast.success(translate("taskUI.templateUpdated"));
      }
    } catch (error) {
      toast.error(translate("taskUI.saveFailed", { message: taskError(error, translate) }));
    } finally {
      setSaving(false);
    }
  }

  async function remove() {
    if (selectedID == null) return;
    const deletedID = selectedID;
    setDeleting(true);
    try {
      await api.deleteTaskTemplate(deletedID);
      onDeleted(deletedID);
      const next = templates.find((template) => template.id !== deletedID);
      if (next) {
        setSelectedID(next.id);
        setDraft(templateDraft(next));
      } else {
        startNew();
      }
      setDeleteOpen(false);
      toast.success(translate("taskUI.templateDeleted"));
    } catch (error) {
      toast.error(translate("taskUI.deleteError", { message: taskError(error, translate) }));
    } finally {
      setDeleting(false);
    }
  }

  let saveLabel = saving ? translate("taskUI.saving") : translate("taskUI.saveChanges");
  if (!saving && selectedID == null) saveLabel = translate("taskUI.createTemplate");

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent className="grid h-dvh w-full! max-w-none! grid-rows-[auto_auto_minmax(0,1fr)_auto] gap-0 overflow-hidden p-0 sm:w-[48rem]! sm:max-w-[48rem]! lg:h-full lg:grid-rows-[auto_minmax(0,1fr)_auto]">
          <SheetHeader className="mobile-safe-top border-b px-4 py-3.5 sm:px-6 sm:py-5">
            <SheetTitle>{translate("taskUI.templateManagement")}</SheetTitle>
            <SheetDescription className="line-clamp-2 text-xs sm:line-clamp-none sm:text-sm">
              {translate("taskUI.templateManagementHelp")}
            </SheetDescription>
          </SheetHeader>

          {/* 移动端视图切换条：列表 / 编辑表单，避免上下双滚动挤压 */}
          <div className="grid grid-cols-2 gap-1 border-b bg-muted/30 p-2 lg:hidden">
            <Button
              type="button"
              size="sm"
              variant={mobilePane === "list" ? "default" : "ghost"}
              className="h-8 text-xs"
              onClick={() => setMobilePane("list")}
            >
              {translate("mobile.templates.list")} ({templates.length})
            </Button>
            <Button
              type="button"
              size="sm"
              variant={mobilePane === "editor" ? "default" : "ghost"}
              className="h-8 text-xs"
              onClick={() => setMobilePane("editor")}
            >
              {translate("mobile.templates.editor")}
            </Button>
          </div>

          <div className="grid min-h-0 overflow-hidden lg:grid-cols-[15rem_minmax(0,1fr)]">
            <div className={cn("min-h-0 flex-col p-3 lg:flex lg:border-r", mobilePane === "list" ? "flex" : "hidden")}>
              <Button type="button" variant="outline" className="w-full shrink-0" onClick={startNew}>
                <PlusIcon data-icon="inline-start" />
                {translate("taskUI.newTemplate")}
              </Button>
              <ScrollArea className="mt-2 min-h-0 flex-1">
                <div className="flex flex-col gap-1.5 pr-1 sm:pr-2">
                  {templates.length === 0 && (
                    <p className="px-2 py-8 text-center text-muted-foreground text-sm">
                      {translate("taskUI.noTemplates")}
                    </p>
                  )}
                  {templates.map((template) => (
                    <button
                      key={template.id}
                      type="button"
                      className={cn(
                        "min-w-0 rounded-lg border px-3 py-2.5 text-left transition-colors lg:rounded-md lg:border-0 lg:px-2.5 lg:py-2",
                        selectedID === template.id
                          ? "border-primary/40 bg-accent text-accent-foreground"
                          : "bg-card hover:bg-accent/50 lg:bg-transparent",
                      )}
                      onClick={() => selectTemplate(template)}
                    >
                      <span className="block truncate font-medium text-sm">{template.name}</span>
                      <span className="mt-0.5 block truncate text-muted-foreground text-xs">
                        {template.description}
                      </span>
                      {template.remark ? (
                        <span className="mt-0.5 block truncate text-muted-foreground/80 text-xs">
                          {translate("taskUI.templateRemark", { remark: template.remark })}
                        </span>
                      ) : null}
                    </button>
                  ))}
                </div>
              </ScrollArea>
            </div>
            <div
              className={cn(
                "min-h-0 overflow-y-auto lg:block lg:overflow-hidden",
                mobilePane === "editor" ? "block" : "hidden",
              )}
            >
              <ScrollArea className="h-full min-h-0">
                <FieldGroup className="p-4 sm:p-6">
                  <Field>
                    <FieldLabel htmlFor="task-template-name">{translate("taskUI.templateName")}</FieldLabel>
                    <Input
                      id="task-template-name"
                      value={draft.name}
                      maxLength={120}
                      placeholder={translate("taskUI.templateExample")}
                      onChange={(event) => updateDraft("name", event.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="task-template-description">{translate("taskUI.description")}</FieldLabel>
                    <Textarea
                      id="task-template-description"
                      className="min-h-28"
                      value={draft.description}
                      placeholder={translate("taskUI.targetContext")}
                      onChange={(event) => updateDraft("description", event.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="task-template-goal">{translate("taskUI.goal")}</FieldLabel>
                    <Textarea
                      id="task-template-goal"
                      className="min-h-28"
                      value={draft.goal}
                      placeholder={translate("taskUI.goalPlaceholder")}
                      onChange={(event) => updateDraft("goal", event.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="task-template-remark">{translate("taskUI.remarkOptional")}</FieldLabel>
                    <Textarea
                      id="task-template-remark"
                      className="min-h-20"
                      maxLength={MAX_TASK_REMARK_RUNES}
                      value={draft.remark}
                      placeholder={translate("taskUI.templateNotesPlaceholder")}
                      onChange={(event) => updateDraft("remark", event.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="task-template-worker-count">{translate("taskUI.workerCount")}</FieldLabel>
                    <Input
                      id="task-template-worker-count"
                      type="number"
                      min={0}
                      max={MAX_TASK_WORKER_COUNT}
                      className="w-full sm:w-40"
                      placeholder={translate("taskUI.globalDefault")}
                      value={draft.workerCount}
                      onChange={(event) => updateDraft("workerCount", event.target.value)}
                    />
                    <FieldDescription>{translate("taskUI.templateWorkersHelp")}</FieldDescription>
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="task-template-category">{translate("taskUI.category")}</FieldLabel>
                    <NativeSelect
                      id="task-template-category"
                      className="w-full"
                      value={draft.categoryID == null ? "" : String(draft.categoryID)}
                      onChange={(event) =>
                        patchDraft({ categoryID: event.target.value === "" ? null : Number(event.target.value) })
                      }
                    >
                      <NativeSelectOption value="">{translate("taskUI.uncategorized")}</NativeSelectOption>
                      {categories.map((c) => (
                        <NativeSelectOption key={c.id} value={String(c.id)}>
                          {c.name}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <FieldDescription>{translate("taskUI.templateCategoryHelp")}</FieldDescription>
                  </Field>
                  <Field>
                    <FieldLabel>{translate("taskUI.templateRules")}</FieldLabel>
                    <AssetInterceptRulesEditor
                      value={draft.interceptRules}
                      onChange={(rules) => patchDraft({ interceptRules: rules })}
                    />
                    <FieldDescription>{translate("taskUI.templateRulesHelp")}</FieldDescription>
                  </Field>
                </FieldGroup>
              </ScrollArea>
            </div>
          </div>
          <SheetFooter className="mobile-safe-bottom flex-row flex-wrap items-center justify-end gap-2 border-t px-4 py-3 sm:px-6 sm:py-4">
            {selectedID != null && (
              <Button
                type="button"
                variant="destructive"
                size="sm"
                className="mr-auto sm:h-9"
                onClick={() => setDeleteOpen(true)}
              >
                <Trash2Icon data-icon="inline-start" />
                {translate("taskUI.deleteTemplate")}
              </Button>
            )}
            <Button type="button" variant="outline" size="sm" className="sm:h-9" onClick={() => onOpenChange(false)}>
              {translate("taskUI.close")}
            </Button>
            <Button type="button" size="sm" className="sm:h-9" disabled={saving} onClick={() => void save()}>
              {saving ? <Spinner data-icon="inline-start" /> : <SaveIcon data-icon="inline-start" />}
              {saveLabel}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {translate("taskUI.confirmDeleteTemplate", { name: draft.name || translate("taskUI.untitledTemplate") })}
            </AlertDialogTitle>
            <AlertDialogDescription>{translate("taskUI.deleteTemplateHelp")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{translate("taskUI.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              onClick={(event) => {
                event.preventDefault();
                void remove();
              }}
            >
              {deleting && <Spinner data-icon="inline-start" />}
              {deleting ? translate("taskUI.deleting") : translate("taskUI.delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

interface TaskTemplateControlsProps {
  description: string;
  goal: string;
  remark?: string;
  categoryID?: number;
  interceptRules?: AssetInterceptRuleInput[];
  workerCount?: string;
  selectedTemplateID: number | null;
  onSelectedTemplateIDChange: (id: number | null) => void;
  onApply: (template: TaskTemplate) => void;
  portalContainer?: React.RefObject<HTMLElement | null>;
}

export function TaskTemplateControls({
  description,
  goal,
  remark = "",
  categoryID,
  interceptRules,
  workerCount = "",
  selectedTemplateID,
  onSelectedTemplateIDChange,
  onApply,
  portalContainer,
}: TaskTemplateControlsProps) {
  const { t: translate, liveT } = useLiveTranslation();
  const [templates, setTemplates] = React.useState<TaskTemplate[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [templateInputValue, setTemplateInputValue] = React.useState("");
  const [pendingTemplate, setPendingTemplate] = React.useState<TaskTemplate | null>(null);
  const [managerOpen, setManagerOpen] = React.useState(false);
  const [managerSeed, setManagerSeed] = React.useState<TemplateSeed | null>(null);

  const loadTemplates = React.useCallback(async () => {
    setLoading(true);
    try {
      setTemplates(await api.taskTemplates());
    } catch (error) {
      setTemplates([]);
      toast.error(liveT("taskUI.loadTemplatesFailed", { message: taskError(error, liveT) }));
    } finally {
      setLoading(false);
    }
  }, [liveT]);

  React.useEffect(() => {
    void loadTemplates();
  }, [loadTemplates]);

  const selectedTemplate = React.useMemo(
    () => templates.find((template) => template.id === selectedTemplateID) ?? null,
    [selectedTemplateID, templates],
  );

  React.useEffect(() => {
    setTemplateInputValue(selectedTemplate?.name ?? "");
  }, [selectedTemplate]);

  const applyTemplate = (template: TaskTemplate) => {
    onApply(template);
    onSelectedTemplateIDChange(template.id);
    setPendingTemplate(null);
  };

  const chooseTemplate = (template: TaskTemplate | null) => {
    if (!template) {
      setTemplateInputValue("");
      onSelectedTemplateIDChange(null);
      return;
    }
    setTemplateInputValue(template.name);
    const currentWorkerCount = parseWorkerCountInput(workerCount);
    const templateWorkerCount = template.worker_count ?? 0;
    const hasContent =
      description.trim() !== "" ||
      goal.trim() !== "" ||
      remark.trim() !== "" ||
      (currentWorkerCount == null ? workerCount.trim() !== "" : currentWorkerCount !== 0);
    const changesContent =
      description !== template.description ||
      goal !== template.goal ||
      remark !== (template.remark ?? "") ||
      (currentWorkerCount == null ? workerCount.trim() !== "" : currentWorkerCount !== templateWorkerCount);
    if (hasContent && changesContent) {
      setPendingTemplate(template);
      return;
    }
    applyTemplate(template);
  };

  const openManager = (seed: TemplateSeed | null) => {
    setManagerSeed(seed);
    setManagerOpen(true);
  };

  const upsertTemplate = (template: TaskTemplate) => {
    setTemplates((current) => [template, ...current.filter((item) => item.id !== template.id)]);
  };

  const deleteTemplate = (id: number) => {
    setTemplates((current) => current.filter((template) => template.id !== id));
    if (selectedTemplateID === id) onSelectedTemplateIDChange(null);
  };

  let pickerPlaceholder = loading ? translate("taskUI.loadingTemplates") : translate("taskUI.noTaskTemplates");
  if (!loading && templates.length > 0) pickerPlaceholder = translate("taskUI.searchTemplates");

  return (
    <>
      <Field>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <FieldLabel htmlFor="task-template-picker">{translate("taskUI.taskTemplates")}</FieldLabel>
          <div className="flex flex-wrap gap-2">
            <Button type="button" variant="ghost" size="sm" onClick={() => openManager(null)}>
              <Settings2Icon data-icon="inline-start" />
              {translate("taskUI.manageTemplates")}
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={!description.trim() || !goal.trim()}
              onClick={() =>
                openManager({
                  description,
                  goal,
                  remark,
                  categoryID: categoryID ?? null,
                  interceptRules: interceptRules ?? [],
                  workerCount,
                })
              }
            >
              <SaveIcon data-icon="inline-start" />
              {translate("taskUI.saveAsTemplate")}
            </Button>
          </div>
        </div>
        <Combobox
          items={templates}
          itemToStringLabel={(template) => template.name}
          itemToStringValue={(template) => String(template.id)}
          inputValue={templateInputValue}
          onInputValueChange={(value) => setTemplateInputValue(value)}
          value={selectedTemplate}
          onValueChange={chooseTemplate}
        >
          <ComboboxInput
            id="task-template-picker"
            className="w-full"
            placeholder={pickerPlaceholder}
            disabled={loading || templates.length === 0}
            showClear
          />
          <ComboboxContent portalContainer={portalContainer}>
            <ComboboxEmpty>{translate("taskUI.noMatchingTemplates")}</ComboboxEmpty>
            <ComboboxList>
              {(template) => (
                <ComboboxItem key={template.id} value={template}>
                  <LibraryIcon />
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-medium text-sm">{template.name}</p>
                    {template.description && (
                      <p className="truncate text-muted-foreground text-xs">{template.description}</p>
                    )}
                  </div>
                </ComboboxItem>
              )}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>
        <FieldDescription>{translate("taskUI.applyTemplateHelp")}</FieldDescription>
      </Field>

      <AlertDialog
        open={pendingTemplate != null}
        onOpenChange={(open) => {
          if (open) return;
          setPendingTemplate(null);
          setTemplateInputValue(selectedTemplate?.name ?? "");
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {translate("taskUI.confirmApplyTemplate", { name: pendingTemplate?.name })}
            </AlertDialogTitle>
            <AlertDialogDescription>{translate("taskUI.overwriteTemplateHelp")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{translate("taskUI.cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => pendingTemplate && applyTemplate(pendingTemplate)}>
              {translate("taskUI.overwrite")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <TaskTemplateManager
        open={managerOpen}
        onOpenChange={setManagerOpen}
        templates={templates}
        seed={managerSeed}
        onCreated={upsertTemplate}
        onUpdated={upsertTemplate}
        onDeleted={deleteTemplate}
      />
    </>
  );
}
