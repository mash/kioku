package l10n

import (
	"testing"
)

func TestMachineErrorsStayEnglishAndHumanSurfacesPreserveRawDetails(t *testing.T) {
	if got := ViewSettingsChanged; got != "View settings changed while you were editing" {
		t.Errorf("A7 conflict = %q", got)
	}
	if got := ViewRequiredFile("index.html"); got != "index.html: required file is empty or missing" {
		t.Errorf("A7 required file = %q", got)
	}
	if InvalidJSON != "invalid JSON or request exceeds 16 MiB" ||
		TrailingJSON != "unexpected trailing JSON" || InternalServerError != "internal server error" {
		t.Fatal("A7 common machine errors do not match the contract")
	}
	catalog, err := LoadCatalog(testCatalogFS, "testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ raw, want string }{
		{"invalid output", "無効な出力"},
		{"invalid output: provider error 7", "無効な出力: provider error 7"},
		{"invalid output: <path>: provider error\n2", "無効な出力: <path>: provider error\n2"},
		{"invalid output: ", "invalid output: "},
		{"invalid outputted: provider error 7", "invalid outputted: provider error 7"},
		{"invalid output:provider error 7", "invalid output:provider error 7"},
		{"以前に保存したエラー", "以前に保存したエラー"},
		{"external: invalid output", "external: invalid output"},
		{"index.html: required file is empty or missing", "index.html: 必須のファイルが空か存在しません"},
		{"dir/a: b.html: required file is empty or missing", "dir/a: b.html: 必須のファイルが空か存在しません"},
		{"index.html: required file is empty or missing elsewhere", "index.html: required file is empty or missing elsewhere"},
		{ViewSettingsChanged, ViewSettingsChanged},
		{`assets/ui.css: disallowed CSS (rule "@import")`, `assets/ui.css: 許可されていない CSS（規則 "@import"）`},
		{`index.html: style attribute on img: disallowed CSS (function "url")`, `index.html: img の style 属性: 許可されていない CSS（関数 "url"）`},
		{ViewTimedOut + " · invalid output: 外部の詳細", "View の生成が時間切れになりました · 無効な出力: 外部の詳細"},
	} {
		if got := catalog.Diagnostic("ja", tc.raw); got != tc.want {
			t.Errorf("Diagnostic(ja, %q) = %q; want %q", tc.raw, got, tc.want)
		}
		if got := catalog.Diagnostic("en", tc.raw); got != tc.raw {
			t.Errorf("Diagnostic(en, %q) = %q; want original", tc.raw, got)
		}
	}
	key, args := DiagnosticKey("invalid output: provider error 7")
	if key != "error.invalid_output_detail" || args["Detail"] != "provider error 7" {
		t.Errorf("DiagnosticKey = %q, %v", key, args)
	}
}
