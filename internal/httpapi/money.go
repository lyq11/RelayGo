package httpapi

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// parseUSDToMicro 把美元金额字符串（如 "10"、"0.5"、"-1.25"）转成微美元 int64。
// 最多支持 6 位小数；非法输入返回错误。
func parseUSDToMicro(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("金额为空")
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return 0, errors.New("金额格式错误")
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" && frac == "" {
		return 0, errors.New("金额格式错误")
	}
	if whole == "" {
		whole = "0"
	}
	if strings.HasPrefix(whole, "+") || strings.HasPrefix(whole, "-") {
		return 0, errors.New("金额格式错误")
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 {
		return 0, errors.New("金额格式错误")
	}
	var f int64
	if hasFrac && frac != "" {
		for _, c := range frac {
			if c < '0' || c > '9' {
				return 0, errors.New("金额格式错误")
			}
		}
		if len(frac) > 6 {
			frac = frac[:6]
		}
		padded := frac + strings.Repeat("0", 6-len(frac))
		f, err = strconv.ParseInt(padded, 10, 64)
		if err != nil {
			return 0, errors.New("金额格式错误")
		}
	}
	if w > (math.MaxInt64-f)/1000000 {
		return 0, errors.New("金额超出可表示范围")
	}
	micro := w*1_000_000 + f
	if neg {
		micro = -micro
	}
	return micro, nil
}
