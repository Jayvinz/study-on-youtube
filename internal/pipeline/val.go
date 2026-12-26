package pipeline

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// jsNum 模拟 JS 的 Number(x) 转换：null → 0、布尔 → 0/1、数字字符串 → 数值，无法解析为 NaN。
type jsNum float64

func (n *jsNum) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err == nil {
			*n = jsNum(parseJSNumberString(str))
			return nil
		}
		*n = jsNum(math.NaN())
		return nil
	}
	switch s {
	case "true":
		*n = 1
		return nil
	case "false":
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*n = jsNum(math.NaN())
		return nil
	}
	*n = jsNum(f)
	return nil
}

func parseJSNumberString(s string) float64 {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

func (n jsNum) float() float64 { return float64(n) }

// orZero 模拟 Number(x) || 0。
func (n jsNum) orZero() float64 {
	f := float64(n)
	if math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
		return 0
	}
	return f
}

func (n jsNum) isInt() bool {
	f := float64(n)
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f)
}

// jsRawString 模拟 JS 的 String(x)（用于模型可能返回数字等非字符串字段的场景）。
func jsRawString(raw json.RawMessage) string {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || string(b) == "null" {
		return ""
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err == nil {
			return s
		}
		return ""
	}
	switch string(b) {
	case "true", "false":
		return string(b)
	}
	var num json.Number
	if err := json.Unmarshal(b, &num); err == nil {
		return num.String()
	}
	// 数组/对象：JS String() 会得到 "..."; 这里按空串处理（模型不应返回这类值）
	return ""
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
