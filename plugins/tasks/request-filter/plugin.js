export const meta = {
  apiVersion: 1,
  key: "request-filter",
  name: { en: "Request filter", zh: "请求过滤" },
  description: {
    en: "Filters matching request or reply text and can reject unchecked documents",
    zh: "拦截命中的请求和回复文本，也可拒绝无法检查的文档请求",
  },
  version: "1.0.0",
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

const TEXT_PART_TYPES = ["text", "input_text", "output_text"];
const MEDIA_PLACEHOLDER = /^\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]$/;
const MAX_REPLY_HOLD = 8192;
const MAX_REPLY_MATCH_LENGTH = MAX_REPLY_HOLD;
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

function pushText(texts, value) {
  if (typeof value === "string" && value !== "" && !MEDIA_PLACEHOLDER.test(value)) texts.push(value);
}

function collectSerializedJSONValues(texts, source) {
  const first = source.trimStart()[0];
  if (first !== "{" && first !== "[" && first !== '"') return true;
  try {
    JSON.parse(source);
  } catch {
    return !/\\u[0-9a-fA-F]{4}/.test(source);
  }
  let index = 0;

  function skipWhitespace() {
    while (index < source.length && /[\t\n\r ]/.test(source[index])) index++;
  }

  function parseString() {
    const start = index++;
    while (index < source.length) {
      if (source[index] === "\\") {
        index += 2;
        continue;
      }
      if (source[index] === '"') {
        index++;
        pushText(texts, JSON.parse(source.slice(start, index)));
        return true;
      }
      index++;
    }
    return false;
  }

  function parseValue(depth) {
    if (depth > 128) return false;
    skipWhitespace();
    const character = source[index];
    if (character === '"') {
      return parseString();
    }
    if (character === "{") {
      index++;
      skipWhitespace();
      if (source[index] === "}") {
        index++;
        return true;
      }
      while (index < source.length) {
        skipWhitespace();
        if (!parseString()) return false;
        skipWhitespace();
        index++;
        if (!parseValue(depth + 1)) return false;
        skipWhitespace();
        if (source[index] === "}") {
          index++;
          return true;
        }
        index++;
      }
      return false;
    }
    if (character === "[") {
      index++;
      skipWhitespace();
      if (source[index] === "]") {
        index++;
        return true;
      }
      while (index < source.length) {
        if (!parseValue(depth + 1)) return false;
        skipWhitespace();
        if (source[index] === "]") {
          index++;
          return true;
        }
        index++;
      }
      return false;
    }
    const start = index;
    while (index < source.length && !/[\t\n\r ,}\]]/.test(source[index])) index++;
    const token = source.slice(start, index);
    if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(token)) pushText(texts, token);
    return index > 0;
  }

  const complete = parseValue(0);
  skipWhitespace();
  return complete && index === source.length;
}

// pushJSON adds a string as it is and any other value, such as a parameter
// schema or the arguments of a tool call, as its JSON text.
function pushJSON(texts, value) {
  if (typeof value === "string") {
    pushText(texts, value);
    if (!collectSerializedJSONValues(texts, value)) texts.unchecked = true;
  } else if (value !== undefined && value !== null) pushText(texts, JSON.stringify(value));
}

function pushJSONValues(texts, value) {
  if (typeof value === "string") {
    pushText(texts, value);
    return;
  }
  if (Array.isArray(value)) {
    for (const item of value) pushJSONValues(texts, item);
    return;
  }
  if (isObject(value)) {
    for (const item of Object.values(value)) pushJSONValues(texts, item);
  }
}

const TOOL_RESULT_CONTROL_KEYS = new Set(["type", "id", "tool_use_id", "call_id", "role", "status"]);

function pushToolResultText(texts, value) {
  if (typeof value === "string") {
    pushText(texts, value);
    return;
  }
  if (typeof value === "number") {
    pushText(texts, String(value));
    return;
  }
  if (Array.isArray(value)) {
    for (const item of value) pushToolResultText(texts, item);
    return;
  }
  if (isObject(value)) {
    for (const [key, item] of Object.entries(value)) {
      if (!TOOL_RESULT_CONTROL_KEYS.has(key)) pushToolResultText(texts, item);
    }
  }
}

// Message content: a string, or parts in the OpenAI, Responses, Claude or
// Gemini shape. Claude tool calls and results and Gemini function calls and
// responses count too; a tool result block other than text or a file counts
// as its JSON. A Claude document may carry its text in the body.
function collectContent(texts, content, inToolResult) {
  if (typeof content === "string") {
    pushText(texts, content);
    return;
  }
  if (!Array.isArray(content)) return;
  for (const part of content) {
    if (typeof part === "string") {
      pushText(texts, part);
      continue;
    }
    if (!isObject(part) || part.thought === true) continue;
    const call = part.functionCall || part.function_call;
    const response = part.functionResponse || part.function_response;
    if (typeof part.text === "string" && (part.type === undefined || TEXT_PART_TYPES.includes(part.type))) {
      pushText(texts, part.text);
    } else if (part.type === "tool_use") {
      pushText(texts, part.name);
      pushJSON(texts, part.input);
    } else if (part.type === "tool_result") {
      collectContent(texts, part.content, true);
    } else if (part.type === "document" && isObject(part.source)) {
      if (part.source.type === "text") pushText(texts, part.source.data);
      else if (part.source.type === "content") collectContent(texts, part.source.content);
    } else if (isObject(call)) {
      pushText(texts, call.name);
      pushJSON(texts, call.args);
    } else if (isObject(response)) {
      pushText(texts, response.name);
      if (isObject(response.response)) {
        for (const value of Object.values(response.response)) pushJSON(texts, value);
      }
    } else if (isObject(part.executableCode)) {
      pushText(texts, part.executableCode.code);
    } else if (isObject(part.codeExecutionResult)) {
      pushText(texts, part.codeExecutionResult.output);
    } else if (inToolResult && part.type !== "image") {
      pushToolResultText(texts, part);
    }
  }
}

// Responses input items: messages, tool calls with their names, arguments or
// input, and tool outputs.
const OUTPUT_ITEM_TYPES = ["function_call_output", "custom_tool_call_output", "local_shell_call_output"];

function collectInputItems(texts, items) {
  for (const item of items) {
    if (typeof item === "string") {
      pushText(texts, item);
      continue;
    }
    if (!isObject(item)) continue;
    pushText(texts, item.name);
    if (item.content !== undefined) collectContent(texts, item.content);
    else if (item.type === "function_call") pushJSON(texts, item.arguments);
    else if (item.type === "custom_tool_call") pushJSON(texts, item.input);
    else if (OUTPUT_ITEM_TYPES.includes(item.type)) {
      if (typeof item.output === "string") pushJSON(texts, item.output);
      else collectContent(texts, item.output);
    } else if (TEXT_PART_TYPES.includes(item.type)) pushText(texts, item.text);
    else if (item.type === "reasoning" && Array.isArray(item.summary)) {
      for (const summary of item.summary) if (isObject(summary)) pushText(texts, summary.text);
    } else if (item.type === "refusal") pushText(texts, item.refusal);
  }
}

// Task text fields beside prompt: negative prompts, and song lyrics and
// descriptions.
const TASK_TEXT_KEYS = ["negative_prompt", "negativePrompt", "lyrics", "gpt_description_prompt"];
// Members of a Responses request that hold text as JSON.
const RESPONSES_JSON_KEYS = ["metadata", "text", "tool_choice"];
// The text of a request in any format: chat messages with their names and
// tool calls, Claude system, Responses instructions and input items, Gemini
// contents and system instruction, tool declarations, the prompt of image
// and completion requests, embedding inputs and rerank queries and
// documents. A Responses compaction is checked as the JSON of its
// instructions and input. Task submissions add their prompts: at the top
// level, under input or parameters, in instances and in content parts.
function collectTexts(body, format) {
  const texts = [];
  if (!isObject(body)) return texts;
  if (format === "openai_responses_compaction") {
    pushJSON(texts, body.instructions);
    pushJSON(texts, body.input);
    return texts;
  }
  if (Array.isArray(body.messages)) {
    for (const message of body.messages) {
      if (!isObject(message)) continue;
      collectContent(texts, message.content);
      pushText(texts, message.name);
      pushText(texts, message.refusal);
      if (isObject(message.function_call)) pushJSON(texts, message.function_call.arguments);
      // Tools a message declares count as top-level tools do.
      pushJSON(texts, message.tools);
      if (!Array.isArray(message.tool_calls)) continue;
      for (const call of message.tool_calls) {
        if (!isObject(call)) continue;
        if (call.custom !== undefined) {
          pushJSON(texts, call.custom);
        } else if (isObject(call.function)) {
          pushText(texts, call.function.name);
          pushJSON(texts, call.function.arguments);
        }
      }
    }
  }
  collectContent(texts, body.system);
  if (Array.isArray(body.instructions)) collectInputItems(texts, body.instructions);
  else pushText(texts, body.instructions);
  if (isObject(body.prompt)) pushJSON(texts, body.prompt);
  else collectContent(texts, body.prompt);
  if (typeof body.input === "string") pushText(texts, body.input);
  else if (Array.isArray(body.input)) collectInputItems(texts, body.input);
  if (Array.isArray(body.contents)) {
    for (const content of body.contents) {
      if (isObject(content)) collectContent(texts, content.parts);
    }
  }
  for (const instruction of [body.systemInstruction, body.system_instruction]) {
    if (isObject(instruction)) collectContent(texts, instruction.parts);
  }
  // Tool names, descriptions and parameter schemas, in every format.
  pushJSON(texts, body.tools);
  if (format === "openai_responses") {
    for (const key of RESPONSES_JSON_KEYS) pushJSON(texts, body[key]);
  }
  // Gemini embedding requests: one content, or a batch of requests.
  if (isObject(body.content)) collectContent(texts, body.content.parts);
  if (Array.isArray(body.requests)) {
    for (const request of body.requests) {
      if (isObject(request) && isObject(request.content)) collectContent(texts, request.content.parts);
    }
  }
  pushText(texts, body.query);
  if (format === "openai_audio") pushJSONValues(texts, body.ref_text);
  if (format === "deepseek_tools") {
    pushText(texts, body.ori_question);
    pushText(texts, body.url);
  }
  if (format === "openai_alpha_search" && isObject(body.commands) && Array.isArray(body.commands.search_query)) {
    for (const query of body.commands.search_query) {
      if (isObject(query)) pushText(texts, query.q);
    }
  }
  if (Array.isArray(body.documents)) {
    for (const document of body.documents) pushJSON(texts, document);
  }
  for (const key of TASK_TEXT_KEYS) collectContent(texts, body[key]);
  if (isObject(body.input)) {
    collectContent(texts, body.input.prompt);
    pushText(texts, body.input.negative_prompt);
    pushText(texts, body.input.negativePrompt);
    if (Array.isArray(body.input.messages)) {
      for (const message of body.input.messages) {
        if (isObject(message)) collectContent(texts, message.content);
      }
    }
  }
  if (isObject(body.parameters)) pushText(texts, body.parameters.negative_prompt);
  if (Array.isArray(body.instances)) {
    for (const instance of body.instances) {
      if (isObject(instance)) pushText(texts, instance.prompt);
    }
  }
  if (Array.isArray(body.content)) collectContent(texts, body.content);
  return texts;
}

// Go-style patterns often start with (?i); JavaScript takes it as a flag.
function compileRule(rule, id) {
  const caseSensitive = rule.caseSensitive === true;
  if (rule.type !== "regex") {
    return {
      id: id,
      keyword: caseSensitive ? rule.pattern : rule.pattern.toLowerCase(),
      caseSensitive: caseSensitive,
      replyWindow: rule.pattern.length,
      replyWindowFinite: true,
    };
  }
  let source = rule.pattern;
  let insensitive = !caseSensitive;
  if (source.startsWith("(?i)")) {
    source = source.slice(4);
    insensitive = true;
  }
  try {
    return {
      id: id,
      regex: new RegExp(source, insensitive ? "i" : ""),
      ...regexReplyWindow(source),
    };
  } catch {
    throw new Error('Rule "' + id + '" has an invalid regular expression');
  }
}

// regexReplyWindow bounds the input window needed by a regular expression.
// Assertions count toward the window because a match can depend on text before
// or after its matched span. Unbounded repetition, backreferences, negative
// lookaheads and whole-stream anchors are not safe in a rolling stream window.
function regexReplyWindow(pattern) {
  const overflow = MAX_REPLY_MATCH_LENGTH + 1;
  let index = 0;
  let finite = true;

  function unbounded() {
    finite = false;
    return overflow;
  }

  function add(left, right) {
    return Math.min(overflow, left + right);
  }

  function multiply(width, count) {
    if (width === 0 || count === 0) return 0;
    if (width > overflow / count) return overflow;
    return Math.min(overflow, width * count);
  }

  function characterClassWidth() {
    while (index < pattern.length) {
      const character = pattern[index++];
      if (character === "\\") {
        if (index < pattern.length) index++;
      } else if (character === "]") {
        return 1;
      }
    }
    return overflow;
  }

  function atomWidth() {
    const character = pattern[index++];
    if (character === "[") return characterClassWidth();
    if (character === "\\") {
      if (index >= pattern.length) return unbounded();
      const escaped = pattern[index++];
      if (/[1-9]/.test(escaped) || escaped === "k") return unbounded();
      if (escaped === "x") index += 2;
      else if (escaped === "u") {
        if (pattern[index] === "{") return unbounded();
        index += 4;
      } else if (escaped === "c") index++;
      // Word boundaries consume no text, but need neighboring text to be
      // present in the window for a decision at a chunk boundary.
      return 1;
    }
    // Whole-stream anchors cannot be applied to a bounded rolling window.
    if (character === "^" || character === "$") return unbounded();
    if (character !== "(") return 1;

    if (pattern[index] === "?") {
      index++;
      const groupType = pattern[index];
      if (groupType === ":" || groupType === "=") {
        index++;
      } else if (groupType === "!") {
        index++;
        expressionWidth(true);
        if (pattern[index] === ")") index++;
        return unbounded();
      } else if (groupType === "<") {
        if (pattern[index + 1] === "=" || pattern[index + 1] === "!") {
          index += 2;
        } else {
          const end = pattern.indexOf(">", index + 1);
          if (end < 0) return unbounded();
          index = end + 1;
        }
      } else {
        return unbounded();
      }
    }

    const width = expressionWidth(true);
    if (pattern[index] !== ")") return unbounded();
    index++;
    return width;
  }

  function quantifiedWidth(width) {
    const character = pattern[index];
    if (character === "*" || character === "+") return unbounded();
    if (character === "?") {
      index++;
      return width;
    }
    if (character !== "{") return width;

    const end = pattern.indexOf("}", index + 1);
    if (end < 0) return width;
    const quantifier = pattern.slice(index + 1, end);
    const bounds = /^(\d+)(?:,(\d*)?)?$/.exec(quantifier);
    if (!bounds) return width;
    if (quantifier.includes(",") && bounds[2] === "") return unbounded();

    const maximum = Number(quantifier.includes(",") ? bounds[2] : bounds[1]);
    if (!Number.isSafeInteger(maximum)) return unbounded();
    index = end + 1;
    if (pattern[index] === "?") index++;
    return multiply(width, maximum);
  }

  function expressionWidth(stopAtGroup) {
    let branch = 0;
    let longest = 0;
    while (index < pattern.length) {
      const character = pattern[index];
      if (character === ")" && stopAtGroup) break;
      if (character === "|") {
        longest = Math.max(longest, branch);
        branch = 0;
        index++;
        continue;
      }
      const width = quantifiedWidth(atomWidth());
      branch = add(branch, width);
    }
    return Math.max(longest, branch);
  }

  const width = expressionWidth(false);
  return { replyWindow: index === pattern.length ? width : unbounded(), replyWindowFinite: finite };
}

// A rule without an id is named by its position in the list: rule-1, rule-2.
function compileRules(config) {
  const rules = config.rules || [];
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
    if (!rule.replyWindowFinite) {
      throw new Error("Reply rules must use a bounded, stream-safe regular expression");
    }
    if (rule.regex) longestRegexWindow = Math.max(longestRegexWindow, rule.replyWindow || 0);
    else hold = Math.max(hold, rule.keyword.length - 1);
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
// is incomplete and is rejected when any request rule is active.
function attachmentTexts() {
  const texts = [];
  for (const attachment of utils.attachments()) {
    if (attachment.kind !== "document") continue;
    if (!attachment.ref) return { texts: texts, incomplete: true };
    const read = utils.mediaText(attachment.ref);
    if (!read || read.unchecked || read.truncated || typeof read.text !== "string") {
      return { texts: texts, incomplete: true };
    }
    pushText(texts, read.text);
  }
  return { texts: texts, incomplete: false };
}

// check reads the attachments only when the JSON text passed. Ingress and
// egress both inspect them because an outbound hook may rewrite a document.
function check(ctx, req, attachments) {
  if (!SUPPORTED_FORMATS.includes(ctx.format)) return { action: "continue" };
  const config = ctx.config || {};
  const rules = compileRules(config);
  if (rules.length === 0 && !hasKeywords(config)) return { action: "continue" };
  const texts = collectTexts(req.body, ctx.format);
  if (texts.unchecked) {
    return {
      action: "reject",
      code: "request_filter_unchecked",
      ruleId: "serialized_json_unchecked",
      message: "A serialized JSON request value could not be fully checked by the request filter",
    };
  }
  let ruleId = firstMatch(config, rules, texts);
  if (ruleId === "" && attachments) {
    const documents = attachmentTexts();
    ruleId = firstMatch(config, rules, documents.texts);
    if (ruleId === "" && documents.incomplete) {
      return {
        action: "reject",
        code: "request_filter_unchecked",
        ruleId: "attachment_unchecked",
        message: "A request attachment could not be fully checked by the request filter",
      };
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
