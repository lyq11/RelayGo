const families: [RegExp, string][] = [
  [/^(?:gpt|chatgpt|o[134])(?:[-_.\d]|$)/, 'GPT'],
  [/^codex/, 'Codex'],
  [/^claude/, 'Claude'],
  [/^gemini/, 'Gemini'],
  [/^deepseek/, 'DeepSeek'],
  [/^qwen/, 'Qwen'],
  [/^(kimi|moonshot)/, 'Kimi'],
  [/^glm/, 'GLM'],
  [/^grok/, 'Grok'],
  [/^minimax/, 'MiniMax'],
  [/^llama/, 'Llama'],
  [/^mistral/, 'Mistral'],
  [/^doubao/, '豆包'],
]

export function modelCategory(name: string, override?: string) {
  if (override?.trim()) return override.trim()
  const model = (name || '').toLowerCase().split('/').pop() || ''
  return families.find(([prefix]) => prefix.test(model))?.[1] ?? '其他'
}
