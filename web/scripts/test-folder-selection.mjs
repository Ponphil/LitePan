import assert from "node:assert/strict";
import { indexSelections, toggleFolderSelection } from "../src/utils/folderSelection.ts";

const a = { id: "10", name: "电影", path: "/电影" };
const b = { id: "11", name: "电影节", path: "/电影节" };
const c = { id: "12", name: "剧集", path: "/剧集" };
const child = { id: "20", name: "科幻", path: "/电影/科幻", ancestorIds: ["10"] };
const state = indexSelections([child, c]);
assert.equal(state(a), "partial");
assert.equal(state(b), "none");
assert.equal(state(c), "checked");
assert.equal(indexSelections([a])({ ...child, path: undefined }), "covered");
assert.equal(indexSelections([a])({ ...child, ancestorIds: undefined }), "covered");

// 筛选后的全选和取消只影响当前层可见项。反向模式中的选项是排除目录。
const toggle = toggleFolderSelection;
assert.deepEqual(toggle([c, child], [a, b], "partial", false), [c, a, b]);
assert.deepEqual(toggle([c, a, b], [a, b], "checked", false), [c]);
assert.deepEqual(toggle([c], [a, b], "none", true), [c, a, b]);
assert.deepEqual(toggle([c, child], [a], "partial", true), [c]);
assert.deepEqual(toggle([a], [child], "checked", true), [a]);
assert.deepEqual(toggle([], [a, a], "none", false), [a]);

// 统计 ID 读取次数，避免依赖机器速度或只验证最终选择结果。
let reads = 0;
const many = Array.from({ length: 2000 }, (_, i) => ({
  get id() { reads++; return String(i); }, name: String(i), path: "/" + i,
}));
const all = toggle([], many, "none", false);
assert.equal(all.length, many.length);
const checked = indexSelections(all);
assert.ok(many.every((item) => checked(item) === "checked"));
assert.deepEqual(toggle(all, many, "checked", false), []);
assert.ok(reads < 20 * many.length, "全选或勾选状态计算仍反复扫描已选项");
