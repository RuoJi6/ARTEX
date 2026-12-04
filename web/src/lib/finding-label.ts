// 漏洞名称在所有界面上统一展示为「#编号 名称」,方便快速识别具体漏洞。
// 编号口径:优先用独立 findings 表的行 id(finding_id),旧节点回退到节点 id。

export function findingDisplayId(finding: { id: string; finding_id?: string | null }): string {
  return String(finding.finding_id ?? finding.id);
}

export function findingDisplayName(
  finding: {
    id: string;
    finding_id?: string | null;
    name?: string | null;
    vulnclass?: string | null;
    summary?: string | null;
  },
  fallback = "",
  includeSummary = false,
): string {
  const candidates: (string | null | undefined)[] = [finding.name, finding.vulnclass];
  if (includeSummary) candidates.push(finding.summary);
  const title = candidates.find((value) => value?.trim()) ?? fallback;
  const id = findingDisplayId(finding);
  if (!id) return title;
  return title ? `#${id} ${title}` : `#${id}`;
}
