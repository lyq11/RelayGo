#!/usr/bin/env bash
# 端到端冒烟脚本：建站点 -> 同步模型 -> 建绑定 -> 建 Key -> 调 relay -> 查日志/统计
# 用法: BASE=http://127.0.0.1:8081 UPSTREAM=http://127.0.0.1:19000/v1 bash scripts/smoke.sh
set -euo pipefail

BASE=${BASE:-http://127.0.0.1:8081}
RELAY=${RELAY:-http://127.0.0.1:8080}
UPSTREAM=${UPSTREAM:-http://127.0.0.1:19000/v1}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:?set ADMIN_PASS}
ADMIN_ENTRY=${ADMIN_ENTRY:?set ADMIN_ENTRY to the last part of your private URL}
SUF=${SUF:-$(date +%s)}   # 每次运行用唯一后缀，脚本可重复执行

say() { printf '\n=== %s ===\n' "$*"; }

say "1. 登录控制台"
TOKEN=$(curl -sS -X POST "$BASE/api/v1/auth/login" -H 'Content-Type: application/json' \
  -d "$(jq -nc --arg username "$ADMIN_USER" --arg password "$ADMIN_PASS" --arg entry "$ADMIN_ENTRY" '{$username,$password,$entry}')" | jq -er .token)

AUTH=(-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json')

say "2. 创建账户"
ACC_ID=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/accounts" \
  -d "{\"name\":\"演示客户 $SUF\",\"slug\":\"demo-$SUF\",\"note\":\"冒烟测试用\"}" | jq -r .id)
echo "account id = $ACC_ID"

say "3. 创建上游站点"
SITE_ID=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/sites" \
  -d "{\"name\":\"假上游-$SUF\",\"base_url\":\"$UPSTREAM\",\"api_key\":\"sk-upstream-demo-key-123456\",\"timeout_ms\":30000}" | jq -r .id)
echo "site id = $SITE_ID"

say "4. 测试连通性 + 同步上游模型"
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/sites/$SITE_ID/test" | jq .
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/sites/$SITE_ID/sync-models" | jq .
MODELS=$(curl -sS "${AUTH[@]}" "$BASE/api/v1/site-models?site_id=$SITE_ID")
echo "$MODELS" | jq -c '.items[] | {id, upstream_name}'
GPT4O_ID=$(echo "$MODELS" | jq -r '.items[] | select(.upstream_name=="gpt-4o") | .id')

say '5. 设置上游模型单价（$1/Mtok 输入, $2/Mtok 输出, $0.1/Mtok 缓存读）'
curl -sS "${AUTH[@]}" -X PUT "$BASE/api/v1/site-models/$GPT4O_ID" \
  -d '{"upstream_name":"gpt-4o","display_name":"GPT-4o","context_window":128000,
       "price_in_micro":1000000,"price_out_micro":2000000,
       "price_cache_read_micro":100000,"price_cache_write_micro":1250000}' | jq -c '{id,upstream_name,price_in_micro,price_out_micro}'

say "6. 创建绑定层（对外模型名 my-gpt-4o-$SUF）并绑定到上游 gpt-4o"
MODEL=${MODEL:-my-gpt-4o-$SUF}
BIND_ID=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/bindings" \
  -d "{\"public_name\":\"my-gpt-4o-$SUF\",\"description\":\"对外分发的模型\",\"strategy\":\"priority\",\"max_output_tokens_cap\":1024}" | jq -r .id)
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/bindings/$BIND_ID/targets" \
  -d "{\"site_model_id\":$GPT4O_ID,\"priority\":0,\"weight\":1}" | jq -c '{id,site_model_id,priority,weight}'
echo "binding id = $BIND_ID"

say "7. 创建下游 API Key"
KEY_RESP=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/keys" \
  -d "{\"account_id\":$ACC_ID,\"name\":\"演示 Key\",\"allowed_all_bindings\":true}")
KEY=$(echo "$KEY_RESP" | jq -r .key)
KEY_ID=$(echo "$KEY_RESP" | jq -r .data.id)
echo "key id = $KEY_ID"

say "8. 创建预算：该 Key 总额度 \$0.02；账户日预算 \$1"
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/budgets" \
  -d "{\"scope\":\"key\",\"scope_id\":$KEY_ID,\"period\":\"total\",\"limit_micro\":20000,\"note\":\"演示预算\"}" | jq -c '{id,scope,period,limit_micro}'
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/budgets" \
  -d "{\"scope\":\"account\",\"scope_id\":$ACC_ID,\"period\":\"day\",\"limit_micro\":1000000}" | jq -c '{id,scope,period,limit_micro}'

say "9. 下游 /v1/models"
curl -sS -m 10 "$RELAY/v1/models" -H "Authorization: Bearer $KEY" | jq .

say "10. 非流式 /v1/chat/completions"
curl -sS -m 20 "$RELAY/v1/chat/completions" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","messages":[{"role":"user","content":"你好"}]}' | jq -c '{id,model,usage}'

say "11. 流式 /v1/chat/completions"
curl -sS -m 20 -N "$RELAY/v1/chat/completions" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","stream":true,"messages":[{"role":"user","content":"你好"}]}' | tail -5

say "12. 流式 /v1/responses"
curl -sS -m 20 -N "$RELAY/v1/responses" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","input":"你好","stream":true}' | tail -4

say "12.1 Anthropic 协议 /v1/messages（非流式）"
curl -sS -m 20 "$RELAY/v1/messages" -H "x-api-key: $KEY" -H 'anthropic-version: 2023-06-01' \
  -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","max_tokens":64,"messages":[{"role":"user","content":"你好"}]}' \
  | jq -c '{type,role,model,stop_reason,usage,text:(.content[0].text // "")}'

say "12.2 Anthropic 协议 /v1/messages（流式，事件计数）"
curl -sS -m 20 -N "$RELAY/v1/messages" -H "x-api-key: $KEY" -H 'anthropic-version: 2023-06-01' \
  -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"你好"}]}' \
  | grep -E '^event:' | sort | uniq -c

say "13. 用错误 Key 访问（应 401）"
curl -sS -o /dev/null -w "status=%{http_code}\n" "$RELAY/v1/chat/completions" -H "Authorization: Bearer sk-ml-wrong" \
  -H 'Content-Type: application/json' -d '{"model":"'$MODEL'","messages":[]}'

say "14. 未知模型（应 404）"
curl -sS -o /dev/null -w "status=%{http_code}\n" "$RELAY/v1/chat/completions" -H "Authorization: Bearer $KEY" \
  -H 'Content-Type: application/json' -d '{"model":"nope","messages":[]}'

say "15. 请求日志（最近 5 条）"
curl -sS "${AUTH[@]}" "$BASE/api/v1/logs?page_size=5" | jq -c '.items[] | {id,endpoint,stream,status_code,prompt_tokens,completion_tokens,cached_tokens,cost_micro,charged_micro,latency_ms,ttft_ms}'

say "16. 概览统计"
curl -sS "${AUTH[@]}" "$BASE/api/v1/stats/overview" | jq .

say "17. 按模型聚合"
curl -sS "${AUTH[@]}" "$BASE/api/v1/stats/breakdown?dimension=binding&from=$(date -d '-1 day' +%F)" | jq .

say "18. 预算使用情况"
curl -sS "${AUTH[@]}" "$BASE/api/v1/budgets" | jq -c '.items[] | {scope,period,limit_micro,used_micro,reserved_micro,scope_name}'

# ============================ Anthropic 协议上游站点 ============================

say "19. 创建 Anthropic 协议上游站点（protocol=anthropic）"
APISITE_ID=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/sites" \
  -d "{\"name\":\"假 Anthropic 上游-$SUF\",\"protocol\":\"anthropic\",\"base_url\":\"$UPSTREAM\",\"api_key\":\"sk-ant-fake-key-0001\",\"timeout_ms\":30000}" \
  | jq -r .id)
echo "anthropic site id = $APISITE_ID"
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/sites/$APISITE_ID/sync-models" | jq -c .
APIMODEL_ID=$(curl -sS "${AUTH[@]}" "$BASE/api/v1/site-models?site_id=$APISITE_ID" | jq -r '.items[0].id')
curl -sS "${AUTH[@]}" -X PUT "$BASE/api/v1/site-models/$APIMODEL_ID" \
  -d '{"upstream_name":"'$(curl -sS "${AUTH[@]}" "$BASE/api/v1/site-models?site_id=$APISITE_ID" | jq -r '.items[0].upstream_name')'",
       "display_name":"Claude 上游模型","context_window":200000,
       "price_in_micro":3000000,"price_out_micro":15000000,
       "price_cache_read_micro":300000,"price_cache_write_micro":3750000}' \
  | jq -c '{id,upstream_name,price_in_micro}'

say "20. 绑定 Anthropic 上游（对外模型名 my-claude-$SUF）"
CLAUDE_BIND=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/bindings" \
  -d "{\"public_name\":\"my-claude-$SUF\",\"description\":\"Anthropic 上游\",\"strategy\":\"priority\",\"max_output_tokens_cap\":1024}" | jq -r .id)
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/bindings/$CLAUDE_BIND/targets" \
  -d "{\"site_model_id\":$APIMODEL_ID,\"priority\":0,\"weight\":1}" | jq -c '{id,site_model_id}'

say "21. Anthropic 上游 + OpenAI 协议入口（/v1/chat/completions）"
curl -sS -m 20 "$RELAY/v1/chat/completions" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"my-claude-'$SUF'","messages":[{"role":"user","content":"你好"}]}' \
  | jq -c '{model,content:.choices[0].message.content,finish:.choices[0].finish_reason,usage}'

say "22. Anthropic 上游 + Anthropic 协议入口（/v1/messages，双协议互转）"
curl -sS -m 20 "$RELAY/v1/messages" -H "x-api-key: $KEY" -H 'anthropic-version: 2023-06-01' \
  -H 'Content-Type: application/json' \
  -d '{"model":"my-claude-'$SUF'","max_tokens":64,"messages":[{"role":"user","content":"你好"}]}' \
  | jq -c '{type,role,model,stop_reason,usage,text:(.content[0].text // "")}'

say "23. Anthropic 上游 + 流式（/v1/chat/completions stream → OpenAI chunk 流）"
curl -sS -m 20 -N "$RELAY/v1/chat/completions" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"my-claude-'$SUF'","stream":true,"messages":[{"role":"user","content":"你好"}]}' \
  | grep -E '^data:' | tail -3

say "24. Anthropic 上游 + 流式（/v1/messages stream → Anthropic 事件流）"
curl -sS -m 20 -N "$RELAY/v1/messages" -H "x-api-key: $KEY" -H 'anthropic-version: 2023-06-01' \
  -H 'Content-Type: application/json' \
  -d '{"model":"my-claude-'$SUF'","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"你好"}]}' \
  | grep -E '^event:' | sort | uniq -c

say "25. count_tokens 辅助端点"
curl -sS -m 10 "$RELAY/v1/messages/count_tokens" -H "x-api-key: $KEY" -H 'anthropic-version: 2023-06-01' \
  -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o-'$SUF'","messages":[{"role":"user","content":"hello world"}]}' | jq -c .

# ============================ 预付费余额 / 账本 / token 预算 / 指标 ============================

say "26. 预付费账户：充值 → 调用 → 余额与账本"
PAID_ID=$(curl -fsS "${AUTH[@]}" -X POST "$BASE/api/v1/accounts" \
  -d "{\"name\":\"预付费 $SUF\",\"slug\":\"paid-$SUF\",\"prepaid\":true}" | jq -er .id)
PKEY_RESP=$(curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/keys" \
  -d "{\"account_id\":$PAID_ID,\"name\":\"预付费 Key $SUF\"}")
PKEY=$(echo "$PKEY_RESP" | jq -r .key)
PKEY_ID=$(echo "$PKEY_RESP" | jq -r .data.id)
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/accounts/$PAID_ID/topup" \
  -d '{"amount_usd":"1","note":"冒烟充值"}' | jq -c '{balance_micro, reason:.entry.reason, delta:.entry.delta_micro}'
curl -sS -m 20 "$RELAY/v1/chat/completions" -H "Authorization: Bearer $PKEY" -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","messages":[{"role":"user","content":"你好"}]}' | jq -c '{id,usage}'
curl -sS "${AUTH[@]}" "$BASE/api/v1/accounts/$PAID_ID/ledger?page_size=5" \
  | jq -c '{balance_micro, total, items:[.items[]|{reason,delta_micro,balance_after_micro,ref_request_id}]}'

say "27. 预付费余额不足 → 402"
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/accounts/$PAID_ID/topup" \
  -d '{"amount_micro":-998000,"note":"扣到不足一次请求"}' | jq -c '{balance_micro}'
result=$(mktemp)
trap 'rm -f "$result"' EXIT
curl -sS -o "$result" -w 'status=%{http_code}\n' "$RELAY/v1/chat/completions" \
  -H "Authorization: Bearer $PKEY" -H 'Content-Type: application/json' \
  -d '{"model":"'$MODEL'","messages":[{"role":"user","content":"你好"}]}'
jq -c '.error.code, .error.message' "$result"

say "28. token 计量预算（unit=tokens）"
curl -sS "${AUTH[@]}" -X POST "$BASE/api/v1/budgets" \
  -d "{\"scope\":\"key\",\"scope_id\":$PKEY_ID,\"period\":\"total\",\"unit\":\"tokens\",\"limit_micro\":100000}" \
  | jq -c '{id,unit,limit_micro}'
curl -sS "${AUTH[@]}" "$BASE/api/v1/budgets" | jq -c '.items[] | select(.unit=="tokens") | {scope,unit,limit_micro,used_tokens,reserved_tokens}'

say "29. Prometheus 指标（管理端口 /metrics）"
curl -sS "$BASE/metrics" | grep -E '^(modles_relay_requests_total\{|modles_relay_tokens_total\{kind="prompt"\}|modles_upstream_attempts_total\{|modles_budget_rejected_total|modles_settle_retries_pending |modles_reservations_open |modles_uptime_seconds )' | head -10

echo
echo "冒烟脚本执行完毕 ✔"
