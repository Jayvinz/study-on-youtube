// Package lang 定义项目支持的主语言（翻译 / 预习文稿 / 测验 / 界面默认语言）。
//
// 可选集合：中文（默认）+ 日语、韩语、阿拉伯语、俄语、泰语、印尼语（6 种非英语流行语言）+ 英语。
package lang

import "strings"

// Default 是未配置主语言时的默认语言代码。
const Default = "zh"

// SettingPrimary 是 settings 表中保存主语言的键名。
const SettingPrimary = "primary_language"

// Info 描述一种受支持的语言。
type Info struct {
	Code          string `json:"code"`
	NativeName    string `json:"nativeName"`
	EnglishName   string `json:"englishName"`
	Dir           string `json:"dir"`
	TranscriptTag string `json:"-"`
	Heading       string `json:"-"` // 预习文稿缺少小标题时的兜底文案
}

var supported = []Info{
	{Code: "zh", NativeName: "中文", EnglishName: "Chinese (Simplified)", Dir: "ltr", TranscriptTag: "zh-Hans", Heading: "要点"},
	{Code: "en", NativeName: "English", EnglishName: "English", Dir: "ltr", TranscriptTag: "en", Heading: "Key Points"},
	{Code: "ja", NativeName: "日本語", EnglishName: "Japanese", Dir: "ltr", TranscriptTag: "ja", Heading: "要点"},
	{Code: "ko", NativeName: "한국어", EnglishName: "Korean", Dir: "ltr", TranscriptTag: "ko", Heading: "핵심 요점"},
	{Code: "ar", NativeName: "العربية", EnglishName: "Arabic", Dir: "rtl", TranscriptTag: "ar", Heading: "النقاط الرئيسية"},
	{Code: "ru", NativeName: "Русский", EnglishName: "Russian", Dir: "ltr", TranscriptTag: "ru", Heading: "Ключевые моменты"},
	{Code: "th", NativeName: "ไทย", EnglishName: "Thai", Dir: "ltr", TranscriptTag: "th", Heading: "ประเด็นสำคัญ"},
	{Code: "id", NativeName: "Bahasa Indonesia", EnglishName: "Indonesian", Dir: "ltr", TranscriptTag: "id", Heading: "Poin Penting"},
}

// All 返回全部受支持语言的副本（按展示顺序）。
func All() []Info {
	out := make([]Info, len(supported))
	copy(out, supported)
	return out
}

// Normalize 把语言代码 / 别名归一化为受支持的短代码；无法识别时返回去空白小写后的原值。
func Normalize(code string) string {
	v := strings.ToLower(strings.TrimSpace(code))
	if v == "" {
		return ""
	}
	v = strings.ReplaceAll(v, "_", "-")
	switch v {
	case "chinese", "mandarin", "zh", "yue", "cantonese", "zh-cn", "zh-hans", "zh-sg":
		return "zh"
	case "english", "en", "en-us", "en-gb":
		return "en"
	case "japanese", "ja", "jp", "ja-jp":
		return "ja"
	case "korean", "ko", "kr", "ko-kr":
		return "ko"
	case "arabic", "ar", "ar-sa", "ar-eg":
		return "ar"
	case "russian", "ru", "ru-ru":
		return "ru"
	case "thai", "th", "th-th":
		return "th"
	case "indonesian", "id", "in", "id-id":
		return "id"
	}
	if i := strings.IndexByte(v, '-'); i > 0 {
		return Normalize(v[:i])
	}
	return v
}

// Valid 报告归一化后的代码是否受支持。
func Valid(code string) bool {
	_, ok := Lookup(code)
	return ok
}

// Lookup 查找语言信息。
func Lookup(code string) (Info, bool) {
	n := Normalize(code)
	for _, l := range supported {
		if l.Code == n {
			return l, true
		}
	}
	return Info{}, false
}

// MustInfo 返回语言信息；未知代码回退到默认语言中文。
func MustInfo(code string) Info {
	if l, ok := Lookup(code); ok {
		return l
	}
	l, _ := Lookup(Default)
	return l
}

// Name 返回英文语言名（用于 prompt）。
func Name(code string) string { return MustInfo(code).EnglishName }

// NativeName 返回本地语言名。
func NativeName(code string) string { return MustInfo(code).NativeName }

// Dir 返回文字方向（ltr / rtl）。
func Dir(code string) string { return MustInfo(code).Dir }

// TranscriptTag 返回字幕内容的语言标记（如 zh-Hans）。
func TranscriptTag(code string) string { return MustInfo(code).TranscriptTag }

// Heading 返回预习文稿缺少小标题时的兜底文案。
func Heading(code string) string { return MustInfo(code).Heading }

// Matches 判断检测到的语言是否与主语言相同（用于决定是否需要翻译）。
func Matches(primary, detected string) bool {
	p := Normalize(primary)
	d := Normalize(detected)
	if p == "" || d == "" {
		return false
	}
	return p == d
}
