const CATEGORIES = ["email", "phone", "id_card", "bank_card", "api_key", "ipv4"];
// IPv4 is off by default: version numbers and sample addresses look the same.
const DEFAULT_CATEGORIES = ["email", "phone", "id_card", "bank_card", "api_key"];
const MAX_REPLY_HOLD = 8192;
const MAX_REPLY_MATCH_LENGTH = MAX_REPLY_HOLD;
const MAX_REPLY_MASKS = 1024;
const MAX_PLUGIN_EFFECTS = 32;
const MAX_STREAM_API_KEY_LENGTH = 1024;
const MAX_SERIALIZED_JSON_DEPTH = 128;

export const meta = {
  apiVersion: 1,
  key: "request-redact",
  name: { en: "Request redaction", zh: "请求脱敏" },
  description: {
    en: "Redacts personal data and keys in readable requests, with optional reply masking",
    zh: "脱敏可读取请求内容中的个人信息和密钥，并可选遮盖模型回复",
  },
  version: "1.0.1",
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
                en: "When final check is on, the result must not match an active rule",
                zh: "启用发送前检查时，替换结果不能再次命中启用的规则",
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
          en: "When final check is on, replacement text must not match an active rule",
          zh: "启用发送前检查时，替换文本不能再次命中启用的规则",
        },
        default: "[REDACTED]",
        minLength: 1,
        maxLength: 64,
      },
      finalCheck: {
        type: "string",
        title: { en: "Check before sending", zh: "发送前检查" },
        description: {
          en: "Action when checked content still matches or cannot be safely rewritten",
          zh: "已检查内容仍有命中或无法安全改写时的处理方式",
        },
        enum: ["reject", "off"],
        enumTitles: [
          { en: "Reject the request", zh: "拒绝请求" },
          { en: "Off", zh: "关闭" },
        ],
        default: "reject",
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
  // Very long credentials are stopped before the hold window can slide past
  // their prefix. This keeps normal reply latency bounded.
  api_key: MAX_STREAM_API_KEY_LENGTH,
  email: 665,
  id_card: 18,
  bank_card: 23,
  phone: 16,
  ipv4: 15,
};

const TEXT_PART_TYPES = ["text", "input_text", "output_text"];
const MEDIA_PLACEHOLDER = /^\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]$/;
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

function escapePointerSegment(value) {
  return String(value).replace(/~/g, "~0").replace(/\//g, "~1");
}

function unescapePointerSegment(value) {
  return value.replace(/~1/g, "/").replace(/~0/g, "~");
}

function mediaIndex(ref) {
  const match = /^\[media:(\d+)(?::[0-9a-f]{32})?\]$/.exec(ref);
  if (!match) return null;
  const index = Number(match[1]);
  return Number.isSafeInteger(index) && String(index) === match[1] ? index : null;
}

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function pushText(fields, path, value) {
  if (typeof value === "string" && value !== "" && !MEDIA_PLACEHOLDER.test(value)) {
    fields.push({ path: path, text: value });
  }
}

function collectJSONText(fields, path, value) {
  if (typeof value === "string") {
    pushText(fields, path, value);
    return;
  }
  if (Array.isArray(value)) {
    for (let i = 0; i < value.length; i++) {
      collectJSONText(fields, path + "/" + i, value[i]);
    }
    return;
  }
  if (!isObject(value)) return;
  for (const key of Object.keys(value)) {
    const escaped = escapePointerSegment(key);
    collectJSONText(fields, path + "/" + escaped, value[key]);
  }
}

const TOOL_RESULT_CONTROL_KEYS = new Set(["type", "id", "tool_use_id", "call_id", "role", "status"]);

function collectToolResultText(fields, path, value) {
  if (typeof value === "string") {
    pushText(fields, path, value);
    return;
  }
  if (Array.isArray(value)) {
    for (let i = 0; i < value.length; i++) collectToolResultText(fields, path + "/" + i, value[i]);
    return;
  }
  if (!isObject(value)) return;
  for (const key of Object.keys(value)) {
    if (!TOOL_RESULT_CONTROL_KEYS.has(key)) {
      collectToolResultText(fields, path + "/" + escapePointerSegment(key), value[key]);
    }
  }
}

function collectSerializedJSONText(fields, path, value) {
  if (typeof value !== "string") {
    collectJSONText(fields, path, value);
    return;
  }
  try {
    JSON.parse(value);
    fields.push({ path: path, text: value, serializedJSON: value });
  } catch {
    const first = value.trimStart()[0];
    if ((first === "{" || first === "[" || first === '"') && /\\u[0-9a-fA-F]{4}/.test(value)) {
      fields.push({ path: path, text: value, serializedJSONInvalid: true });
    } else {
      pushText(fields, path, value);
    }
  }
}

// Rewrites only JSON string value tokens inside serialized tool arguments or
// outputs. Sensitive keys and number tokens are reported as unrewritable. This
// leaves numeric tokens, duplicate object keys and other source formatting
// byte-for-byte intact while a sensitive string is redacted.
function redactSerializedJSON(rules, source, checkRemaining) {
  JSON.parse(source);
  const edits = [];
  let firstRule = "";
  let unrewritableRule = "";
  let remainingRule = "";
  let index = 0;

  function skipWhitespace() {
    while (index < source.length && /[\t\n\r ]/.test(source[index])) index++;
  }

  function parseString(isKey) {
    const start = index++;
    while (index < source.length) {
      if (source[index] === "\\") {
        index += 2;
        continue;
      }
      if (source[index] === '"') {
        index++;
        const raw = source.slice(start, index);
        const value = JSON.parse(raw);
        if (isKey) {
          const keyResult = redact(rules, value);
          if (unrewritableRule === "") unrewritableRule = keyResult.ruleId;
          if (firstRule === "" && keyResult.ruleId !== "") firstRule = keyResult.ruleId;
          return;
        }
        const result = redact(rules, value);
        if (firstRule === "" && result.ruleId !== "") firstRule = result.ruleId;
        if (checkRemaining && remainingRule === "") remainingRule = firstRemainingMatch(rules, result.text);
        if (result.text !== value) edits.push({ start: start, end: index, text: JSON.stringify(result.text) });
        return;
      }
      index++;
    }
    throw new Error("Invalid serialized JSON string");
  }

  function parseValue(depth) {
    if (depth > MAX_SERIALIZED_JSON_DEPTH) throw new Error("Serialized JSON is nested too deeply to redact safely");
    skipWhitespace();
    const character = source[index];
    if (character === '"') {
      parseString(false);
      return;
    }
    if (character === "{") {
      index++;
      skipWhitespace();
      if (source[index] === "}") {
        index++;
        return;
      }
      while (index < source.length) {
        skipWhitespace();
        parseString(true);
        skipWhitespace();
        index++;
        parseValue(depth + 1);
        skipWhitespace();
        if (source[index] === "}") {
          index++;
          return;
        }
        index++;
      }
      throw new Error("Invalid serialized JSON object");
    }
    if (character === "[") {
      index++;
      skipWhitespace();
      if (source[index] === "]") {
        index++;
        return;
      }
      while (index < source.length) {
        parseValue(depth + 1);
        skipWhitespace();
        if (source[index] === "]") {
          index++;
          return;
        }
        index++;
      }
      throw new Error("Invalid serialized JSON array");
    }
    const start = index;
    while (index < source.length && !/[\t\n\r ,}\]]/.test(source[index])) index++;
    const token = source.slice(start, index);
    if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(token)) {
      const result = redact(rules, token);
      if (unrewritableRule === "") unrewritableRule = result.ruleId;
      if (firstRule === "" && result.ruleId !== "") firstRule = result.ruleId;
    }
  }

  parseValue(0);
  skipWhitespace();
  if (index !== source.length) throw new Error("Invalid serialized JSON trailing data");
  if (edits.length === 0) return { text: source, changed: false, ruleId: firstRule, unrewritableRule: unrewritableRule, remainingRule: remainingRule };
  const fragments = [];
  let sourcePosition = 0;
  for (const edit of edits) {
    fragments.push(source.slice(sourcePosition, edit.start), edit.text);
    sourcePosition = edit.end;
  }
  fragments.push(source.slice(sourcePosition));
  const text = fragments.join("");
  return { text: text, changed: true, ruleId: firstRule, unrewritableRule: unrewritableRule, remainingRule: remainingRule };
}

// Message content: a string, or parts in the OpenAI, Responses, Claude or
// Gemini shape. Claude tool results nest their own content, and a Claude
// document may carry its text in the body.
function collectContent(fields, path, content, inToolResult) {
  if (typeof content === "string") {
    pushText(fields, path, content);
    return;
  }
  if (!Array.isArray(content)) return;
  for (let i = 0; i < content.length; i++) {
    const part = content[i];
    const partPath = path + "/" + i;
    if (typeof part === "string") {
      pushText(fields, partPath, part);
      continue;
    }
    if (!isObject(part) || part.thought === true) continue;
    if (typeof part.text === "string" && (part.type === undefined || TEXT_PART_TYPES.includes(part.type))) {
      pushText(fields, partPath + "/text", part.text);
    } else if (part.type === "tool_result") {
      collectContent(fields, partPath + "/content", part.content, true);
    } else if (part.type === "tool_use") {
      collectJSONText(fields, partPath + "/input", part.input);
    } else if (isObject(part.functionCall) || isObject(part.function_call)) {
      const callKey = isObject(part.functionCall) ? "functionCall" : "function_call";
      const call = part[callKey];
      collectJSONText(fields, partPath + "/" + callKey + "/args", call.args);
    } else if (isObject(part.functionResponse) || isObject(part.function_response)) {
      const responseKey = isObject(part.functionResponse) ? "functionResponse" : "function_response";
      const response = part[responseKey];
      collectJSONText(fields, partPath + "/" + responseKey + "/response", response.response);
    } else if (isObject(part.executableCode)) {
      pushText(fields, partPath + "/executableCode/code", part.executableCode.code);
    } else if (isObject(part.codeExecutionResult)) {
      pushText(fields, partPath + "/codeExecutionResult/output", part.codeExecutionResult.output);
    } else if (part.type === "document" && isObject(part.source)) {
      if (part.source.type === "text") pushText(fields, partPath + "/source/data", part.source.data);
      else if (part.source.type === "content") collectContent(fields, partPath + "/source/content", part.source.content);
    } else if (inToolResult && part.type !== "image") {
      collectToolResultText(fields, partPath, part);
    }
  }
}

// Task text fields beside prompt: negative prompts, and song lyrics and
// descriptions.
const TASK_TEXT_KEYS = ["negative_prompt", "negativePrompt", "lyrics", "gpt_description_prompt"];

// The user-visible text of a request in any of the four formats, with the
// JSON Pointer of each string: chat messages, Claude system, Responses
// instructions and input, Gemini contents and system instruction, and the
// prompt of image and completion requests. Task submissions add their
// prompts: at the top level, under input or parameters, in instances and in
// content parts.
function collectTexts(body) {
  const fields = [];
  if (!isObject(body)) return fields;
  if (Array.isArray(body.messages)) {
    for (let i = 0; i < body.messages.length; i++) {
      const message = body.messages[i];
      if (isObject(message)) {
        collectContent(fields, "/messages/" + i + "/content", message.content);
        pushText(fields, "/messages/" + i + "/refusal", message.refusal);
        if (isObject(message.function_call)) {
          collectSerializedJSONText(fields, "/messages/" + i + "/function_call/arguments", message.function_call.arguments);
        }
        if (Array.isArray(message.tool_calls)) {
          for (let j = 0; j < message.tool_calls.length; j++) {
            const call = message.tool_calls[j];
            if (!isObject(call)) continue;
            if (isObject(call.function)) {
              collectSerializedJSONText(fields, "/messages/" + i + "/tool_calls/" + j + "/function/arguments", call.function.arguments);
            } else if (isObject(call.custom)) {
              collectJSONText(fields, "/messages/" + i + "/tool_calls/" + j + "/custom", call.custom);
            }
          }
        }
      }
    }
  }
  collectContent(fields, "/system", body.system);
  if (Array.isArray(body.instructions)) {
    for (let i = 0; i < body.instructions.length; i++) {
      const item = body.instructions[i];
      if (isObject(item) && item.content !== undefined) {
        collectContent(fields, "/instructions/" + i + "/content", item.content);
      } else {
        collectJSONText(fields, "/instructions/" + i, item);
      }
    }
  } else {
    pushText(fields, "/instructions", body.instructions);
  }
  if (isObject(body.prompt)) collectJSONText(fields, "/prompt", body.prompt);
  else collectContent(fields, "/prompt", body.prompt);
  if (typeof body.input === "string") pushText(fields, "/input", body.input);
  else if (Array.isArray(body.input)) {
    for (let i = 0; i < body.input.length; i++) {
      const item = body.input[i];
      const itemPath = "/input/" + i;
      if (typeof item === "string") {
        pushText(fields, itemPath, item);
        continue;
      }
      if (!isObject(item)) continue;
      if (item.content !== undefined) collectContent(fields, itemPath + "/content", item.content);
      else if (item.type === "function_call") collectSerializedJSONText(fields, itemPath + "/arguments", item.arguments);
      else if (item.type === "custom_tool_call") collectJSONText(fields, itemPath + "/input", item.input);
      else if (item.type === "function_call_output" || item.type === "custom_tool_call_output" || item.type === "local_shell_call_output") {
        collectSerializedJSONText(fields, itemPath + "/output", item.output);
      } else if (item.type === "reasoning" && Array.isArray(item.summary)) {
        for (let j = 0; j < item.summary.length; j++) {
          if (isObject(item.summary[j])) pushText(fields, itemPath + "/summary/" + j + "/text", item.summary[j].text);
        }
      } else if (item.type === "refusal") {
        pushText(fields, itemPath + "/refusal", item.refusal);
      } else if (TEXT_PART_TYPES.includes(item.type)) pushText(fields, itemPath + "/text", item.text);
    }
  }
  if (Array.isArray(body.contents)) {
    for (let i = 0; i < body.contents.length; i++) {
      const content = body.contents[i];
      if (isObject(content)) collectContent(fields, "/contents/" + i + "/parts", content.parts);
    }
  }
  for (const key of ["systemInstruction", "system_instruction"]) {
    if (isObject(body[key])) collectContent(fields, "/" + key + "/parts", body[key].parts);
  }
  if (isObject(body.content)) collectContent(fields, "/content/parts", body.content.parts);
  if (Array.isArray(body.requests)) {
    for (let i = 0; i < body.requests.length; i++) {
      const request = body.requests[i];
      if (isObject(request) && isObject(request.content)) {
        collectContent(fields, "/requests/" + i + "/content/parts", request.content.parts);
      }
    }
  }
  for (const key of TASK_TEXT_KEYS) collectContent(fields, "/" + key, body[key]);
  if (isObject(body.input)) {
    collectContent(fields, "/input/prompt", body.input.prompt);
    pushText(fields, "/input/negative_prompt", body.input.negative_prompt);
    pushText(fields, "/input/negativePrompt", body.input.negativePrompt);
    if (Array.isArray(body.input.messages)) {
      for (let i = 0; i < body.input.messages.length; i++) {
        const message = body.input.messages[i];
        if (isObject(message)) collectContent(fields, "/input/messages/" + i + "/content", message.content);
      }
    }
  }
  if (isObject(body.parameters)) pushText(fields, "/parameters/negative_prompt", body.parameters.negative_prompt);
  if (Array.isArray(body.instances)) {
    for (let i = 0; i < body.instances.length; i++) {
      if (isObject(body.instances[i])) pushText(fields, "/instances/" + i + "/prompt", body.instances[i].prompt);
    }
  }
  if (Array.isArray(body.content)) collectContent(fields, "/content", body.content);
  // Rerank and search endpoints use query fields outside chat-style messages.
  pushText(fields, "/query", body.query);
  pushText(fields, "/ori_question", body.ori_question);
  if (Array.isArray(body.documents)) {
    for (let i = 0; i < body.documents.length; i++) {
      collectJSONText(fields, "/documents/" + i, body.documents[i]);
    }
  }
  if (isObject(body.commands)) collectJSONText(fields, "/commands/search_query", body.commands.search_query);

  // The search endpoints may put additional user text under protocol-specific
  // fields. Keep URLs as a whole text value, but do not rewrite model IDs or
  // other routing fields.
  for (const key of ["url", "text", "metadata", "ref_text", "tool_choice", "tools", "functions", "function_call", "response_format"]) {
    if (body[key] !== undefined) collectJSONText(fields, "/" + key, body[key]);
  }
  if (Array.isArray(body.messages)) {
    for (let i = 0; i < body.messages.length; i++) {
      const message = body.messages[i];
      if (!isObject(message)) continue;
      for (const key of ["tools", "tool_choice"]) {
        if (message[key] !== undefined) collectJSONText(fields, "/messages/" + i + "/" + key, message[key]);
      }
    }
  }
  return fields;
}

// Built-in types in their fixed order, then the custom rules. A custom rule
// without an id is named by its position in the list: rule-1, rule-2. Go-style
// patterns often start with (?i); JavaScript takes it as a flag.
function activeRules(config) {
  const defaultReplacement = config.replacement || "[REDACTED]";
  if (MEDIA_REFERENCE.test(defaultReplacement)) {
    throw new Error("Replacement text must not contain a media reference");
  }
  const categories = config.categories || DEFAULT_CATEGORIES;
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
    });
  }
  const customRules = config.rules || [];
  for (let i = 0; i < customRules.length; i++) {
    const rule = customRules[i];
    if (!isObject(rule) || !rule.pattern) continue;
    const id = rule.id || "rule-" + (i + 1);
    const replacement = rule.replacement || defaultReplacement;
    if (MEDIA_REFERENCE.test(replacement)) {
      throw new Error('Replacement for rule "' + id + '" must not contain a media reference');
    }
    let source = rule.pattern;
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
    const replyWindow = regexReplyWindow(source);
    rules.push({
      id: id,
      category: "custom",
      regex: regex,
      keepPrefix: false,
      replacement: replacement,
      count: 0,
      replyWindow: replyWindow.replyWindow,
      replyWindowFinite: replyWindow.replyWindowFinite,
    });
  }
  return rules;
}

// regexReplyWindow bounds the text needed to decide a match across streamed
// chunks. Assertions count toward the window. Unbounded repetition,
// backreferences, negative lookaheads and whole-stream anchors are not safe in
// a rolling window.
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
    return unbounded();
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
      // Word boundaries consume no text but need neighboring code units in
      // the held window to decide a match at a chunk edge.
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
      branch = add(branch, quantifiedWidth(atomWidth()));
    }
    return Math.max(longest, branch);
  }

  const replyWindow = expressionWidth(false);
  return {
    replyWindow: index === pattern.length ? replyWindow : unbounded(),
    replyWindowFinite: finite,
  };
}

function replyHold(config, rules) {
  if (config.replies !== true) return 0;
  let longest = 0;
  for (const rule of rules) {
    if (!rule.replyWindowFinite && rule.category !== "api_key") {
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

// Runs when an instance is saved, so a rule that cannot compile is refused
// there instead of failing every request.
export function validateConfig(config) {
  const normalized = config || {};
  replyHold(normalized, activeRules(normalized));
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
    const regex = new RegExp(rule.regex.source, rule.regex.flags);
    for (const match of text.matchAll(regex)) {
      if (match[0] !== "" && (!rule.valid || rule.valid(match[0]))) return rule.id;
    }
  }
  return "";
}

// Documents go by the same rules: text, PDF and DOCX files, as far as the
// host reads them. A whole, rewritable text file takes the new text. Other
// matched documents cannot be rewritten and fail the final check. With that
// check off they go as they are, and the record says they could not be
// rewritten. Images are not inspected. Document references by id or URL cannot
// be read and fail the final check, or pass through when it is off.
function redactAttachments(rules, finalCheck, effects) {
  const seen = new Set();
  for (const attachment of utils.attachments()) {
    if (attachment.kind !== "document") continue;
    if (!attachment.ref) {
      if (finalCheck !== "off") return "attachment_unchecked";
      continue;
    }
    if (seen.has(attachment.ref)) continue;
    seen.add(attachment.ref);
    const read = utils.mediaText(attachment.ref);
    if (!read) {
      if (finalCheck !== "off") return "attachment_unchecked";
      continue;
    }
    if (finalCheck !== "off" && (read.unchecked || typeof read.text !== "string")) return "attachment_unchecked";
    if (finalCheck !== "off" && read.truncated) return "attachment_truncated";
    if (typeof read.text !== "string") continue;
    const redacted = redact(rules, read.text);
    if (redacted.ruleId === "") continue;
    if (finalCheck !== "off") {
      const remainingRule = firstRemainingMatch(rules, redacted.text);
      if (remainingRule !== "") return remainingRule;
    }
    if (finalCheck !== "off" && attachment.rewritable !== true) return redacted.ruleId;
    if (MEDIA_REFERENCE.test(redacted.text)) {
      if (finalCheck !== "off") return redacted.ruleId;
      continue;
    }
    if (effects.length >= MAX_PLUGIN_EFFECTS) {
      if (finalCheck !== "off") return redacted.ruleId;
      continue;
    }
    const index = mediaIndex(attachment.ref);
    if (index === null) {
      if (finalCheck !== "off") return "attachment_unchecked";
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

// Egress cannot rewrite attachments: it runs after outbound, the last stage
// that accepts effects. It reads the final bytes and rejects content that a
// prior hook introduced or failed to remove.
function checkRedactedAttachments(rules) {
  const seen = new Set();
  for (const attachment of utils.attachments()) {
    if (attachment.kind !== "document") continue;
    if (!attachment.ref) return "attachment_unchecked";
    if (seen.has(attachment.ref)) continue;
    seen.add(attachment.ref);
    const read = utils.mediaText(attachment.ref);
    if (!read || read.unchecked || typeof read.text !== "string") return "attachment_unchecked";
    if (read.truncated) return "attachment_truncated";
    const result = redact(rules, read.text);
    if (result.ruleId !== "") return result.ruleId;
  }
  return "";
}

// The host takes at most this many json.patch operations from one result.
const MAX_PATCH_OPS = 512;
// A json.patch value must not hold a file reference.
const FILE_REF = /\[media:[0-9]{1,6}(?::[0-9a-f]{32})?\]/;
// The body member that holds an array while its file items are moved into
// it.
const SCRATCH = "__request_redact";

// foldedOps returns the operations that write value, already changed, at
// path, as few as it can: a value without files is replaced whole, and
// otherwise the changed members or items below it are written on their own.
// A replace cannot carry a file, so an array held by an object member may
// instead go into the scratch member without its file items, take them back
// by move in their order and then replace the member.
function foldedOps(path, value, changed, inObject) {
  if (value === null || typeof value !== "object" || !FILE_REF.test(JSON.stringify(value))) {
    return [{ op: "replace", path: path, value: value }];
  }
  const isArray = Array.isArray(value);
  const separate = [];
  const fileItemOps = [];
  const fileItems = [];
  const rest = [];
  for (const key of Object.keys(value)) {
    const itemPath = path + "/" + escapePointerSegment(key);
    const ops = changed.has(itemPath) ? foldedOps(itemPath, value[key], changed, !isArray) : [];
    separate.push(...ops);
    if (isArray && FILE_REF.test(JSON.stringify(value[key]))) {
      fileItems.push(Number(key));
      fileItemOps.push(...ops);
    } else if (isArray) {
      rest.push(value[key]);
    }
  }
  if (!isArray || !inObject || fileItems.length + fileItemOps.length + 2 >= separate.length) return separate;
  const merged = [{ op: "add", path: "/" + SCRATCH, value: rest }];
  // Each move takes an item out of the old array, which shifts the later
  // ones down by one.
  fileItems.forEach((index, moved) =>
    merged.push({
      op: "move",
      from: path + "/" + (index - moved),
      path: "/" + SCRATCH + "/" + index,
    })
  );
  merged.push({ op: "move", from: "/" + SCRATCH, path: path });
  return merged.concat(fileItemOps);
}

export function ingress(ctx, req) {
  if (!SUPPORTED_FORMATS.includes(ctx.format)) return { action: "continue" };
  const config = ctx.config || {};
  const rules = activeRules(config);
  if (rules.length === 0) return { action: "continue" };
  const changes = [];
  for (const field of collectTexts(req.body)) {
    if (field.serializedJSONInvalid === true) {
      if (config.finalCheck !== "off") return { action: "reject", code: "sensitive_content", ruleId: "serialized_json_unchecked" };
      const result = redact(rules, field.text);
      if (result.text !== field.text && !MEDIA_REFERENCE.test(result.text)) changes.push({ path: field.path, text: result.text });
      continue;
    }
    if (Object.prototype.hasOwnProperty.call(field, "serializedJSON")) {
      let result;
      try {
        result = redactSerializedJSON(rules, field.serializedJSON, config.finalCheck !== "off");
      } catch {
        if (config.finalCheck !== "off") return { action: "reject", code: "sensitive_content", ruleId: "serialized_json_unchecked" };
        continue;
      }
      if (result.unrewritableRule !== "" && config.finalCheck !== "off") {
        return { action: "reject", code: "sensitive_content", ruleId: result.unrewritableRule };
      }
      if (result.remainingRule !== "") return { action: "reject", code: "sensitive_content", ruleId: result.remainingRule };
      if (result.changed) {
        if (MEDIA_REFERENCE.test(result.text)) {
          if (config.finalCheck !== "off") {
            return { action: "reject", code: "sensitive_content", ruleId: result.ruleId };
          }
          continue;
        }
        changes.push({ path: field.path, text: result.text });
      }
      continue;
    }
    const result = redact(rules, field.text);
    if (config.finalCheck !== "off") {
      const ruleId = firstRemainingMatch(rules, result.text);
      if (ruleId !== "") return { action: "reject", code: "sensitive_content", ruleId: ruleId };
    }
    if (result.text === field.text) continue;
    if (MEDIA_REFERENCE.test(result.text)) {
      if (config.finalCheck !== "off") {
        return { action: "reject", code: "sensitive_content", ruleId: result.ruleId };
      }
      continue;
    }
    changes.push({ path: field.path, text: result.text });
  }
  let ops = changes.map((change) => ({
    op: "replace",
    path: change.path,
    value: change.text,
  }));
  // Past the host's limit the changes are written into the body and folded
  // into the members that hold them. A form body takes only replaces of its
  // text fields. When they still do not fit, the request is rejected, or with
  // the check before sending off the first changes are made and the rest
  // goes as it is.
  if (ops.length > MAX_PATCH_OPS) {
    let folded = null;
    if (req.form !== true && !(SCRATCH in req.body)) {
      // Hook arguments are read-only snapshots under API v1. Work on a copy
      // when folding writes, so this path follows the same rule as ordinary
      // patch effects.
      const body = JSON.parse(JSON.stringify(req.body));
      const changed = new Set();
      for (const change of changes) {
        const pointerKeys = change.path.split("/").slice(1);
        const keys = pointerKeys.map(unescapePointerSegment);
        let parent = body;
        for (let i = 0; i < keys.length - 1; i++) {
          changed.add("/" + pointerKeys.slice(0, i + 1).join("/"));
          parent = parent[keys[i]];
        }
        parent[keys[keys.length - 1]] = change.text;
        changed.add(change.path);
      }
      folded = [];
      for (const key of Object.keys(body)) {
        const path = "/" + escapePointerSegment(key);
        if (changed.has(path)) folded.push(...foldedOps(path, body[key], changed, true));
      }
    }
    if (folded !== null && folded.length <= MAX_PATCH_OPS) ops = folded;
    else if (config.finalCheck !== "off")
      return {
        action: "reject",
        code: "sensitive_content",
        ruleId: rules.find((rule) => rule.count > 0).id,
      };
    else ops = ops.slice(0, MAX_PATCH_OPS);
  }
  const effects = ops.length > 0 ? [{ type: "json.patch", ops: ops }] : [];
  const ruleId = redactAttachments(rules, config.finalCheck, effects);
  if (ruleId !== "") return { action: "reject", code: "sensitive_content", ruleId: ruleId };
  const findings = rules
    .filter((rule) => rule.count > 0)
    .map((rule) => ({
      rule: rule.id,
      category: rule.category,
      count: rule.count,
    }));
  return { action: "continue", effects: effects, findings: findings };
}

// The final body may carry text added after ingress, such as a channel's
// parameter override, or come from a channel whose instance never ran at
// ingress.
export function egress(ctx, req) {
  if (!SUPPORTED_FORMATS.includes(ctx.format)) return { action: "continue" };
  const config = ctx.config || {};
  if (config.finalCheck === "off") return { action: "continue" };
  const rules = activeRules(config);
  if (rules.length === 0) return { action: "continue" };
  for (const field of collectTexts(req.body)) {
    if (field.serializedJSONInvalid === true) return { action: "reject", code: "sensitive_content", ruleId: "serialized_json_unchecked" };
    if (Object.prototype.hasOwnProperty.call(field, "serializedJSON")) {
      let result;
      try {
        result = redactSerializedJSON(rules, field.serializedJSON, true);
      } catch {
        return { action: "reject", code: "sensitive_content", ruleId: "serialized_json_unchecked" };
      }
      if (result.ruleId !== "" || result.unrewritableRule !== "" || result.remainingRule !== "") {
        return { action: "reject", code: "sensitive_content", ruleId: result.ruleId || result.unrewritableRule || result.remainingRule };
      }
      continue;
    }
    for (const rule of rules) {
      if (applyRule(field.text, rule).count > 0) {
        return { action: "reject", code: "sensitive_content", ruleId: rule.id };
      }
    }
  }
  const attachmentRule = checkRedactedAttachments(rules);
  if (attachmentRule !== "") {
    return { action: "reject", code: "sensitive_content", ruleId: attachmentRule };
  }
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
      for (const match of output.text.matchAll(rule.regex)) {
        if (match[0] === "") continue;
        const start = match.index + (rule.keepPrefix && match[1] ? match[1].length : 0);
        const end = match.index + match[0].length;
        const atStreamBoundary = res.stream && !output.final && end === output.text.length;
        const incompleteInputWindow = atStreamBoundary;
        if (!rule.replyWindowFinite && atStreamBoundary && match[0].length > MAX_STREAM_API_KEY_LENGTH) {
          return {
            action: "stop",
            code: "sensitive_output_too_long",
            findings: [{ rule: rule.id, category: rule.category, count: 1 }],
          };
        }
        if (rule.valid && !rule.valid(match[0])) {
          // A random token may not contain a digit until later chunks arrive.
          // Keep a plausible credential prefix intact until it is complete.
          if (!rule.replyWindowFinite && atStreamBoundary) continue;
          continue;
        }
        if (incompleteInputWindow) {
          continue;
        }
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
