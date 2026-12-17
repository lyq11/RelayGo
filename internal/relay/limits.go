package relay

import (
	"errors"
	"io"
	"math"
	"net"
	"syscall"
)

// errResponseTooLarge 表示上游响应超过 relay.max_response_bytes 上限（与正常 EOF 区分开）。
var errResponseTooLarge = errors.New("上游响应超过大小上限")

// readAllLimited 读取全部内容，超过 limit 时返回 errResponseTooLarge。
// 与 io.LimitReader 直接 io.ReadAll 的区别：能区分"正常读完"和"被截断"。
func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = 32 << 20
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errResponseTooLarge
	}
	return b, nil
}

// applyOutputCap 把生效的输出上限写进请求体并返回生效值。
//
// 同一个值同时用于：发给上游的请求、预算预授权、TPM 预扣（F01）。
// 请求里没写或写得比上限大 → 收紧到上限；写得比上限小 → 保持客户端的值。
func applyOutputCap(payload map[string]any, endpoint string, capOut int64) int64 {
	if endpoint == endpointEmbeddings {
		return 0
	}
	key := "max_tokens"
	if endpoint == endpointResponses {
		key = "max_output_tokens"
	} else if _, hasCompletion := payload["max_completion_tokens"]; hasCompletion {
		if _, hasMax := payload["max_tokens"]; !hasMax {
			key = "max_completion_tokens" // 保持客户端使用的字段名（o 系列只认这个）
		}
	}
	cur := int64(0)
	if v, ok := payload[key]; ok && v != nil {
		cur = numFromAny(v)
	}
	if cur <= 0 || (capOut > 0 && cur > capOut) {
		payload[key] = capOut
		cur = capOut
	}
	// 其它输出上限字段若也出现，同步裁剪，避免上游优先取到更大的那个
	for _, k := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if k == key {
			continue
		}
		v, ok := payload[k]
		if !ok || v == nil {
			continue
		}
		if n := numFromAny(v); n <= 0 || n > cur {
			payload[k] = cur
		}
	}
	return cur
}

// estimateOutput distinguishes the per-choice upstream cap from the total hold.
func estimateOutput(payload map[string]any, endpoint string, capOut int64) (int64, bool) {
	if endpoint == endpointEmbeddings {
		return 0, true
	}
	copies := int64(1)
	for _, k := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens", "n", "best_of"} {
		v := payload[k]
		if v == nil {
			continue
		}
		n := numFromAny(v)
		if n <= 0 {
			return 0, false
		}
		if k == "n" || k == "best_of" {
			if n > 128 {
				return 0, false
			}
			copies = max(copies, n)
		}
	}
	if endpoint == endpointCompletions {
		if prompts, ok := payload["prompt"].([]any); ok && len(prompts) > 0 {
			switch prompts[0].(type) {
			case string, []any:
				copies *= int64(len(prompts))
			}
		}
	}
	limit := applyOutputCap(payload, endpoint, capOut)
	if limit <= 0 || limit > math.MaxInt64/copies {
		return 0, false
	}
	return limit * copies, true
}

// isSafeRetryError 区分可安全重试的传输错误（连接尚未建立，上游肯定没处理过请求）
// 与结果未知的失败（超时、连接中断、读响应失败等，上游可能已处理并计费）。
// 只有前者才允许换下一个上游重试，避免重复上游成本（F07）。
func isSafeRetryError(err error) bool {
	if err == nil {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	return false
}
