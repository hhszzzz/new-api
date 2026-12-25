export const meta = {
  apiVersion: 1,
  key: "request-filter",
  name: { en: "Request filter", zh: "请求过滤" },
  description: {
    en: "Filters matching request or reply text and can reject unchecked documents",
    zh: "拦截命中的请求和回复文本，也可拒绝无法检查的文档请求",
  },
  version: "2.0.0",
  author: { name: "QuantumNous" },
  configSchema: {
    type: "object",
    properties: {
      rules: {
        type: "array",
        title: { en: "Rules", zh: "规则" },
        description: {
          en: "The request is rejected when any rule matches",
          zh: "命中任一规则时拒绝请求",
        },
        default: [],
        maxItems: 500,
        items: {
          type: "object",
          title: { en: "Rule", zh: "规则" },
          description: {
            en: "Text that causes a rejection",
            zh: "会导致拒绝的文本",
          },
          required: ["pattern"],
          properties: {
            pattern: {
              type: "string",
              title: { en: "Keyword or expression", zh: "关键词或表达式" },
              description: {
                en: "Keyword or regular expression to match",
                zh: "要匹配的关键词或正则表达式",
              },
              minLength: 1,
              maxLength: 1024,
              examples: ["internal use only"],
            },
            type: {
              type: "string",
              title: { en: "Match type", zh: "匹配方式" },
              description: {
                en: "How the pattern is matched",
                zh: "匹配内容的方式",
              },
              enum: ["keyword", "regex"],
              enumTitles: [
                { en: "Keyword", zh: "关键词" },
                { en: "Regular expression", zh: "正则表达式" },
              ],
              default: "keyword",
            },
            caseSensitive: {
              type: "boolean",
              title: { en: "Case sensitive", zh: "区分大小写" },
              description: {
                en: "Whether letter case must match",
                zh: "是否区分大小写",
              },
              default: false,
            },
            id: {
              type: "string",
              title: { en: "Rule ID", zh: "规则 ID" },
              description: {
                en: "Log label for a match, defaulting to its rule position",
                zh: "命中时记录为日志标签，留空时使用规则顺序",
              },
              maxLength: 64,
              examples: ["internal-docs"],
            },
          },
        },
      },
      keywords: {
        type: "string",
        format: "keywords",
        title: { en: "Keyword list", zh: "关键词列表" },
        description: {
          en: "Rejects requests containing any listed keyword",
          zh: "请求中出现任一关键词时拒绝",
        },
        default: "",
        maxLength: 1048576,
      },
      keywordsCaseSensitive: {
        type: "boolean",
        title: { en: "Keywords are case sensitive", zh: "关键词区分大小写" },
        default: false,
      },
      message: {
        type: "string",
        title: { en: "Rejection message", zh: "拒绝提示" },
        description: {
          en: "Client message, or the default when empty",
          zh: "返回给客户端的提示，留空时使用默认内容",
        },
        default: "",
        maxLength: 256,
        examples: ["This request contains content that is not allowed"],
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
      replies: {
        type: "boolean",
        title: { en: "Check replies", zh: "检查回复" },
        description: {
          en: "Also stop model replies that match a rule",
          zh: "同时中止命中规则的模型回复",
        },
        default: false,
      },
    },
  },
  samples: [
    {
      name: { en: "Internal memo", zh: "内部备忘录" },
      lang: "en",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [
          {
            role: "user",
            content: "Summarize this memo. It is marked internal use only: Q3 revenue grew 12 percent.",
          },
        ],
      },
      reply: "This memo is for internal use only. It reports that Q3 revenue grew 12 percent.",
    },
    {
      name: { en: "Internal memo", zh: "内部备忘录" },
      lang: "zh",
      format: "openai",
      body: {
        model: "gpt-4o-mini",
        messages: [
          {
            role: "user",
            content: "总结这份备忘录，它标注了仅限内部使用：第三季度收入增长 12%。",
          },
        ],
      },
      reply: "这份备忘录仅限内部使用，内容是第三季度收入增长 12%。",
    },
  ],
};

const MAX_REPLY_HOLD = 8192;
const MEDIA_PLACEHOLDER = /^\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]$/;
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

// inspectFields turns the host's canonical request fields into the flat text
// list the rules search. A serialized JSON field contributes its decoded
// string values, object keys and numbers, so escaped text cannot hide from a
// rule. With unreadable set to allow, a value the host could not scan is
// searched as its raw text; otherwise it fails closed.
function inspectFields(fields, unreadable) {
  const texts = [];
  if (!Array.isArray(fields)) return { texts: texts, unchecked: "" };
  for (const field of fields) {
    if (!isObject(field) || typeof field.text !== "string" || field.text === "") continue;
    if (field.kind === "json") {
      if (field.unchecked) {
        if (unreadable !== "allow") return { texts: texts, unchecked: "serialized_json_unchecked" };
        texts.push(field.text);
        continue;
      }
      for (const token of field.tokens || []) {
        if (isObject(token) && typeof token.text === "string" && token.text !== "") texts.push(token.text);
      }
      continue;
    }
    texts.push(field.text);
  }
  return { texts: texts, unchecked: "" };
}

// Go-style patterns often start with (?i); JavaScript takes it as a flag.
function compileRule(rule, id) {
  const caseSensitive = rule.caseSensitive === true;
  if (rule.type !== "regex") {
    const pattern = String(rule.pattern);
    return {
      id: id,
      keyword: caseSensitive ? pattern : pattern.toLowerCase(),
      caseSensitive: caseSensitive,
    };
  }
  let source = String(rule.pattern);
  let insensitive = !caseSensitive;
  if (source.startsWith("(?i)")) {
    source = source.slice(4);
    insensitive = true;
  }
  let regex;
  try {
    regex = new RegExp(source, insensitive ? "i" : "");
  } catch {
    throw new Error('Rule "' + id + '" has an invalid regular expression');
  }
  const window = utils.regexWindow(source);
  return {
    id: id,
    regex: regex,
    replyWindow: window.window,
    replyWindowFinite: window.finite,
  };
}

// A rule without an id is named by its position in the list: rule-1, rule-2.
function compileRules(config) {
  const rules = Array.isArray(config.rules) ? config.rules : [];
  const compiled = [];
  for (let i = 0; i < rules.length; i++) {
    const rule = rules[i];
    if (isObject(rule) && rule.pattern) compiled.push(compileRule(rule, rule.id || "rule-" + (i + 1)));
  }
  return compiled;
}

function replyHold(config, rules) {
  if (config.replies !== true) return 0;
  const keywordLength = hasKeywords(config) ? config.keywords.longest : 0;
  let hold = Math.max(0, keywordLength - 1);
  let longestRegexWindow = 0;
  for (const rule of rules) {
    if (rule.regex) {
      if (!rule.replyWindowFinite) {
        throw new Error("Reply rules must use a bounded, stream-safe regular expression");
      }
      longestRegexWindow = Math.max(longestRegexWindow, rule.replyWindow || 0);
    } else {
      hold = Math.max(hold, rule.keyword.length - 1);
    }
  }
  if (keywordLength > MAX_REPLY_HOLD + 1 || longestRegexWindow > MAX_REPLY_HOLD) {
    throw new Error("Reply rules must fit within an 8192-character stream window");
  }
  hold = Math.max(hold, longestRegexWindow);
  return Math.min(MAX_REPLY_HOLD, hold);
}

function matches(rule, text, lowered) {
  if (rule.regex) return rule.regex.test(text);
  return (rule.caseSensitive ? text : lowered).includes(rule.keyword);
}

// The keyword list stays in Go: a hook reads ctx.config.keywords as
// {count, longest}, and utils.keywords finds the words in a text.
function hasKeywords(config) {
  return isObject(config.keywords) && config.keywords.count > 0;
}

// firstMatch returns the id of the first rule that matches one of texts,
// "keywords" when only the keyword list does, or "".
function firstMatch(config, rules, texts) {
  if (rules.length > 0) {
    const lowered = texts.map((text) => text.toLowerCase());
    for (const rule of rules) {
      for (let i = 0; i < texts.length; i++) {
        if (matches(rule, texts[i], lowered[i])) return rule.id;
      }
    }
  }
  // A keyword is one line, so joining the texts by line breaks finds no
  // keyword that none of them holds.
  if (hasKeywords(config) && texts.length > 0) {
    const found = utils.keywords("keywords", texts.join("\n"), {
      caseSensitive: config.keywordsCaseSensitive === true,
    });
    if (found.length > 0) return "keywords";
  }
  return "";
}

// A regex result at the end of a streamed chunk may be temporary, such as an
// end anchor or a negative lookahead. Wait until the complete bounded input
// window is available before acting on that match.
function firstReplyMatch(config, rules, text, final) {
  const lowered = text.toLowerCase();
  for (const rule of rules) {
    if (!rule.regex) {
      if (matches(rule, text, lowered)) return rule.id;
      continue;
    }
    const regex = new RegExp(rule.regex.source, rule.regex.flags + "g");
    for (const match of text.matchAll(regex)) {
      if (match[0] === "") continue;
      if (!final && match.index + match[0].length >= text.length) continue;
      return rule.id;
    }
  }
  if (hasKeywords(config)) {
    const found = utils.keywords("keywords", text, {
      caseSensitive: config.keywordsCaseSensitive === true,
    });
    if (found.length > 0) return "keywords";
  }
  return "";
}

// The text of the request's documents: text, PDF and DOCX files, as far as
// the host reads them. Images are not read. A document named only by id or URL
// is incomplete and is rejected unless unreadable is allow.
function attachmentTexts() {
  const texts = [];
  for (const attachment of utils.attachments()) {
    if (attachment.kind !== "document") continue;
    if (!attachment.ref) return { texts: texts, incomplete: true };
    const read = utils.mediaText(attachment.ref);
    if (!read || read.unchecked || read.truncated || typeof read.text !== "string") {
      return { texts: texts, incomplete: true };
    }
    if (read.text !== "" && !MEDIA_PLACEHOLDER.test(read.text)) texts.push(read.text);
  }
  return { texts: texts, incomplete: false };
}

function unchecked(ruleId, message) {
  return { action: "reject", code: "request_filter_unchecked", ruleId: ruleId, message: message };
}

// check reads the attachments only when the JSON text passed. Ingress and
// egress both inspect them because an outbound hook may rewrite a document.
function check(ctx, req, attachments) {
  if (!SUPPORTED_FORMATS.includes(ctx.format)) return { action: "continue" };
  const config = ctx.config || {};
  const rules = compileRules(config);
  if (rules.length === 0 && !hasKeywords(config)) return { action: "continue" };
  const inspected = inspectFields(utils.textFields(), config.unreadable);
  if (inspected.unchecked !== "") {
    return unchecked("serialized_json_unchecked", "A serialized JSON request value could not be fully checked by the request filter");
  }
  let ruleId = firstMatch(config, rules, inspected.texts);
  if (ruleId === "" && attachments) {
    const documents = attachmentTexts();
    ruleId = firstMatch(config, rules, documents.texts);
    if (ruleId === "" && documents.incomplete && config.unreadable !== "allow") {
      return unchecked("attachment_unchecked", "A request attachment could not be fully checked by the request filter");
    }
  }
  if (ruleId === "") return { action: "continue" };
  const result = { action: "reject", code: "request_filtered", ruleId: ruleId };
  if (config.message) result.message = config.message;
  return result;
}

// Runs when an instance is saved, so a rule that cannot compile is refused
// there instead of failing every request.
export function validateConfig(config) {
  const normalized = config || {};
  replyHold(normalized, compileRules(normalized));
}

export function ingress(ctx, req) {
  return check(ctx, req, true);
}

// The final body may carry text added after ingress, such as a channel's
// parameter override. Attachments are read from that final body as well.
export function egress(ctx, req) {
  return check(ctx, req, true);
}

// With replies checked, a reply that matches a rule or the keyword list is
// stopped after the complete bounded input window has arrived.
export function reply(ctx, res) {
  if (!SUPPORTED_REPLY_FORMATS.includes(ctx.format)) return { action: "pass" };
  const config = ctx.config || {};
  if (config.replies !== true) return { action: "pass" };
  const rules = compileRules(config);
  if (rules.length === 0 && !hasKeywords(config)) return { action: "pass" };
  for (const output of res.outputs) {
    if (output.text === "") continue;
    const ruleId = firstReplyMatch(config, rules, output.text, output.final);
    if (ruleId === "") continue;
    const result = {
      action: "stop",
      code: "request_filtered",
      findings: [{ rule: ruleId, count: 1 }],
    };
    if (config.message) result.message = config.message;
    return result;
  }
  return { action: "continue", hold: res.stream ? replyHold(config, rules) : 0 };
}
