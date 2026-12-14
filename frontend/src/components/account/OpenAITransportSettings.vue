<template>
  <details v-if="host !== 'tokenhub.tencentmaas.com'" class="border-t border-gray-200 pt-4 dark:border-dark-600">
    <summary class="input-label cursor-pointer">{{ t(prefix + 'title') }}</summary>
    <p class="input-hint mb-3">{{ t(prefix + (host === 'api.moldex.ai' ? 'moldex' : 'hint')) }}</p>
    <div class="grid gap-4 sm:grid-cols-2">
      <label>
        <span class="input-label">{{ t(prefix + 'protocol') }}</span>
        <select v-model="settings.openai_http_protocol" class="input">
          <option value="auto">{{ t(prefix + 'auto') }}</option>
          <option value="http1">HTTP/1.1</option>
          <option value="http2">HTTP/2</option>
        </select>
      </label>
      <label>
        <span class="input-label">{{ t(prefix + 'pool') }}</span>
        <select v-model="settings.openai_image_pool" class="input">
          <option value="auto">{{ t(prefix + 'auto') }}</option>
          <option value="isolated">{{ t(prefix + 'isolated') }}</option>
          <option value="shared">{{ t(prefix + 'shared') }}</option>
        </select>
      </label>
      <label>
        <span class="input-label">{{ t(prefix + 'imageProtocol') }}</span>
        <select v-model="settings.openai_image_protocol" class="input">
          <option value="auto">{{ t(prefix + 'auto') }}</option>
          <option value="inherit">{{ t(prefix + 'inherit') }}</option>
          <option value="http1">HTTP/1.1</option>
          <option value="http2">HTTP/2</option>
        </select>
      </label>
      <label>
        <span class="input-label">{{ t(prefix + 'format') }}</span>
        <select v-model="settings.openai_image_response_format" class="input">
          <option value="auto">{{ t(prefix + 'unchanged') }}</option>
          <option value="url">URL</option>
          <option value="b64_json">Base64</option>
        </select>
      </label>
      <label>
        <span class="input-label">{{ t(prefix + 'limit') }}</span>
        <input v-model.number="settings.openai_image_max_concurrency" class="input" type="number" min="1" step="1" :placeholder="t(prefix + 'unlimited')" />
      </label>
      <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
        <input v-model="settings.timing" type="checkbox" />
        {{ t(prefix + 'timing') }}
      </label>
    </div>
    <p class="input-hint">{{ t(prefix + 'note') }}</p>
  </details>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpenAITransport } from './openAITransport'

const props = defineProps<{ baseUrl: string }>()
const settings = defineModel<OpenAITransport>({ required: true })
const { t } = useI18n()
const prefix = 'admin.accounts.openai.transport.'
const host = computed(() => {
  try {
    return new URL(props.baseUrl.trim()).hostname
  } catch {
    return ''
  }
})
</script>
