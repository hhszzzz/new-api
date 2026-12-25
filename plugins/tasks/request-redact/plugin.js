const CATEGORIES = ["email", "phone", "id_card", "bank_card", "api_key", "ipv4"];
// IPv4 is off by default: version numbers and sample addresses look the same.
const DEFAULT_CATEGORIES = ["email", "phone", "id_card", "bank_card", "api_key"];
const MAX_REPLY_HOLD = 8192;
const MAX_REPLY_MASKS = 1024;
const MAX_PLUGIN_EFFECTS = 32;
const MAX_STREAM_API_KEY_LENGTH = 1024;
const MAX_TEXT_CHANGES = 4096;

export const meta = {
  apiVersion: 1,
  key: "request-redact",
  name: { en: "Request redaction", zh: "请求脱敏" },
  description: {
    en: "Redacts personal data and keys in readable requests, with optional reply masking",
    zh: "脱敏可读取请求内容中的个人信息和密钥，并可选遮盖模型回复",
  },
  version: "2.0.0",
  author: { name: "QuantumNous" },
  configSchema: {
    type: "object",
    properties: {
      categories: {
        type: "array",
        title: { en: "Built-in types", zh: "内置类型" },
        description: {
          en: "Types of information to replace",
          zh: "要替换的信息类型",
        },
        default: DEFAULT_CATEGORIES,
        uniqueItems: true,
        items: {
          type: "string",
          title: { en: "Type", zh: "类型" },
          description: { en: "Type of information", zh: "信息类型" },
          enum: CATEGORIES,
          enumTitles: [
            { en: "Email addresses", zh: "邮箱地址" },
            { en: "Phone numbers", zh: "电话号码" },
            { en: "ID card numbers", zh: "身份证号" },
            { en: "Bank card numbers", zh: "银行卡号" },
            { en: "API keys and tokens", zh: "API 密钥和令牌" },
            { en: "IPv4 addresses", zh: "IPv4 地址" },
          ],
        },
      },
      rules: {
        type: "array",
        title: { en: "Custom rules", zh: "自定义规则" },
        description: {
          en: "Regular expressions applied after the built-in types",
          zh: "在内置类型之后应用的正则表达式",
        },
        default: [],
        maxItems: 50,
        items: {
          type: "object",
          title: { en: "Rule", zh: "规则" },
          description: { en: "Text to replace", zh: "要替换的文本" },
          required: ["pattern"],
          properties: {
            pattern: {
              type: "string",
              format: "regex",
              title: { en: "Regular expression", zh: "正则表达式" },
              description: {
                en: "Text that matches is replaced",
                zh: "匹配到的文本会被替换",
              },
              minLength: 1,
              maxLength: 1024,
              examples: ["EMP-\\d{6}"],
            },
            replacement: {
              type: "string",
              title: { en: "Replacement text", zh: "替换文本" },
              description: {
                en: "Text that replaces a match; must not contain a media reference or match an active rule",
                zh: "用于替换匹配的文本，不能包含媒体引用或再次命中已启用的规则",
              },
              maxLength: 64,
              examples: ["[EMPLOYEE_ID]"],
            },
            id: {
              type: "string",
              title: { en: "Rule ID", zh: "规则 ID" },
              description: {
                en: "Log label for a match, defaulting to its rule position",
                zh: "命中时记录为日志标签，留空时使用规则顺序",
              },
              maxLength: 64,
              examples: ["employee-id"],
            },
          },
        },
      },
      replacement: {
        type: "string",
        title: { en: "Default replacement text", zh: "默认替换文本" },
        description: {
          en: "Text that replaces a match; must not contain a media reference or match an active rule",
          zh: "用于替换匹配的文本，不能包含媒体引用或再次命中已启用的规则",
        },
        default: "[REDACTED]",
        minLength: 1,
        maxLength: 64,
      },
      unreadable: {
        type: "string",
        title: { en: "Unreadable content", zh: "无法读取的内容" },
        description: {
          en: "Action when a document or serialized tool JSON cannot be inspected",
          zh: "文档或工具 JSON 无法检查时的处理方式",
        },
        enum: ["reject", "allow"],
        enumTitles: [
          { en: "Reject the request", zh: "拒绝请求" },
          { en: "Allow it", zh: "放行" },
        ],
        default: "reject",
      },
      unrewritable: {
        type: "string",
        title: { en: "Unrewritable matches", zh: "无法改写的命中" },
        description: {
          en: "Action when matching content cannot be rewritten safely",
          zh: "命中的内容无法安全改写时的处理方式",
        },
        enum: ["reject", "allow"],
        enumTitles: [
          { en: "Reject the request", zh: "拒绝请求" },
          { en: "Allow it", zh: "放行" },
        ],
        default: "reject",
      },
      verify: {
        type: "boolean",
        title: { en: "Verify before sending", zh: "发送前检查" },
        description: {
          en: "Whether the redacted request is checked again for remaining matches",
          zh: "是否再次检查脱敏后的请求中是否仍有命中",
        },
        default: true,
      },
      replies: {
        type: "boolean",
        title: { en: "Mask replies", zh: "遮盖回复" },
        description: {
          en: "Also mask these types and rules in model replies",
          zh: "同时遮盖模型回复中的这些类型和规则",
        },
        default: false,
      },
    },
  },
  samples: [
    {
      name: { en: "Email and phone number", zh: "邮箱和电话号码" },
      lang: "en",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [
          {
            role: "user",
            content: "Write a short note to jane.doe@example.com saying she can reach me at +14155550123 after 5 pm.",
          },
        ],
      },
      reply: "Hi Jane (jane.doe@example.com), feel free to call me at +14155550123 any time after 5 pm.",
    },
    {
      name: { en: "Email and phone number", zh: "邮箱和电话号码" },
      lang: "zh",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [
          {
            role: "user",
            content: "帮我给 zhang.wei@example.cn 写一条消息，告诉他下午五点后可以打 13812345678 找我。",
          },
        ],
      },
      reply: "张伟你好（zhang.wei@example.cn），下午五点后可以拨打 13812345678 联系我。",
    },
  ],
};

const ID_CARD_WEIGHTS = [7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2];
const ID_CARD_CHECK_CODES = "10X98765432";

// Mainland resident ID: area, birth date, sequence and the check code of
// GB 11643-1999.
function validIdCard(value) {
  let sum = 0;
  for (let i = 0; i < 17; i++) sum += Number(value[i]) * ID_CARD_WEIGHTS[i];
  return ID_CARD_CHECK_CODES[sum % 11] === value[17].toUpperCase();
}

function passesLuhn(value) {
  const digits = value.replace(/[ -]/g, "");
  let sum = 0;
  for (let i = 0; i < digits.length; i++) {
    let digit = Number(digits[digits.length - 1 - i]);
    if (i % 2 === 1) {
      digit *= 2;
      if (digit > 9) digit -= 9;
    }
    sum += digit;
  }
  return sum % 10 === 0;
}

// Real keys are random and carry digits; this keeps out prose such as a long
// hyphenated name after "sk-".
function looksRandom(value) {
  return /\d/.test(value) && /[A-Za-z]/.test(value);
}

// Asset names such as icon@2x.png have the shape of an address.
function isNotFileName(value) {
  return !/\.(?:png|jpe?g|gif|webp|svg)$/i.test(value);
}

// Loopback and unspecified addresses identify no one.
function isRoutableAddress(value) {
  return !/^(?:0|127)\./.test(value);
}

// Conservative shapes: each one needs a boundary on both sides, and numbers
// pass their check digit before anything is replaced. Order matters: an
// email such as 13812345678@qq.com is replaced whole before the phone rule
// runs.
const BUILT_IN_RULES = {
  api_key: {
    regex:
      /\b(?:sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|gh[opsur]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}|xox[abposr]-[A-Za-z0-9-]{10,})(?![A-Za-z0-9_-])|\b([Bb]earer[ \t]+)[A-Za-z0-9._~+/-]{20,}=*/g,
    valid: looksRandom,
    keepPrefix: true,
  },
  email: {
    regex: /\b[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9-]{1,63}(?:\.[A-Za-z0-9-]{1,63}){0,8}\.[A-Za-z]{2,24}\b/g,
    valid: isNotFileName,
  },
  id_card: {
    regex: /\b[1-8]\d{5}(?:18|19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b/g,
    valid: validIdCard,
  },
  // Payment cards start with 2-6, which also keeps out millisecond timestamps.
  bank_card: {
    regex: /\b[2-6]\d{12,18}\b|\b[2-6]\d{3}(?:[ -]\d{4}){3}(?:[ -]\d{1,3})?\b/g,
    valid: passesLuhn,
  },
  // Mainland mobile numbers, optionally grouped 3-4-4, and E.164 numbers
  // with their leading plus.
  phone: {
    regex: /(?<![A-Za-z0-9_+])\+[1-9]\d{7,14}\b|\b1[3-9]\d(?:[ -]?\d{4}){2}\b/g,
  },
  ipv4: {
    regex: /(?<![A-Za-z0-9_.])(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?![A-Za-z0-9_]|\.\d)/g,
    valid: isRoutableAddress,
  },
};
const BUILT_IN_ORDER = ["api_key", "email", "id_card", "bank_card", "phone", "ipv4"];
const BUILT_IN_REPLY_WINDOW = {
  api_key: MAX_STREAM_API_KEY_LENGTH,
  email: 665,
  id_card: 18,
  bank_card: 23,
  phone: 16,
  ipv4: 15,
};

const MEDIA_REFERENCE = /\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]/;
const SUPPORTED_FORMATS = [
  "openai",
  "openai_responses",
  "openai_responses_compaction",
  "claude",
  "gemini",
  "embedding",
  "rerank",
  "openai_image",
  "openai_audio",
  "openai_realtime",
  "openai_alpha_search",
  "deepseek_tools",
  "task",
  "mj_proxy",
];
const SUPPORTED_REPLY_FORMATS = ["openai", "openai_responses", "claude", "gemini", "openai_realtime"];

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function mediaIndex(ref) {
  const match = /^\[media:(\d+)(?::[0-9a-f]{32})?\]$/.exec(ref);
  if (!match) return null;
  const index = Number(match[1]);
  return Number.isSafeInteger(index) && String(index) === match[1] ? index : null;
}

// policies resolves the explicit options and the finalCheck off value of
// saved older configs, which allowed unchecked and unrewritable content and
// turned off the final verification.
function policies(config) {
  const legacyOff = config.finalCheck === "off";
  const unreadable = config.unreadable !== undefined ? config.unreadable : legacyOff ? "allow" : "reject";
  const unrewritable = config.unrewritable !== undefined ? config.unrewritable : legacyOff ? "allow" : "reject";
  const verify = config.verify !== undefined ? config.verify === true : !legacyOff;
  return {
    unreadable: unreadable === "allow" ? "allow" : "reject",
    unrewritable: unrewritable === "allow" ? "allow" : "reject",
    verify: verify,
  };
}

// Built-in types in their fixed order, then the custom rules. A custom rule
// without an id is named by its position in the list: rule-1, rule-2. Go-style
// patterns often start with (?i); JavaScript takes it as a flag.
function activeRules(config) {
  const defaultReplacement = config.replacement || "[REDACTED]";
  if (MEDIA_REFERENCE.test(defaultReplacement)) {
    throw new Error("Replacement text must not contain a media reference");
  }
  const categories = Array.isArray(config.categories) ? config.categories : DEFAULT_CATEGORIES;
  const rules = [];
  for (const category of BUILT_IN_ORDER) {
    if (!categories.includes(category)) continue;
    const builtIn = BUILT_IN_RULES[category];
    rules.push({
      id: category,
      category: category,
      regex: builtIn.regex,
      valid: builtIn.valid,
      keepPrefix: builtIn.keepPrefix === true,
      replacement: defaultReplacement,
      count: 0,
      replyWindow: BUILT_IN_REPLY_WINDOW[category],
      replyWindowFinite: category !== "api_key",
      streamLongToken: category === "api_key",
    });
  }
  const customRules = Array.isArray(config.rules) ? config.rules : [];
  for (let i = 0; i < customRules.length; i++) {
    const rule = customRules[i];
    if (!isObject(rule) || !rule.pattern) continue;
    const id = rule.id || "rule-" + (i + 1);
    const replacement = rule.replacement || defaultReplacement;
    if (MEDIA_REFERENCE.test(replacement)) {
      throw new Error('Replacement for rule "' + id + '" must not contain a media reference');
    }
    let source = String(rule.pattern);
    let flags = "g";
    if (source.startsWith("(?i)")) {
      source = source.slice(4);
      flags = "gi";
    }
    let regex;
    try {
      regex = new RegExp(source, flags);
    } catch {
      throw new Error('Rule "' + id + '" has an invalid regular expression');
    }
    const window = utils.regexWindow(source);
    rules.push({
      id: id,
      category: "custom",
      regex: regex,
      keepPrefix: false,
      replacement: replacement,
      count: 0,
      replyWindow: window.window,
      replyWindowFinite: window.finite,
      streamLongToken: false,
    });
  }
  return rules;
}

function ruleMatchesText(rule, text) {
  const flags = rule.regex.flags.includes("g") ? rule.regex.flags : rule.regex.flags + "g";
  const regex = new RegExp(rule.regex.source, flags);
  for (const match of text.matchAll(regex)) {
    if (match[0] === "") continue;
    if (!rule.valid || rule.valid(match[0])) return true;
  }
  return false;
}

function replyHold(config, rules) {
  if (config.replies !== true) return 0;
  let longest = 0;
  for (const rule of rules) {
    if (!rule.replyWindowFinite && !rule.streamLongToken) {
      throw new Error("Reply rules must use a bounded, stream-safe regular expression");
    }
    longest = Math.max(longest, rule.replyWindow || 0);
  }
  if (longest > MAX_REPLY_HOLD) {
    throw new Error("Reply rules must fit within an 8192-character stream window");
  }
  return longest;
}

function replyFindings(rules) {
  return rules.filter((rule) => rule.count > 0).map((rule) => ({ rule: rule.id, category: rule.category, count: rule.count }));
}

function applyRule(text, rule) {
  let count = 0;
  const result = text.replace(rule.regex, function (match, prefix) {
    if (match === "" || (rule.valid && !rule.valid(match))) return match;
    count++;
    return (rule.keepPrefix && prefix ? prefix : "") + rule.replacement;
  });
  return { text: result, count: count };
}

// Runs when an instance is saved, so rules that cannot compile and
// replacements that would match an active rule are refused there.
export function validateConfig(config) {
  const normalized = config || {};
  const rules = activeRules(normalized);
  replyHold(normalized, rules);
  const referenceRules = activeRules(normalized);
  const defaultReplacement = normalized.replacement || "[REDACTED]";
  for (const rule of referenceRules) {
    if (ruleMatchesText(rule, defaultReplacement)) {
      throw new Error('Replacement text matches rule "' + rule.id + '"');
    }
  }
  const customRules = Array.isArray(normalized.rules) ? normalized.rules : [];
  for (let i = 0; i < customRules.length; i++) {
    const rule = customRules[i];
    if (!isObject(rule) || !rule.pattern || !rule.replacement) continue;
    const id = rule.id || "rule-" + (i + 1);
    for (const active of referenceRules) {
      if (ruleMatchesText(active, rule.replacement)) {
        throw new Error('Replacement for rule "' + id + '" matches rule "' + active.id + '"');
      }
    }
  }
}

// redact applies every rule to text and returns the new text and the id of
// the first rule that matched, "" when none did.
function redact(rules, text) {
  let first = "";
  for (const rule of rules) {
    const applied = applyRule(text, rule);
    if (applied.count > 0 && first === "") first = rule.id;
    text = applied.text;
    rule.count += applied.count;
  }
  return { text: text, ruleId: first };
}

function firstRemainingMatch(rules, text) {
  for (const rule of rules) {
    if (ruleMatchesText(rule, text)) return rule.id;
  }
  return "";
}

function reject(ruleId) {
  return { action: "reject", code: "sensitive_content", ruleId: ruleId || "sensitive_content" };
}

// redactSerialized rewrites only string tokens inside a serialized JSON value,
// preserving number spellings, duplicate keys and all other source bytes.
function redactSerialized(rules, field, verify) {
  const tokens = Array.isArray(field.tokens) ? field.tokens : [];
  const edits = [];
  let ruleId = "";
  let unrewritableRule = "";
  let remainingRule = "";
  const source = field.text;
  for (const token of tokens) {
    if (!isObject(token) || typeof token.text !== "string") continue;
    if (token.kind === "key" || token.kind === "number") {
      const result = redact(rules, token.text);
      if (unrewritableRule === "" && result.ruleId !== "") unrewritableRule = result.ruleId;
      if (ruleId === "" && result.ruleId !== "") ruleId = result.ruleId;
      continue;
    }
    if (token.kind !== "string") continue;
    if (typeof token.start !== "number" || typeof token.end !== "number" || token.start < 0 || token.end < token.start || token.end > source.length) {
      continue;
    }
    const result = redact(rules, token.text);
    if (ruleId === "" && result.ruleId !== "") ruleId = result.ruleId;
    if (verify && remainingRule === "") remainingRule = firstRemainingMatch(rules, result.text);
    if (result.text !== token.text) {
      edits.push({ start: token.start, end: token.end, text: JSON.stringify(result.text) });
    }
  }
  if (edits.length === 0) {
    return { text: source, changed: false, ruleId: ruleId, unrewritableRule: unrewritableRule, remainingRule: remainingRule };
  }
  edits.sort((left, right) => left.start - right.start);
  const fragments = [];
  let position = 0;
  for (const edit of edits) {
    if (edit.start < position) continue;
    fragments.push(source.slice(position, edit.start), edit.text);
    position = edit.end;
  }
  fragments.push(source.slice(position));
  return {
    text: fragments.join(""),
    changed: true,
    ruleId: ruleId,
    unrewritableRule: unrewritableRule,
    remainingRule: remainingRule,
  };
}

// Documents go by the same rules: text, PDF and DOCX files, as far as the
// host reads them. A whole, rewritable text file takes the new text. Other
// matched documents cannot be rewritten and follow the unrewritable policy.
// Document references by id or URL cannot be read and follow unreadable.
function redactAttachments(rules, policy, effects) {
  const seen = new Set();
  for (const attachment of utils.attachments()) {
    if (attachment.kind !== "document") continue;
    if (!attachment.ref) {
      if (policy.unreadable !== "allow") return "attachment_unchecked";
      continue;
    }
    if (seen.has(attachment.ref)) continue;
    seen.add(attachment.ref);
    const read = utils.mediaText(attachment.ref);
    if (!read) {
      if (policy.unreadable !== "allow") return "attachment_unchecked";
      continue;
    }
    if (read.unchecked || typeof read.text !== "string") {
      if (policy.unreadable !== "allow") return "attachment_unchecked";
      continue;
    }
    if (read.truncated) {
      if (policy.unreadable !== "allow") return "attachment_truncated";
      continue;
    }
    const redacted = redact(rules, read.text);
    if (redacted.ruleId === "") continue;
    if (policy.verify) {
      const remainingRule = firstRemainingMatch(rules, redacted.text);
      if (remainingRule !== "") return remainingRule;
    }
    if (attachment.rewritable !== true && policy.unrewritable !== "allow") return redacted.ruleId;
    // An unrewritable document that the policy lets pass still gets the
    // media.text effect: the host leaves the file as it is and records it as
    // not rewritable.
    if (MEDIA_REFERENCE.test(redacted.text)) {
      if (policy.verify) return redacted.ruleId;
      continue;
    }
    if (effects.length >= MAX_PLUGIN_EFFECTS) {
      if (policy.unrewritable !== "allow") return redacted.ruleId;
      continue;
    }
    const index = mediaIndex(attachment.ref);
    if (index === null) {
      if (policy.unreadable !== "allow") return "attachment_unchecked";
      continue;
    }
    effects.push({
      type: "media.text",
      media: index,
      text: redacted.text,
    });
  }
  return "";
}

export function ingress(ctx, _req) {
  if (!SUPPORTED_FORMATS.includes(ctx.format)) return { action: "continue" };
  const config = ctx.config || {};
  const rules = activeRules(config);
  if (rules.length === 0) return { action: "continue" };
  const policy = policies(config);
  const fields = utils.textFields();
  const changes = [];
  let unrewritableRule = "";
  let firstChangedRule = "";
  for (const field of Array.isArray(fields) ? fields : []) {
    if (!isObject(field) || typeof field.path !== "string" || typeof field.text !== "string") continue;
    if (field.kind === "json") {
      if (field.unchecked) {
        if (policy.unreadable !== "allow") return reject("serialized_json_unchecked");
        continue;
      }
      const result = redactSerialized(rules, field, policy.verify);
      if (unrewritableRule === "" && result.unrewritableRule !== "") unrewritableRule = result.unrewritableRule;
      if (result.remainingRule !== "") return reject(result.remainingRule);
      if (result.changed) {
        if (MEDIA_REFERENCE.test(result.text)) {
          if (policy.verify) return reject(result.ruleId);
          continue;
        }
        if (firstChangedRule === "" && result.ruleId !== "") firstChangedRule = result.ruleId;
        changes.push({ path: field.path, value: result.text });
      }
      continue;
    }
    if (field.text === "") continue;
    if (field.kind === "key" || field.kind === "number") {
      const result = redact(rules, field.text);
      if (unrewritableRule === "" && result.ruleId !== "") unrewritableRule = result.ruleId;
      continue;
    }
    const applied = redact(rules, field.text);
    if (policy.verify) {
      const remainingRule = firstRemainingMatch(rules, applied.text);
      if (remainingRule !== "") return reject(remainingRule);
    }
    if (applied.text === field.text) continue;
    if (MEDIA_REFERENCE.test(applied.text)) {
      if (policy.verify) return reject(applied.ruleId);
      continue;
    }
    if (firstChangedRule === "" && applied.ruleId !== "") firstChangedRule = applied.ruleId;
    changes.push({ path: field.path, value: applied.text });
  }
  if (unrewritableRule !== "" && policy.unrewritable !== "allow") return reject(unrewritableRule);
  if (changes.length > MAX_TEXT_CHANGES) {
    if (policy.verify || policy.unrewritable !== "allow") {
      const matched = rules.find((rule) => rule.count > 0);
      return reject(firstChangedRule || (matched ? matched.id : "sensitive_content"));
    }
    changes.splice(MAX_TEXT_CHANGES);
  }
  const effects = [];
  if (changes.length > 0) effects.push({ type: "text.replace", changes: changes });
  const attachmentRule = redactAttachments(rules, policy, effects);
  if (attachmentRule !== "") return reject(attachmentRule);
  const findings = rules.filter((rule) => rule.count > 0).map((rule) => ({ rule: rule.id, category: rule.category, count: rule.count }));
  return { action: "continue", effects: effects, findings: findings };
}

function scanFieldsForMatch(fields, rules, policy) {
  for (const field of Array.isArray(fields) ? fields : []) {
    if (!isObject(field)) continue;
    if (field.kind === "json") {
      if (field.unchecked) {
        if (policy.unreadable === "allow") continue;
        return "serialized_json_unchecked";
      }
      for (const token of field.tokens || []) {
        if (!isObject(token) || typeof token.text !== "string" || token.text === "") continue;
        for (const rule of rules) {
          if (ruleMatchesText(rule, token.text)) return rule.id;
        }
      }
      continue;
    }
    if (typeof field.text !== "string" || field.text === "") continue;
    for (const rule of rules) {
      if (ruleMatchesText(rule, field.text)) return rule.id;
    }
  }
  return "";
}

function checkRedactedAttachments(rules, policy) {
  const seen = new Set();
  for (const attachment of utils.attachments()) {
    if (attachment.kind !== "document") continue;
    if (!attachment.ref) {
      if (policy.unreadable === "allow") continue;
      return "attachment_unchecked";
    }
    if (seen.has(attachment.ref)) continue;
    seen.add(attachment.ref);
    const read = utils.mediaText(attachment.ref);
    if (!read || read.unchecked || typeof read.text !== "string") {
      if (policy.unreadable === "allow") continue;
      return "attachment_unchecked";
    }
    if (read.truncated) {
      if (policy.unreadable === "allow") continue;
      return "attachment_truncated";
    }
    for (const rule of rules) {
      if (ruleMatchesText(rule, read.text)) return rule.id;
    }
  }
  return "";
}

// The final body may carry text added after ingress, such as a channel's
// parameter override, or come from a channel whose instance never ran at
// ingress.
export function egress(ctx, _req) {
  if (!SUPPORTED_FORMATS.includes(ctx.format)) return { action: "continue" };
  const config = ctx.config || {};
  const policy = policies(config);
  if (!policy.verify) return { action: "continue" };
  const rules = activeRules(config);
  if (rules.length === 0) return { action: "continue" };
  const ruleId = scanFieldsForMatch(utils.textFields(), rules, policy);
  if (ruleId !== "") return reject(ruleId);
  const attachmentRule = checkRedactedAttachments(rules, policy);
  if (attachmentRule !== "") return reject(attachmentRule);
  return { action: "continue" };
}

// With replies on, the same types and rules are masked in the reply.
export function reply(ctx, res) {
  if (!SUPPORTED_REPLY_FORMATS.includes(ctx.format)) return { action: "pass" };
  const config = ctx.config || {};
  if (config.replies !== true) return { action: "pass" };
  const rules = activeRules(config);
  if (rules.length === 0) return { action: "pass" };
  const mask = [];
  const hold = replyHold(config, rules);
  for (const output of res.outputs) {
    for (const rule of rules) {
      const regex = new RegExp(rule.regex.source, rule.regex.flags);
      for (const match of output.text.matchAll(regex)) {
        if (match[0] === "") continue;
        const start = match.index + (rule.keepPrefix && match[1] ? match[1].length : 0);
        const end = match.index + match[0].length;
        const atStreamBoundary = res.stream && !output.final && end === output.text.length;
        if (rule.streamLongToken && atStreamBoundary && match[0].length > MAX_STREAM_API_KEY_LENGTH) {
          return {
            action: "stop",
            code: "sensitive_output_too_long",
            findings: [{ rule: rule.id, category: rule.category, count: 1 }],
          };
        }
        if (rule.valid && !rule.valid(match[0])) continue;
        if (atStreamBoundary) continue;
        rule.count++;
        mask.push({ index: output.index, start, end, category: rule.category });
      }
    }
  }
  if (mask.length > MAX_REPLY_MASKS) {
    if (res.stream && res.outputs.some((output) => !output.final)) {
      return {
        action: "stop",
        code: "sensitive_output_too_many_matches",
        findings: replyFindings(rules),
      };
    }
    const maskedOutputs = new Set(mask.map((entry) => entry.index));
    if (maskedOutputs.size > MAX_REPLY_MASKS) {
      return {
        action: "stop",
        code: "sensitive_output_too_many_matches",
        findings: replyFindings(rules),
      };
    }
    return {
      action: "continue",
      mask: res.outputs
        .filter((output) => maskedOutputs.has(output.index) && output.text !== "")
        .map((output) => ({ index: output.index, start: 0, end: output.text.length })),
      findings: replyFindings(rules),
      hold: res.stream ? hold : 0,
    };
  }
  return { action: "continue", mask: mask, hold: res.stream ? hold : 0 };
}
