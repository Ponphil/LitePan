interface ParsedVersion {
  core: [number, number, number];
  pre: string[];
}

function parseVersion(value: string): ParsedVersion | null {
  const text = String(value || "")
    .trim()
    .replace(/^v/i, "")
    .replace(/(\d)Beta$/i, "$1-Beta");
  const match = text.match(/^(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/);
  if (!match) return null;
  return {
    core: [Number(match[1]), Number(match[2] || 0), Number(match[3] || 0)],
    pre: match[4] ? match[4].split(".") : [],
  };
}

/** 比较两个版本；任一版本无效时返回 null。 */
export function compareVersions(leftValue: string, rightValue: string): number | null {
  const left = parseVersion(leftValue);
  const right = parseVersion(rightValue);
  if (!left || !right) return null;
  for (let i = 0; i < 3; i += 1) {
    if (left.core[i] !== right.core[i]) return left.core[i] - right.core[i];
  }
  if (!left.pre.length && !right.pre.length) return 0;
  if (!left.pre.length) return 1;
  if (!right.pre.length) return -1;
  const length = Math.max(left.pre.length, right.pre.length);
  for (let i = 0; i < length; i += 1) {
    const x = left.pre[i];
    const y = right.pre[i];
    if (x === undefined) return -1;
    if (y === undefined) return 1;
    const xNum = /^\d+$/.test(x);
    const yNum = /^\d+$/.test(y);
    if (xNum && yNum) {
      const diff = Number(x) - Number(y);
      if (diff) return diff;
    } else if (xNum !== yNum) {
      return xNum ? -1 : 1;
    } else if (x !== y) {
      return x < y ? -1 : 1;
    }
  }
  return 0;
}

export function displayVersion(value: string): string {
  const text = String(value || "").trim();
  return /^[vV]/.test(text) ? text : `v${text}`;
}
