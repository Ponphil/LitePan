import assert from "node:assert/strict";
import { useOrganizePlanPreview } from "../src/composables/useOrganizePlanPreview.ts";

const preview = useOrganizePlanPreview();
const actions = [
  { kind: "ensure_dir", id: "film", target_parent_id: "root", target_name: "电影" },
  { kind: "ensure_dir", id: "show", target_parent_id: "root", target_name: "剧集" },
  ...["movie", "tv", "tv"].map((media_kind, i) => ({
    kind: "relocate",
    id: String(i),
    target_parent_id: media_kind === "tv" ? "ref:show" : "ref:film",
    metadata: { media_kind, tmdb_id: "12345", group_uid: `group-${i}` },
  })),
];
preview.loadPlan({ target_root_id: "root", actions });
const groups = preview.groups.value;
assert.equal(groups.length, 2);
assert.notEqual(groups[0].key, groups[1].key);
assert.deepEqual(groups.map((g) => [g.tmdbUrl, g.targetRelativePath, g.actionCount]), [
  ["https://www.themoviedb.org/movie/12345", "电影", 1],
  ["https://www.themoviedb.org/tv/12345", "剧集", 2],
]);
