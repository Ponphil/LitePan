import assert from "node:assert/strict";
import {
  compareVersions,
  displayVersion,
} from "../src/utils/announcementVersion.ts";

assert.equal(compareVersions("v1.1.0", "v1.2.0"), -1);
assert.equal(compareVersions("v1.2.0", "1.2.0"), 0);
assert.equal(compareVersions("1.1.10", "1.1.9"), 1);
assert.equal(compareVersions("v1.2.0", "v1.2.0Beta"), 1);
assert.equal(compareVersions("v1.2.0Beta", "v1.2.0"), -1);
assert.equal(compareVersions("v1.2.0-rc.1", "v1.2.0"), -1);
assert.equal(compareVersions("v1.2.0-rc.1", "v1.2.0-rc.2"), -1);
assert.equal(compareVersions("v1.2.0-rc.1", "v1.2.0-beta"), 1);
assert.equal(compareVersions("v1.2.0-1", "v1.2.0-rc"), -1);
assert.equal(compareVersions("bad", "v1.2.0"), null);
assert.equal(displayVersion("1.2.0"), "v1.2.0");
assert.equal(displayVersion("v1.2.0"), "v1.2.0");

console.log("announcement version comparison: semver, beta, prerelease checks passed");
