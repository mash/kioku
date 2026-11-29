package l10n

import (
	"fmt"
	"testing"
)

func TestMachineErrorsStayEnglishAndHumanSurfacesPreserveRawDetails(t *testing.T) {
	if got := ViewSettingsChanged; got != "View settings changed while you were editing" {
		t.Errorf("A7 conflict = %q", got)
	}
	if got := fmt.Sprintf(ViewRequiredFileFormat, "index.html"); got != "index.html: required file is empty or missing" {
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
		{"invalid output: index.html: required file is empty or missing", "無効な出力: index.html: 必須ファイルが空か、存在しません"},
		{"invalid output: assets/資料.txt: UTF-8 is required", "無効な出力: assets/資料.txt: UTF-8 が必要です"},
		{"invalid output: internal server error", "無効な出力: internal server error"},
		{"disallowed HTML element or attribute (element (name is too long))", "許可されていない HTML 要素または属性です（要素 （名前が長すぎます））"},
		{"disallowed HTML element or attribute (attribute (name is too long) on element img)", "許可されていない HTML 要素または属性です（要素 img の属性 （名前が長すぎます））"},
		{"disallowed HTML element or attribute (duplicate attribute (name is too long) on element img)", "許可されていない HTML 要素または属性です（要素 img の属性 （名前が長すぎます） が重複）"},
		{"(name is too long): disallowed CSS (rule (name is too long))", "(name is too long): 許可されていない CSS です（規則 （名前が長すぎます））"},
		{"index.html: style attribute on img: disallowed CSS (function (name is too long))", "index.html: img の style 属性: 許可されていない CSS です（関数 （名前が長すぎます））"},
		{"invalid output: index.html: disallowed HTML element or attribute (element (name is too long))", "無効な出力: index.html: 許可されていない HTML 要素または属性です（要素 （名前が長すぎます））"},
		{`index.html: disallowed HTML element or attribute (element "(name is too long)")`, `index.html: 許可されていない HTML 要素または属性です（要素 "(name is too long)"）`},
		{"invalid output: provider error (name is too long)", "無効な出力: provider error (name is too long)"},
		{`invalid output: index.html: style attribute on img: disallowed CSS (function "url")`, `無効な出力: index.html: img の style 属性: 許可されていない CSS です（関数 "url"）`},
		{"invalid output: <path>: provider error\n2", "無効な出力: <path>: provider error\n2"},
		{"invalid output: ", "invalid output: "},
		{"invalid outputted: provider error 7", "invalid outputted: provider error 7"},
		{"invalid output:provider error 7", "invalid output:provider error 7"},
		{"以前に保存したエラー", "以前に保存したエラー"},
		{"external: invalid output", "external: invalid output"},
		{"index.html: required file is empty or missing", "index.html: 必須ファイルが空か、存在しません"},
		{"dir/a: b.html: required file is empty or missing", "dir/a: b.html: 必須ファイルが空か、存在しません"},
		{"index.html: required file is empty or missing elsewhere", "index.html: required file is empty or missing elsewhere"},
		{ViewSettingsChanged, "編集中に View の設定が更新されました"},
		{LoginRequired, "ログインが必要です"},
		{ProjectNotFound, "プロジェクトが見つかりません"},
		{ProjectDeleting, "プロジェクトを削除中です"},
		{AgentDenied, "agent の認証情報ではこの操作は許可されていません"},
		{OrganizationNotFound, "組織が見つからないか、組織のオーナー権限がありません"},
		{ProjectNameConflict, "同じ名前のプロジェクトがすでにあります"},
		{`assets/ui.css: disallowed CSS (rule "@import")`, `assets/ui.css: 許可されていない CSS です（規則 "@import"）`},
		{`index.html: style attribute on img: disallowed CSS (function "url")`, `index.html: img の style 属性: 許可されていない CSS です（関数 "url"）`},
		{ViewTimedOut + " · invalid output: 外部の詳細", "View の生成がタイムアウトしました · 無効な出力: 外部の詳細"},
		{ViewTimedOut + " · invalid output: index.html: required file is empty or missing", "View の生成がタイムアウトしました · 無効な出力: index.html: 必須ファイルが空か、存在しません"},
	} {
		if got := catalog.Diagnostic("ja", tc.raw); got != tc.want {
			t.Errorf("Diagnostic(ja, %q) = %q; want %q", tc.raw, got, tc.want)
		}
		if got := catalog.Diagnostic("en", tc.raw); got != tc.raw {
			t.Errorf("Diagnostic(en, %q) = %q; want original", tc.raw, got)
		}
	}
	key, args := diagnosticKey("invalid output: provider error 7")
	if key != "error.invalid_output_detail" || args["Detail"] != "provider error 7" {
		t.Errorf("diagnosticKey = %q, %v", key, args)
	}
}
