const choices = {
  openai_http_protocol: ['auto', 'http1', 'http2'],
  openai_image_pool: ['auto', 'isolated', 'shared'],
  openai_image_protocol: ['auto', 'inherit', 'http1', 'http2'],
  openai_image_response_format: ['auto', 'url', 'b64_json']
}

export function readOpenAITransport(extra?: Record<string, unknown>) {
  const read = (key: keyof typeof choices) => {
    const value = extra?.[key]
    return typeof value === 'string' && choices[key].includes(value) ? value : 'auto'
  }
  const limit = extra?.openai_image_max_concurrency
  return {
    openai_http_protocol: read('openai_http_protocol'),
    openai_image_pool: read('openai_image_pool'),
    openai_image_protocol: read('openai_image_protocol'),
    openai_image_response_format: read('openai_image_response_format'),
    openai_image_max_concurrency: typeof limit === 'number' && limit > 0 ? limit : null,
    timing: extra?.openai_image_timing !== 'off'
  }
}

export type OpenAITransport = ReturnType<typeof readOpenAITransport>

export function writeOpenAITransport(extra: Record<string, unknown>, settings: OpenAITransport) {
  for (const key of Object.keys(choices) as (keyof typeof choices)[]) {
    if (settings[key] === 'auto') delete extra[key]
    else extra[key] = settings[key]
  }
  const limit = settings.openai_image_max_concurrency
  if (limit && Number.isSafeInteger(limit) && limit > 0) extra.openai_image_max_concurrency = limit
  else delete extra.openai_image_max_concurrency
  if (settings.timing) delete extra.openai_image_timing
  else extra.openai_image_timing = 'off'
}
