"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import { Search } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from "@/components/ui/command";
import { getSidebarItems, type NavMainItem } from "@/navigation/sidebar/sidebar-items";

type SearchItem = {
  id: string;
  group: string;
  label: string;
  url: string;
  icon?: NavMainItem["icon"];
  disabled?: boolean;
  newTab?: boolean;
};

function groupItems(items: SearchItem[]) {
  const groups = [...new Set(items.map((item) => item.group))];
  return groups.map((group) => ({
    group,
    items: items.filter((item) => item.group === group),
  }));
}

export function MobileSearchButton() {
  const { t } = useTranslation();
  const router = useRouter();
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");

  const searchItems: SearchItem[] = getSidebarItems(t)
    .flatMap((group) =>
      group.items.flatMap((item) =>
        item.subItems
          ? item.subItems.map((sub) => ({ ...sub, group: item.title, label: sub.title }))
          : [{ ...item, group: group.label ?? t("common.other"), label: item.title }],
      ),
    )
    .filter((item) => !item.disabled && !item.url.includes("coming-soon"));

  const handleOpenChange = (value: boolean) => {
    setOpen(value);
    if (!value) setQuery("");
  };

  const handleSelect = (item: SearchItem) => {
    if (item.disabled) return;
    handleOpenChange(false);
    if (item.newTab) {
      window.open(item.url, "_blank", "noopener,noreferrer");
    } else {
      router.push(item.url);
    }
  };

  return (
    <>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="size-9 rounded-full"
        onClick={() => handleOpenChange(true)}
        aria-label={t("common.search")}
      >
        <Search className="size-[18px]" aria-hidden="true" />
      </Button>
      <CommandDialog open={open} onOpenChange={handleOpenChange}>
        <Command>
          <CommandInput placeholder={t("search.placeholder")} value={query} onValueChange={setQuery} />
          <CommandList>
            <CommandEmpty>{t("search.empty")}</CommandEmpty>
            {groupItems(searchItems).map(({ group, items }, index) => (
              <React.Fragment key={group}>
                {index > 0 && <CommandSeparator />}
                <CommandGroup heading={group}>
                  {items.map((item) => (
                    <CommandItem
                      key={`${group}-${item.id}`}
                      value={`${item.group} ${item.label}`}
                      onSelect={() => handleSelect(item)}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        {item.icon && <item.icon className="size-4 shrink-0" />}
                        <span className="truncate">{item.label}</span>
                      </span>
                    </CommandItem>
                  ))}
                </CommandGroup>
              </React.Fragment>
            ))}
          </CommandList>
        </Command>
      </CommandDialog>
    </>
  );
}
