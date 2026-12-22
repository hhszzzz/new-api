export const meta = {
  apiVersion: 1,
  key: "param-override",
  name: { en: "Global parameter override", zh: "全局参数覆盖" },
  description: {
    en: "Applies global or group parameter rules before channel overrides",
    zh: "在渠道覆盖前应用全局或分组参数规则",
  },
  version: "1.0.0",
  author: { name: "QuantumNous" },
  configSchema: {
    type: "object",
    properties: {
      override: {
        type: "object",
        format: "json",
        title: { en: "Parameter override", zh: "参数覆盖" },
        description: {
          en: "Same syntax as the channel parameter override",
          zh: "语法与渠道参数覆盖相同",
        },
        default: {},
        examples: [
          {
            operations: [
              {
                path: "temperature",
                mode: "set",
                value: 0.7,
                conditions: [{ path: "model", mode: "prefix", value: "gpt-" }],
              },
              { path: "metadata", mode: "delete" },
              {
                path: "X-Request-Source",
                mode: "set_header",
                value: "new-api",
              },
            ],
          },
        ],
      },
    },
  },
  samples: [
    {
      name: { en: "Plain chat", zh: "普通对话" },
      lang: "en",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [
          {
            role: "user",
            content: "Explain what an API rate limit is in two sentences.",
          },
        ],
      },
    },
    {
      name: { en: "Plain chat", zh: "普通对话" },
      lang: "zh",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [{ role: "user", content: "用两句话解释什么是 API 限流。" }],
      },
    },
  ],
};

const REJECT_CODE = /^[a-z0-9_.-]{1,64}$/;
const MEDIA_REFERENCE = /\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]/;
const MAX_PATCH_OPS = 512;
const MAX_HEADERS = 64;
const MAX_ERROR_CHARS = 256;

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function sameValue(left, right) {
  if (left === right) return true;
  if (Array.isArray(left)) {
    if (!Array.isArray(right) || left.length !== right.length) return false;
    for (let i = 0; i < left.length; i++) {
      if (!sameValue(left[i], right[i])) return false;
    }
    return true;
  }
  if (!isObject(left) || !isObject(right)) return false;
  const keys = Object.keys(left);
  if (keys.length !== Object.keys(right).length) return false;
  for (const key of keys) {
    if (!Object.prototype.hasOwnProperty.call(right, key) || !sameValue(left[key], right[key])) return false;
  }
  return true;
}

function pointer(path, key) {
  return path + "/" + String(key).replace(/~/g, "~0").replace(/\//g, "~1");
}

function containsMediaReference(value) {
  if (typeof value === "string") return MEDIA_REFERENCE.test(value);
  if (Array.isArray(value)) return value.some(containsMediaReference);
  if (isObject(value)) return Object.values(value).some(containsMediaReference);
  return false;
}

function containsUnsafeInteger(value) {
  if (typeof value === "number") return Number.isInteger(value) && !Number.isSafeInteger(value);
  if (Array.isArray(value)) return value.some(containsUnsafeInteger);
  if (isObject(value)) return Object.values(value).some(containsUnsafeInteger);
  return false;
}

function addOperation(ops, operation) {
  ops.push(operation);
  return ops.length <= MAX_PATCH_OPS;
}

// Patch operations that turn before into after, touching only what changed.
// The body seen here has "[media:N]" in place of inline media, and a patch
// value may not carry one, so unchanged subtrees are never rewritten. Arrays
// keep their common head and tail, which covers prepending, appending and
// removing items.
function diff(path, before, after, ops) {
  if (sameValue(before, after)) return true;
  if (isObject(before) && isObject(after)) {
    for (const key of Object.keys(before)) {
      if (!Object.prototype.hasOwnProperty.call(after, key) && !addOperation(ops, { op: "remove", path: pointer(path, key) })) return false;
    }
    for (const key of Object.keys(after)) {
      if (Object.prototype.hasOwnProperty.call(before, key)) {
        if (!diff(pointer(path, key), before[key], after[key], ops)) return false;
      } else if (!addOperation(ops, { op: "add", path: pointer(path, key), value: after[key] })) return false;
    }
    return true;
  }
  if (!Array.isArray(before) || !Array.isArray(after)) {
    return addOperation(ops, { op: "replace", path: path, value: after });
  }
  let start = 0;
  while (start < before.length && start < after.length && sameValue(before[start], after[start])) start++;
  let beforeEnd = before.length;
  let afterEnd = after.length;
  while (beforeEnd > start && afterEnd > start && sameValue(before[beforeEnd - 1], after[afterEnd - 1])) {
    beforeEnd--;
    afterEnd--;
  }
  const paired = Math.min(beforeEnd, afterEnd) - start;
  for (let i = start; i < start + paired; i++) {
    if (!diff(pointer(path, i), before[i], after[i], ops)) return false;
  }
  for (let i = beforeEnd - 1; i >= start + paired; i--) {
    if (!addOperation(ops, { op: "remove", path: pointer(path, i) })) return false;
  }
  for (let i = start + paired; i < afterEnd; i++) {
    if (!addOperation(ops, { op: "add", path: pointer(path, i), value: after[i] })) return false;
  }
  return true;
}

// Compresses a recursive diff without ever writing a media placeholder.
// Changed subtrees with no media can be replaced as a unit; subtrees with
// media are split until their changed paths can be represented safely.
function compactDiff(path, before, after, ops) {
  if (sameValue(before, after)) return true;
  if (!containsMediaReference(after) && !containsUnsafeInteger(after)) {
    return addOperation(ops, { op: "replace", path: path, value: after });
  }
  if (isObject(before) && isObject(after)) {
    for (const key of Object.keys(before)) {
      if (!Object.prototype.hasOwnProperty.call(after, key)) {
        if (!addOperation(ops, { op: "remove", path: pointer(path, key) })) return false;
      }
    }
    for (const key of Object.keys(after)) {
      if (Object.prototype.hasOwnProperty.call(before, key)) {
        if (!compactDiff(pointer(path, key), before[key], after[key], ops)) return false;
      } else {
        if (containsMediaReference(after[key]) || containsUnsafeInteger(after[key])) return false;
        if (!addOperation(ops, { op: "add", path: pointer(path, key), value: after[key] })) return false;
      }
    }
    return true;
  }
  if (!Array.isArray(before) || !Array.isArray(after)) return false;

  let start = 0;
  while (start < before.length && start < after.length && sameValue(before[start], after[start])) start++;
  let beforeEnd = before.length;
  let afterEnd = after.length;
  while (beforeEnd > start && afterEnd > start && sameValue(before[beforeEnd - 1], after[afterEnd - 1])) {
    beforeEnd--;
    afterEnd--;
  }
  const paired = Math.min(beforeEnd, afterEnd) - start;
  for (let index = start; index < start + paired; index++) {
    if (!compactDiff(pointer(path, index), before[index], after[index], ops)) return false;
  }
  for (let index = beforeEnd - 1; index >= start + paired; index--) {
    if (!addOperation(ops, { op: "remove", path: pointer(path, index) })) return false;
  }
  for (let index = start + paired; index < afterEnd; index++) {
    if (containsMediaReference(after[index]) || containsUnsafeInteger(after[index])) return false;
    if (!addOperation(ops, { op: "add", path: pointer(path, index), value: after[index] })) return false;
  }
  return true;
}

function reject(code, message) {
  return { action: "reject", code: code, message: message };
}

export function outbound(ctx, req) {
  const override = (ctx.config || {}).override;
  if (!isObject(override) || Object.keys(override).length === 0) return { action: "continue" };

  const result = utils.paramOverride(req.body, override);
  if (result.reject) {
    // An override's own error code may use any spelling; the result code
    // may not.
    const code = String(result.reject.code || "").toLowerCase();
    const rejected = {
      action: "reject",
      code: REJECT_CODE.test(code) ? code : "param_override_rejected",
    };
    if (result.reject.message) {
      rejected.message = Array.from(String(result.reject.message)).slice(0, MAX_ERROR_CHARS).join("");
    }
    return rejected;
  }

  const ops = [];
  const completeDiff = diff("", req.body, result.body, ops);
  if (ops.some((op) => Object.prototype.hasOwnProperty.call(op, "value") && containsMediaReference(op.value))) {
    return reject("param_override_media_reference", "The parameter override cannot add or replace a media reference");
  }
  if (!completeDiff || ops.length > MAX_PATCH_OPS) {
    const compacted = [];
    if (!compactDiff("", req.body, result.body, compacted) || compacted.length > MAX_PATCH_OPS) {
      return reject("param_override_too_many_changes", "The parameter override changes too many values to apply safely");
    }
    if (compacted.some((op) => Object.prototype.hasOwnProperty.call(op, "value") && containsMediaReference(op.value))) {
      return reject("param_override_media_reference", "The parameter override cannot add or replace a media reference");
    }
    ops.splice(0, ops.length, ...compacted);
  }

  const effects = [];
  if (ops.length > 0) effects.push({ type: "json.patch", ops: ops });
  const headers = result.headers || {};
  const set = isObject(headers.set) ? headers.set : {};
  const remove = Array.isArray(headers.remove) ? headers.remove : [];
  if (Object.keys(set).length + remove.length > MAX_HEADERS) {
    return reject("param_override_too_many_headers", "The parameter override changes too many headers");
  }
  if (Object.keys(set).length > 0 || remove.length > 0) effects.push({ type: "header.patch", set: set, remove: remove });
  return { action: "continue", effects: effects };
}
