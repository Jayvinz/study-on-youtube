package lang

import "testing"

func TestSupportedSet(t *testing.T) {
	all := All()
	want := []string{"zh", "en", "ja", "ko", "ar", "ru", "th", "id"}
	if len(all) != len(want) {
		t.Fatalf("支持语言数量 = %d，期望 %d", len(all), len(want))
	}
	for i, code := range want {
		if all[i].Code != code {
			t.Errorf("第 %d 个语言 = %q，期望 %q", i, all[i].Code, code)
		}
		if !Valid(code) {
			t.Errorf("%q 应受支持", code)
		}
	}
	if Default != "zh" {
		t.Fatalf("默认主语言应为 zh，实际 %q", Default)
	}
	if Dir("ar") != "rtl" {
		t.Fatal("阿拉伯语应为 RTL")
	}
	if Dir("zh") != "ltr" || Dir("ja") != "ltr" {
		t.Fatal("中文/日语应为 LTR")
	}
}

func TestNormalizeAndAliases(t *testing.T) {
	cases := map[string]string{
		"zh": "zh", "ZH-CN": "zh", "zh_Hans": "zh", "Chinese": "zh", "Mandarin": "zh", "yue": "zh", "Cantonese": "zh",
		"EN-us": "en", "English": "en",
		"ja": "ja", "Japanese": "ja", "jp": "ja",
		"KO": "ko", "Korean": "ko",
		"ar-EG": "ar", "Arabic": "ar",
		"ru-RU": "ru", "Russian": "ru",
		"th": "th", "Thai": "th",
		"id": "id", "in": "id", "Indonesian": "id",
		"": "", "fr": "fr", "de-DE": "de",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q，期望 %q", in, got, want)
		}
	}
	if Valid("fr") || Valid("") {
		t.Fatal("未支持语言应判为无效")
	}
	if got := MustInfo("fr").Code; got != "zh" {
		t.Fatalf("未知语言应回退中文，实际 %q", got)
	}
}

func TestMatches(t *testing.T) {
	yes := [][2]string{{"zh", "zh-CN"}, {"zh", "Chinese"}, {"zh", "yue"}, {"ja", "Japanese"}, {"en", "EN"}, {"id", "Indonesian"}}
	for _, p := range yes {
		if !Matches(p[0], p[1]) {
			t.Errorf("Matches(%q,%q) 应为 true", p[0], p[1])
		}
	}
	no := [][2]string{{"zh", "en"}, {"ja", "ko"}, {"en", "zh"}, {"id", "th"}, {"", "zh"}, {"zh", ""}}
	for _, p := range no {
		if Matches(p[0], p[1]) {
			t.Errorf("Matches(%q,%q) 应为 false", p[0], p[1])
		}
	}
}

func TestMetadata(t *testing.T) {
	if TranscriptTag("zh") != "zh-Hans" || TranscriptTag("ja") != "ja" {
		t.Fatal("字幕语言标记不对")
	}
	if Heading("zh") != "要点" || Heading("en") != "Key Points" {
		t.Fatal("默认小标题不对")
	}
	if NativeName("ja") != "日本語" || Name("ar") != "Arabic" {
		t.Fatal("语言名称不对")
	}
}
