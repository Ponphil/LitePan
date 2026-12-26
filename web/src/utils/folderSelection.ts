export type FolderSelection = {
  id: string;
  name: string;
  path?: string;
  ancestorIds?: string[];
};

export type SelectState = "none" | "checked" | "partial" | "covered";

export function normalizedSelectionPath(path?: string) {
  return `/${(path || "").split("/").filter(Boolean).join("/")}`;
}

function* parentPaths(path: string) {
  for (let i = path.lastIndexOf("/"); i > 0; i = path.lastIndexOf("/", i - 1)) {
    yield path.slice(0, i);
  }
}

// 目录 ID 用于判断层级，路径兼容未携带完整面包屑的选择。
export function indexSelections(items: FolderSelection[]) {
  const ids = new Set<string>();
  const paths = new Set<string>();
  const ancestorIds = new Set<string>();
  const ancestorPaths = new Set<string>();
  for (const item of items) {
    ids.add(String(item.id));
    for (const id of item.ancestorIds ?? []) ancestorIds.add(String(id));
    const path = normalizedSelectionPath(item.path);
    paths.add(path);
    for (const parent of parentPaths(path)) ancestorPaths.add(parent);
  }
  return (item: FolderSelection): SelectState => {
    const id = String(item.id);
    if (ids.has(id)) return "checked";
    if (item.ancestorIds?.some((parent) => ids.has(String(parent)))) return "covered";
    const path = normalizedSelectionPath(item.path);
    for (const parent of parentPaths(path)) {
      if (paths.has(parent)) return "covered";
    }
    return ancestorIds.has(id) || ancestorPaths.has(path) ? "partial" : "none";
  };
}

// 当前层一次合并。反向显示时保存的是排除项，包含当前层不能撤销上级的排除。
export function toggleFolderSelection(
  current: FolderSelection[],
  visible: FolderSelection[],
  state: SelectState,
  inverse: boolean,
) {
  const add = inverse ? state === "none" : state !== "checked";
  const relation = indexSelections(visible);
  const next = current.filter((item) => {
    const match = relation(item);
    return match === "none" || (inverse && !add && match === "partial");
  });
  if (add) {
    const added = new Set<string>();
    for (const item of visible) {
      if (!added.has(item.id)) next.push(item);
      added.add(item.id);
    }
  }
  return next;
}
