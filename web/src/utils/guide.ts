export const languages = ['cURL', 'Python', 'Node.js', 'PowerShell'] as const
export type Language = typeof languages[number]
export interface GuideModel { model: string; protocols: string[]; stream?: boolean }

export function ccSwitchLink(app:string, endpoint:string, model:string, apiKey:string){
  const params=new URLSearchParams({resource:'provider',app,name:'飞鱼 API · '+model,endpoint,model,apiKey})
  return 'ccswitch://v1/import?'+params.toString()
}

export function openCCSwitch(link:string){
  window.location.assign(link)
}

export function apiBase(value: string) {
  try {
    const url = new URL((value || '').trim())
    if (!/^https?:$/.test(url.protocol) || url.username || url.password || url.search || url.hash) return ''
    const path = url.pathname.replace(/\/+$/, '')
    if (/\/v1\/.+/.test(path)) return ''
    return url.origin + path + (path.endsWith('/v1') ? '' : '/v1')
  } catch { return '' }
}

export const shell = (s: string) => "'" + s.replace(/'/g, "'\\''") + "'"
export const ps = (s: string) => "'" + s.replace(/['‘’‚‛]/g, c => c + c) + "'"
export const pathFor = (protocol: string) =>
  protocol === 'Responses' ? 'responses' : protocol === 'Messages' ? 'messages' : 'chat/completions'

export function example(base: string, model: string, protocol: string, lang: Language, stream: boolean) {
  const messages = protocol === 'Messages', responses = protocol === 'Responses'
  const path = pathFor(protocol)
  const data = {
    model,
    ...(responses ? { input: '你好', max_output_tokens: 64 } :
      { messages: [{role: 'user', content: '你好'}], max_tokens: 64 }),
    ...(stream && lang === 'cURL' ? {stream: true} : {})
  }
  const json = JSON.stringify(data)
  const url = base + '/' + path
  if (lang === 'Python') {
    const sdk = messages ? 'Anthropic' : 'OpenAI'
    const method = messages ? 'messages' : responses ? 'responses' : 'chat.completions'
    const output = messages ? '[b.text for b in result.content if b.type == "text"]' :
      responses ? 'result.output_text' : 'result.choices[0].message.content'
    const addr = base ? JSON.stringify(messages ? base.slice(0,-3) : base) :
      'os.environ["RELAYGO_BASE_URL"]' + (messages ? '.removesuffix("/v1")' : '')
    return [
      'import os', 'from ' + sdk.toLowerCase() + ' import ' + sdk, '',
      'client = ' + sdk + '(', '    api_key=os.environ["RELAYGO_API_KEY"],',
      '    base_url=' + addr + ',', '    max_retries=0,', ')',
      'result = client.' + method + '.create(',
      ...Object.entries(data).map(([k,v]) => '    ' + k + '=' + JSON.stringify(v) + ','),
      ')', 'print(' + output + ')'
    ].join('\n')
  }
  if (lang === 'Node.js') {
    const addr = base ? JSON.stringify(url) : 'process.env.RELAYGO_BASE_URL + "/' + path + '"'
    return [
      'const key = process.env.RELAYGO_API_KEY',
      'if (!key) throw new Error("缺少 RELAYGO_API_KEY")',
      'const res = await fetch(' + addr + ', {', '  method: "POST",', '  redirect: "error",',
      '  headers: {', '    "Content-Type": "application/json",',
      messages ? '    "x-api-key": key,\n    "anthropic-version": "2023-06-01"' : '    Authorization: "Bearer " + key',
      '  },', '  body: JSON.stringify(' + json + ')', '})',
      'if (!res.ok) throw new Error(res.status + " " + await res.text())',
      'console.log(await res.json())'
    ].join('\n')
  }
  if (lang === 'PowerShell') {
    return [
      '$headers = @{',
      messages ? '  "x-api-key" = $env:RELAYGO_API_KEY\n  "anthropic-version" = "2023-06-01"' :
        '  Authorization = "Bearer $env:RELAYGO_API_KEY"', '}',
      '$url = ' + (base ? ps(url) : '"$env:RELAYGO_BASE_URL/' + path + '"'),
      '$body = [Text.Encoding]::UTF8.GetBytes(' + ps(json) + ')',
      'Invoke-RestMethod -Method Post -Uri $url -Headers $headers -ContentType "application/json" -Body $body | ConvertTo-Json -Depth 20'
    ].join('\n')
  }
  return [
    'curl -sS' + (stream ? ' -N' : '') + ' ' + (base ? shell(url) : '"$RELAYGO_BASE_URL/' + path + '"'),
    ...(messages ? ['-H "x-api-key: $RELAYGO_API_KEY"', '-H "anthropic-version: 2023-06-01"'] :
      ['-H "Authorization: Bearer $RELAYGO_API_KEY"']),
    '-H "Content-Type: application/json"', '-d ' + shell(json)
  ].join(' \\\n  ')
}
