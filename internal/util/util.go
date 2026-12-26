// Package util 放置跨包共用的小工具。
package util

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"time"
)

// TruncRunes 按 Unicode 字符数截断字符串，超出部分直接丢弃。
func TruncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// RandomHex 生成 n 字节的随机十六进制串（2n 个字符）；随机源失败时退回时间戳。
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}
