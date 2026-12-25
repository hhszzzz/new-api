export const meta = {
  apiVersion: 1,
  key: "param-override",
  name: { en: "Global parameter override", zh: "全局参数覆盖" },
  description: {
    en: "Applies global or group parameter rules before channel overrides",
    zh: "在渠道覆盖前应用全局或分组参数规则",
  },
  version: "1.1.0",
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

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function validateConfig(config) {
  const override = (config || {}).override;
  if (override !== undefined && !isObject(override)) {
    throw new Error("Parameter override must be a JSON object");
  }
}

// The host applies the parameter override language itself through the
// param.override effect: it returns the changed body, validates its headers
// and turns a return_error operation into a rejection.
export function outbound(ctx, _req) {
  const override = (ctx.config || {}).override;
  if (!isObject(override) || Object.keys(override).length === 0) return { action: "continue" };
  return { action: "continue", effects: [{ type: "param.override", override }] };
}
