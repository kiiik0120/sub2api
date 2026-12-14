import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import OpenAITransportSettings from '../OpenAITransportSettings.vue'
import { readOpenAITransport, writeOpenAITransport } from '../openAITransport'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('OpenAI transport settings', () => {
  it('saves explicit choices, reloads them, and restores defaults without disturbing other fields', async () => {
    const settings = readOpenAITransport()
    const wrapper = mount(OpenAITransportSettings, { props: {
      baseUrl: 'https://api.moldex.ai/v1', modelValue: settings
    } })
    expect(wrapper.text()).toContain('transport.moldex')
    const selects = wrapper.findAll('select')
    for (const [i, value] of ['http2', 'shared', 'inherit', 'url'].entries()) {
      await selects[i].setValue(value)
    }
    await wrapper.get('input[type="number"]').setValue(4)
    await wrapper.get('input[type="checkbox"]').setValue(false)
    const extra = { unrelated: true }
    writeOpenAITransport(extra, settings)
    expect(extra).toEqual({
      unrelated: true, openai_http_protocol: 'http2', openai_image_pool: 'shared',
      openai_image_protocol: 'inherit', openai_image_response_format: 'url',
      openai_image_max_concurrency: 4, openai_image_timing: 'off'
    })
    expect(readOpenAITransport(extra)).toEqual(settings)
    writeOpenAITransport(extra, readOpenAITransport())
    expect(extra).toEqual({ unrelated: true })
    await wrapper.setProps({ baseUrl: 'https://tokenhub.tencentmaas.com/v1' })
    expect(wrapper.find('details').exists()).toBe(false)
  })
})
